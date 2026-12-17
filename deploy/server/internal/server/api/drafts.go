// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// draftRoutes declares the routes of Save draft in the two editors; table appends them. A draft is
// the caller's own and nobody else reads it, so like a star it writes no audit row. It is read with
// the file it changes: the draft field of GET .../yaml and of GET /api/templates/{id}. The commit or
// the version made from it removes it.
func (s *Server) draftRoutes() []route {
	p := func(method string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: "/api/projects/{p}/pipelines/{id}/draft", Perm: rbac.PipelinesEdit, Judged: rbac.Project}, h: h}
	}
	t := func(method string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: "/api/templates/{id}/draft", Perm: rbac.TemplatesEdit, Judged: rbac.Global}, h: h}
	}
	return []route{p("PUT", s.savePipelineDraft), p("DELETE", s.deletePipelineDraft), t("PUT", s.saveTemplateDraft), t("DELETE", s.deleteTemplateDraft)}
}

type pipelineDraftJSON struct {
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	YAML    string `json:"yaml"`
	SavedAt string `json:"savedAt"`
	// Changed: the file at the branch head is not the one the draft started from, so committing the
	// draft would undo somebody's change.
	Changed bool `json:"changed"`
}

// pipelineDraft returns the caller's draft of p, or nil. file is the pipeline's file at the branch
// head, with fileErr from reading it.
func (s *Server) pipelineDraft(c *call, p store.Pipeline, m *gitprovider.Mirror, file []byte, fileErr error) (*pipelineDraftJSON, error) {
	d, err := store.PipelineDraftOf(c.ctx(), s.pool, c.p.User.ID, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A base the mirror no longer has (a rewritten branch) reads as no file, so it counts as changed.
	base, baseErr := m.ReadFile(c.ctx(), d.Base, p.YAMLPath)
	changed := (baseErr == nil) != (fileErr == nil) || string(base) != string(file)
	return &pipelineDraftJSON{d.Branch, d.Base, d.YAML, ts(d.SavedAt), changed && d.YAML != string(file)}, nil
}

// savePipelineDraft keeps the caller's edits of the pipeline file without committing them.
func (s *Server) savePipelineDraft(c *call) error {
	var b struct{ Branch, Commit, YAML string }
	if err := decodeYAML(c, &b); err != nil {
		return err
	}
	p, err := s.projectPipeline(c, rbac.PipelinesEdit)
	if err != nil {
		return err
	}
	branch, err := editBranch(p, b.Branch)
	if err != nil {
		return err
	}
	if !gitprovider.ValidSHA(b.Commit) {
		return badRequest("commit must be the full SHA the file was read at")
	}
	if len(b.YAML) > ytree.MaxBytes {
		return badRequest("yaml is over the %d MB limit", ytree.MaxBytes>>20)
	}
	if strings.ContainsRune(b.YAML, 0) {
		return badRequest("yaml holds a NUL byte, so it is not text")
	}
	at, err := store.SavePipelineDraft(c.ctx(), s.pool, c.p.User.ID, p.ID, store.PipelineDraft{Branch: branch, Base: b.Commit, YAML: b.YAML})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]string{"savedAt": ts(at)})
	return nil
}

// deletePipelineDraft removes the caller's draft; removing none changes nothing.
func (s *Server) deletePipelineDraft(c *call) error {
	p, err := s.projectPipeline(c, rbac.PipelinesEdit)
	if err != nil {
		return err
	}
	if err := store.DeletePipelineDraft(c.ctx(), s.pool, c.p.User.ID, p.ID); err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

type templateDraftJSON struct {
	Base    string             `json:"base"`
	Changes map[string]*string `json:"changes"`
	SavedAt string             `json:"savedAt"`
	// Changed lists the files of the draft that somebody else changed since it started, so saving the
	// draft would undo their change.
	Changed []string `json:"changed"`
}

// templateDraft returns the caller's draft of library l, or nil.
func (s *Server) templateDraft(c *call, l store.TemplateLibrary) (*templateDraftJSON, error) {
	d, err := store.TemplateDraftOf(c.ctx(), s.pool, c.p.User.ID, l.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &templateDraftJSON{d.Base, d.Changes, ts(d.SavedAt), []string{}}
	if d.Base == l.HeadID {
		return out, nil
	}
	var base, head store.TemplateVersion
	if d.Base != "" {
		if base, err = store.TemplateVersionByID(c.ctx(), s.pool, l.ID, d.Base); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if head, err = store.TemplateVersionByNumber(c.ctx(), s.pool, l.ID, 0); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	for path, text := range d.Changes {
		was, had := base.Files[path]
		is, has := head.Files[path]
		same := !has && text == nil || has && text != nil && *text == is
		if (had != has || was != is) && !same {
			out.Changed = append(out.Changed, path)
		}
	}
	slices.Sort(out.Changed)
	return out, nil
}

// saveTemplateDraft keeps the caller's pending changes to the library without making a version.
func (s *Server) saveTemplateDraft(c *call) error {
	var b struct {
		Base    string
		Changes map[string]*string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if len(b.Changes) == 0 {
		return badRequest("changes must name at least one file")
	}
	if b.Base != "" && !versionHex.MatchString(b.Base) {
		return badRequest("base must be the id of the version the change started from")
	}
	texts := map[string]string{}
	for path, text := range b.Changes {
		if text != nil {
			texts[path] = *text
		}
	}
	if err := checkTemplateFiles(texts); err != nil {
		return err
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	at, err := store.SaveTemplateDraft(c.ctx(), s.pool, c.p.User.ID, l.ID, store.TemplateDraft{Base: b.Base, Changes: b.Changes})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]string{"savedAt": ts(at)})
	return nil
}

// deleteTemplateDraft removes the caller's draft; removing none changes nothing.
func (s *Server) deleteTemplateDraft(c *call) error {
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	if err := store.DeleteTemplateDraft(c.ctx(), s.pool, c.p.User.ID, l.ID); err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
