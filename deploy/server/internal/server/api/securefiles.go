// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/checks"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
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
	f := store.SecureFile{}
	content, file, err := readSecureFile(c, map[string]*string{"project": &f.Project, "name": &f.Name})
	if err != nil {
		return err
	}
	f.Content = content
	if f.Name == "" || !file {
		return badRequest("send the fields project, name and file")
	}
	if err := checkFileName(f.Name); err != nil {
		return err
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

// readSecureFile reads a multipart/form-data body of the text fields fields and the part file,
// at most maxSecureFile bytes. The parts are read here, never through ParseMultipartForm, which may
// spill a large file to a plain temp file on disk (KTD3). file reports that the part came.
func readSecureFile(c *call, fields map[string]*string) (content []byte, file bool, err error) {
	names := strings.Join(append(slices.Sorted(maps.Keys(fields)), "file"), ", ")
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, maxSecureFile+64<<10)
	mr, err := c.r.MultipartReader()
	if err != nil {
		return nil, false, badRequest("send multipart/form-data with the fields %s", names)
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return content, file, nil
		}
		if err != nil {
			return nil, false, uploadError(err)
		}
		field := fields[p.FormName()]
		switch {
		case field != nil:
			b, err := io.ReadAll(io.LimitReader(p, 1024))
			if err != nil {
				return nil, false, uploadError(err)
			}
			*field = string(b)
		case p.FormName() == "file":
			if content, err = io.ReadAll(io.LimitReader(p, maxSecureFile+1)); err != nil {
				return nil, false, uploadError(err)
			}
			if len(content) > maxSecureFile {
				return nil, false, uploadError(&http.MaxBytesError{Limit: maxSecureFile})
			}
			file = true
		default:
			return nil, false, badRequest("unknown field %q; send %s", p.FormName(), names)
		}
	}
}

// checkFileName refuses a secure file name that cannot be one.
func checkFileName(name string) error {
	// The agent writes the file as <temp>/<name>, so the name must stay inside that folder (KTD10).
	if err := protocol.ArtifactNameError(name); err != nil {
		return unprocessable(nil, "name: %v", err)
	}
	// A ref of digits means an id unless a file has that name, so a new name of digits would take
	// over that id's ref (R36). Files that already have such a name keep working.
	if strings.Trim(name, "0123456789") == "" {
		return unprocessable(nil, "name: %q is digits only; a secure file name needs a character other than a digit, because a ref of digits names a file by id", name)
	}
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
	f, err := s.pathSecureFile(c, rbac.SecureFilesDelete)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		runs, err := store.FileWaiters(c.ctx(), tx, f.ID)
		if err != nil {
			return err
		}
		if len(runs) > 0 {
			return conflictErr("run %s waits for the approval of secure file %q; approve, reject or cancel it first", strings.Join(runs, ", "), f.Name)
		}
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

// pathSecureFile returns the secure file of the path's id once the caller holds perm over it: at
// Own, over a file they uploaded. A file they may not see is a 404.
func (s *Server) pathSecureFile(c *call, perm rbac.Permission) (store.SecureFile, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.SecureFile{}, notFound("secure file")
	}
	f, err := store.SecureFileByID(c.ctx(), c.db(), id)
	if errors.Is(err, store.ErrNotFound) {
		return f, notFound("secure file")
	}
	if err != nil {
		return f, err
	}
	return f, access(c, perm, f.Project, store.Owns(f.UploaderID, c.p.User.ID), "secure file")
}

// secureFileDetailJSON is a secure file with its properties and pipeline permissions (ADR 0076).
type secureFileDetailJSON struct {
	secureFileJSON
	Properties   map[string]string    `json:"properties"`
	AllPipelines bool                 `json:"allPipelines"`
	Pipelines    []store.FilePipeline `json:"pipelines"`
}

func (s *Server) secureFileDetail(c *call) error {
	f, err := s.pathSecureFile(c, rbac.SecureFilesView)
	if err != nil {
		return err
	}
	return s.writeFileDetail(c, f.ID, http.StatusOK)
}

func (s *Server) writeFileDetail(c *call, id int64, status int) error {
	d, err := store.SecureFileDetail(c.ctx(), c.db(), id)
	if err != nil {
		return err
	}
	writeJSON(c.w, status, secureFileDetailJSON{secureFileJSON: toSecureFile(d.SecureFile), Properties: d.Properties,
		AllPipelines: d.AllPipelines, Pipelines: d.Pipelines})
	return nil
}

// maxProperties bounds a secure file's properties.
const maxProperties = 50

// updateSecureFile renames a secure file and replaces its properties, each when sent.
func (s *Server) updateSecureFile(c *call) error {
	var b struct {
		Name       *string
		Properties *map[string]string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Name == nil && b.Properties == nil {
		return badRequest("send name or properties")
	}
	if b.Name != nil {
		if err := checkFileName(*b.Name); err != nil {
			return err
		}
	}
	if b.Properties != nil {
		if err := checkFileProperties(*b.Properties); err != nil {
			return err
		}
	}
	f, err := s.pathSecureFile(c, rbac.SecureFilesEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if b.Name != nil && *b.Name != f.Name {
			// The gate finds a file by name in any case, so a waiting stage would lose its file.
			if !strings.EqualFold(*b.Name, f.Name) {
				runs, err := store.FileWaiters(c.ctx(), tx, f.ID)
				if err != nil {
					return err
				}
				if len(runs) > 0 {
					return conflictErr("run %s waits for the approval of secure file %q; approve, reject or cancel it first", strings.Join(runs, ", "), f.Name)
				}
			}
			err := store.RenameSecureFile(c.ctx(), tx, f.ID, *b.Name)
			if errors.Is(err, store.ErrConflict) {
				return conflictErr("secure file %q exists in project %q", *b.Name, f.Project)
			}
			if err != nil {
				return err
			}
			if err := c.audit(tx, "securefile.rename", "securefile", itoa(f.ID), map[string]any{"project": f.Project,
				"name": *b.Name, "oldName": f.Name}); err != nil {
				return err
			}
		}
		if b.Properties != nil {
			old, err := store.SecureFileDetail(c.ctx(), tx, f.ID)
			if err != nil {
				return err
			}
			if err := store.SetSecureFileProperties(c.ctx(), tx, f.ID, *b.Properties); err != nil {
				return err
			}
			return c.audit(tx, "securefile.properties", "securefile", itoa(f.ID), map[string]any{"project": f.Project,
				"name": f.Name, "old": old.Properties, "new": *b.Properties})
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secure file")
	}
	if err != nil {
		return err
	}
	return s.writeFileDetail(c, f.ID, http.StatusOK)
}

// checkFileProperties refuses properties a secure file cannot hold.
func checkFileProperties(props map[string]string) error {
	if len(props) > maxProperties {
		return unprocessable(nil, "properties: at most %d", maxProperties)
	}
	seen := map[string]bool{}
	for k, v := range props {
		switch {
		case k == "" || len(k) > 100 || strings.ContainsFunc(k, unicode.IsSpace):
			return unprocessable(nil, "property name %q must be 1 to 100 characters without spaces", k)
		case len(v) > 1000:
			return unprocessable(nil, "property %q: the value must be at most 1000 characters", k)
		case seen[strings.ToLower(k)]:
			return unprocessable(nil, "property %q is given twice; names ignore case", k)
		}
		seen[strings.ToLower(k)] = true
	}
	return nil
}

// replaceSecureFileContent stores a new version of a secure file's content under its name; its
// checks and permissions stay.
func (s *Server) replaceSecureFileContent(c *call) error {
	f, err := s.pathSecureFile(c, rbac.SecureFilesEdit)
	if err != nil {
		return err
	}
	content, file, err := readSecureFile(c, nil)
	if err != nil {
		return err
	}
	if !file {
		return badRequest("send the field file")
	}
	size := int64(len(content))
	sealed := s.opts.Sealer.Seal(secrets.SecureFilePurpose, content)
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.ReplaceSecureFileContent(c.ctx(), tx, f.ID, size, sealed, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "securefile.replace", "securefile", itoa(f.ID), map[string]any{"project": f.Project, "name": f.Name,
			"size": size, "oldSize": f.Size})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secure file")
	}
	if err != nil {
		return err
	}
	return s.writeFileDetail(c, f.ID, http.StatusOK)
}

// setSecureFilePipelines opens a secure file to every pipeline of its project, or to the listed ones.
func (s *Server) setSecureFilePipelines(c *call) error {
	var b struct {
		AllPipelines *bool
		PipelineIDs  []int64
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.AllPipelines == nil {
		return badRequest("send allPipelines, and pipelineIds when it is false")
	}
	f, err := s.pathSecureFile(c, rbac.SecureFilesEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		old, err := store.SecureFileDetail(c.ctx(), tx, f.ID)
		if err != nil {
			return err
		}
		if err := store.SetSecureFilePipelines(c.ctx(), tx, f.ID, *b.AllPipelines, b.PipelineIDs); errors.Is(err, store.ErrNotFound) {
			return unprocessable(nil, "pipelineIds: name pipelines of project %q", f.Project)
		} else if err != nil {
			return err
		}
		cur, err := store.SecureFileDetail(c.ctx(), tx, f.ID)
		if err != nil {
			return err
		}
		view := func(d store.SecureFileInfo) map[string]any {
			names := make([]string, len(d.Pipelines))
			for i, p := range d.Pipelines {
				names[i] = p.Name
			}
			return map[string]any{"allPipelines": d.AllPipelines, "pipelines": names}
		}
		data := view(cur)
		data["project"], data["name"] = f.Project, f.Name
		return c.audit(tx, "securefile.pipelines", "securefile", itoa(f.ID), changed(data, view(old), view(cur)))
	})
	if err != nil {
		return err
	}
	return s.writeFileDetail(c, f.ID, http.StatusOK)
}

func (s *Server) secureFileChecks(c *call) error {
	f, err := s.pathSecureFile(c, rbac.SecureFilesView)
	if err != nil {
		return err
	}
	cs, err := store.ChecksOfSecureFile(c.ctx(), c.db(), f.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, cs)
	return nil
}

// replaceSecureFileChecks replaces a secure file's checks with the posted list: an approval and a
// branch control at most (ADR 0076).
func (s *Server) replaceSecureFileChecks(c *call) error {
	var b []checks.Check
	if err := decode(c, &b); err != nil {
		return err
	}
	for i, ch := range b {
		if !slices.Contains(checks.FileKinds, ch.Kind) {
			return unprocessable(nil, "check %d (%s): a secure file takes only approval and branch_control checks", i, ch.Kind)
		}
	}
	f, err := s.pathSecureFile(c, rbac.SecureFilesChecksEdit)
	if err != nil {
		return err
	}
	list, kinds, configs, err := s.checkList(b)
	if err != nil {
		return err
	}
	var stored []store.Check
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := approversExist(c, tx, list); err != nil {
			return err
		}
		old, cs, err := store.ReplaceSecureFileChecks(c.ctx(), tx, f.ID, kinds, configs)
		if err != nil {
			return err
		}
		stored = cs
		return c.audit(tx, "securefile.checks", "securefile", itoa(f.ID), map[string]any{
			"project": f.Project, "name": f.Name, "old": old, "new": cs})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("secure file")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, stored)
	return nil
}
