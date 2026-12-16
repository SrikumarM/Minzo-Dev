// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// maxAuditView caps an audit backup the viewer loads, decrypted, and an uploaded file.
// shortcut: the whole file is decoded into memory and sent to the browser, which holds it; stream and page it server-side when files pass this size
const maxAuditView = 64 << 20

// auditExportRoutes declares the Audit log's Load: listing the stored audit backups and viewing
// one, from the bucket or uploaded, decrypted with a private key the caller pastes. Nothing loaded
// is written to the database; table appends them.
func (s *Server) auditExportRoutes() []route {
	r := func(method, pattern string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: rbac.AuditView}, h: h}
	}
	return []route{
		r("GET", "/api/audit/exports", s.auditExports),
		r("POST", "/api/audit/exports/{id}/load", s.loadAuditExport),
		r("POST", "/api/audit/exports/upload", s.uploadAuditExport),
	}
}

// auditExportAccess allows Load only to a caller who may read every live audit row and the backups:
// an export holds everyone's rows, so audit.view at Own scope, which sees only the caller's own
// rows, is not enough.
func auditExportAccess(c *call) error {
	if c.p.Scope(rbac.AuditView, "") != rbac.All || !c.p.Can(rbac.BackupsView, "") {
		return forbidden("audit_export", "loading an audit log backup needs audit.view over every row and backups.view")
	}
	return nil
}

func (s *Server) auditExports(c *call) error {
	if err := auditExportAccess(c); err != nil {
		return err
	}
	items, err := store.ListAuditExports(c.ctx(), s.pool, 500)
	if err != nil {
		return err
	}
	if items == nil {
		items = []store.AuditExport{}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": items})
	return nil
}

// loadedEventJSON is an audit row from a backup: the live row's shape plus its chain sequence.
type loadedEventJSON struct {
	eventJSON
	Seq int64 `json:"seq"`
}

type auditViewJSON struct {
	Source        string            `json:"source"` // backup or file
	Name          string            `json:"name"`
	CreatedAt     time.Time         `json:"createdAt"`
	ServerVersion string            `json:"serverVersion"`
	FromSeq       int64             `json:"fromSeq"`
	ToSeq         int64             `json:"toSeq"`
	Items         []loadedEventJSON `json:"items"`
	// Chain is the check of the file on its own: every row's hash and link to the row before.
	Chain struct {
		OK        bool   `json:"ok"`
		BreakKind string `json:"breakKind,omitempty"`
		BreakSeq  int64  `json:"breakSeq,omitempty"`
	} `json:"chain"`
}

// loadAuditExport views the file of a stored audit backup run. The private key is used in this
// request only; it is never stored, logged or audited.
func (s *Server) loadAuditExport(c *call) error {
	if err := auditExportAccess(c); err != nil {
		return err
	}
	var b struct {
		PrivateKey string `json:"privateKey"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	key, err := backup.ParsePrivate(b.PrivateKey)
	if err != nil {
		return badRequest("privateKey: %v", err)
	}
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	run, err := store.GetBackupRun(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("backup")
	}
	if err != nil {
		return err
	}
	job, err := store.GetBackupJob(c.ctx(), s.pool, run.JobID)
	if err != nil {
		return err
	}
	if job.Kind != backup.KindAudit || run.Status != "succeeded" || run.ObjectKey == nil {
		return refused(http.StatusConflict, "not_viewable", "only a succeeded audit log backup that stored a file can be loaded")
	}
	obj, err := s.opts.Backups.Open(c.ctx(), run)
	if err != nil {
		return err
	}
	defer obj.Close()
	return s.viewAudit(c, obj, key, "backup", *run.ObjectKey, "backup_run", itoa(run.ID))
}

// uploadAuditExport views an audit backup file sent as multipart/form-data with the fields
// privateKey and file. The key travels in the body, never a header, which proxies may log.
func (s *Server) uploadAuditExport(c *call) error {
	if err := auditExportAccess(c); err != nil {
		return err
	}
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, maxAuditView+64<<10)
	mr, err := c.r.MultipartReader()
	if err != nil {
		return badRequest("send multipart/form-data with the fields privateKey and file")
	}
	var keyText, name string
	var file []byte
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return auditUploadError(err)
		}
		switch p.FormName() {
		case "privateKey":
			b, err := io.ReadAll(io.LimitReader(p, 1024))
			if err != nil {
				return auditUploadError(err)
			}
			keyText = string(b)
		case "file":
			name = p.FileName()
			if file, err = io.ReadAll(io.LimitReader(p, maxAuditView+1)); err != nil {
				return auditUploadError(err)
			}
			if len(file) > maxAuditView {
				return auditUploadError(&http.MaxBytesError{Limit: maxAuditView})
			}
		default:
			return badRequest("unknown field %q; send privateKey and file", p.FormName())
		}
	}
	if file == nil {
		return badRequest("send the fields privateKey and file")
	}
	key, err := backup.ParsePrivate(keyText)
	if err != nil {
		return badRequest("privateKey: %v", err)
	}
	return s.viewAudit(c, bytes.NewReader(file), key, "file", name, "file", name)
}

// viewAudit decrypts and answers an audit backup, checks its chain on its own, and records who
// viewed which file. It writes nothing else.
func (s *Server) viewAudit(c *call, r io.Reader, key *ecdh.PrivateKey, source, name, targetType, targetID string) error {
	h, recs, err := backup.ReadAudit(r, key, maxAuditView)
	if errors.Is(err, backup.ErrTooLarge) {
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: fmt.Sprintf("an audit log backup must be at most %d MiB to view", maxAuditView>>20)}
	}
	if err != nil {
		return badRequest("%v", err)
	}
	out := auditViewJSON{Source: source, Name: name, CreatedAt: h.CreatedAt, ServerVersion: h.ServerVersion,
		FromSeq: h.FromSeq, ToSeq: h.ToSeq, Items: make([]loadedEventJSON, 0, len(recs))}
	rows := make([]store.ChainRow, 0, len(recs))
	for _, rec := range recs {
		row, err := rec.ChainRow()
		if err != nil {
			return badRequest("the audit backup is damaged: %v", err)
		}
		rows = append(rows, row)
		var data map[string]any
		if err := json.Unmarshal(rec.Data, &data); err != nil {
			return badRequest("the audit backup is damaged: sequence %d: data: %v", rec.Seq, err)
		}
		ev := eventJSON{ID: rec.ID, At: rec.At.UTC().Format(time.RFC3339Nano), Action: rec.Action, TargetType: rec.TargetType,
			TargetID: rec.TargetID, Failed: slices.Contains(store.FailedActions, rec.Action), Data: data}
		if rec.ActorID != nil {
			actor := rec.Actor
			ev.Actor = &actor
		}
		out.Items = append(out.Items, loadedEventJSON{eventJSON: ev, Seq: rec.Seq})
	}
	kind, seq, err := auditchain.VerifySegment(rows)
	if err != nil {
		return badRequest("the audit backup is damaged: %v", err)
	}
	out.Chain.OK, out.Chain.BreakKind, out.Chain.BreakSeq = kind == "", kind, seq
	slices.Reverse(out.Items) // newest first, as the live log lists
	if err := c.audit(s.pool, "audit.export_view", targetType, targetID, map[string]any{"source": source,
		"fromSeq": h.FromSeq, "toSeq": h.ToSeq, "rows": len(recs), "chainOk": out.Chain.OK}); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// auditUploadError answers an upload that broke off or passed the size cap.
func auditUploadError(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: fmt.Sprintf("an audit log backup must be at most %d MiB to view", maxAuditView>>20)}
	}
	return badRequest("invalid multipart body: %v", err)
}
