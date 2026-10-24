// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// maxSecureFile is the largest secure file (R15).
// shortcut: secure files are capped at 1 MiB and live sealed in PostgreSQL, move them to the
// object store with chunked encryption when a team needs a larger one (TD-65).
const maxSecureFile = 1 << 20

// secureFileJSON is the metadata of a secure file; no route returns its content (R16).
type secureFileJSON struct {
	ID         int64  `json:"id"`
	Project    string `json:"project"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	UploadedBy string `json:"uploadedBy"`
	UploadedAt string `json:"uploadedAt"`
}

func toSecureFile(f store.SecureFile) secureFileJSON {
	return secureFileJSON{ID: f.ID, Project: f.Project, Name: f.Name, Size: f.Size, UploadedBy: f.UploadedBy, UploadedAt: ts(f.UploadedAt)}
}

// secureFiles lists the metadata of the secure files the caller can see (plan R18).
func (s *Server) secureFiles(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	fs, err := store.ListSecureFiles(c.ctx(), s.pool, c.p.Visibility(rbac.SecureFilesView), after, limit)
	if err != nil {
		return err
	}
	items := make([]secureFileJSON, len(fs))
	for i, f := range fs {
		items[i] = toSecureFile(f)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(f secureFileJSON) int64 { return f.ID }))
	return nil
}

// uploadSecureFile stores a file sent as multipart/form-data with the fields project, name and
// file. The parts are read here, never through ParseMultipartForm, which may spill a large file
// to a plain temp file on disk (KTD3).
func (s *Server) uploadSecureFile(c *call) error {
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, maxSecureFile+64<<10)
	mr, err := c.r.MultipartReader()
	if err != nil {
		return badRequest("send multipart/form-data with the fields project, name and file")
	}
	f := store.SecureFile{}
	var file bool
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return uploadError(err)
		}
		field := map[string]*string{"project": &f.Project, "name": &f.Name}[p.FormName()]
		switch {
		case field != nil:
			b, err := io.ReadAll(io.LimitReader(p, 1024))
			if err != nil {
				return uploadError(err)
			}
			*field = string(b)
		case p.FormName() == "file":
			if f.Content, err = io.ReadAll(io.LimitReader(p, maxSecureFile+1)); err != nil {
				return uploadError(err)
			}
			if len(f.Content) > maxSecureFile {
				return uploadError(&http.MaxBytesError{Limit: maxSecureFile})
			}
			file = true
		default:
			return badRequest("unknown field %q; send project, name and file", p.FormName())
		}
	}
	if f.Name == "" || !file {
		return badRequest("send the fields project, name and file")
	}
	// The agent writes the file as <temp>/<name>, so the name must stay inside that folder (KTD10).
	if err := protocol.ArtifactNameError(f.Name); err != nil {
		return unprocessable(nil, "name: %v", err)
	}
	// A ref of digits means an id unless a file has that name, so a new name of digits would take
	// over that id's ref (R36). Files that already have such a name keep working.
	if strings.Trim(f.Name, "0123456789") == "" {
		return unprocessable(nil, "name: %q is digits only; a secure file name needs a character other than a digit, because a ref of digits names a file by id", f.Name)
	}
	if err := c.project(&f.Project); err != nil {
		return err
	}
	// The caller will own what they upload (plan R18).
	if err := access(c, rbac.SecureFilesUpload, f.Project, true, "project"); err != nil {
		return err
	}
	f.Size = int64(len(f.Content))
	f.Content = s.opts.Sealer.Seal(secrets.SecureFilePurpose, f.Content)
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		f, err = store.CreateSecureFile(c.ctx(), tx, f, c.p.User.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("secure file %q exists in project %q", f.Name, f.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "securefile.upload", "securefile", itoa(f.ID), map[string]any{"project": f.Project, "name": f.Name, "size": f.Size})
	})
	if err != nil {
		return err
	}
	f.UploadedBy = c.p.User.Username
	writeJSON(c.w, http.StatusCreated, toSecureFile(f))
	return nil
}

// uploadError answers a body that broke off or passed the size cap.
func uploadError(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: fmt.Sprintf("a secure file must be at most %d MiB", maxSecureFile>>20)}
	}
	return badRequest("invalid multipart body: %v", err)
}

func (s *Server) deleteSecureFile(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("secure file")
	}
	f, err := store.SecureFileByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secure file")
	}
	if err != nil {
		return err
	}
	if err := access(c, rbac.SecureFilesDelete, f.Project, store.Owns(f.UploaderID, c.p.User.ID), "secure file"); err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteSecureFile(c.ctx(), tx, f.ID); err != nil {
			return err
		}
		return c.audit(tx, "securefile.delete", "securefile", itoa(f.ID), map[string]any{"project": f.Project, "name": f.Name, "size": f.Size})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secure file")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
