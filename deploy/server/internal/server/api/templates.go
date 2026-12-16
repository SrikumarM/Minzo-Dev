// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// The limits of a template library version (ADR 0027, docs/templates.md).
const (
	maxTemplateFiles     = 200
	maxTemplateFileBytes = 256 << 10
	maxTemplateBytes     = 4 << 20
	maxTemplatePath      = 256
)

var (
	// templateName is a library or tag name: it is written in YAML as the resource's name or ref.
	templateName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	// templatePath is a file of a library: relative segments of letters, digits, '.', '_' and '-',
	// ending in .yml or .yaml.
	templatePath = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*\.(yml|yaml)$`)
	// templateFolder is the folder of a git repository a library syncs with; "" is the root.
	templateFolder = regexp.MustCompile(`^([A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*)?$`)
	versionHex     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// templateRoutes declares the template library routes (ADR 0027). Libraries are global (ADR 0031),
// so their routes are judged on the global role, as the pool routes are; the project list for
// pickers is judged in its project. table appends them.
func (s *Server) templateRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Global}, h: h}
	}
	return []route{
		r("GET", "/api/templates", rbac.TemplatesView, s.templateLibraries),
		critical("template.save", r("POST", "/api/templates", rbac.TemplatesCreate, s.createTemplateLibrary)),
		r("GET", "/api/templates/{id}", rbac.TemplatesView, s.templateLibrary),
		critical("template.save", r("PATCH", "/api/templates/{id}", rbac.TemplatesEdit, s.updateTemplateLibrary)),
		critical("templatelibrary.delete", r("DELETE", "/api/templates/{id}", rbac.TemplatesDelete, s.deleteTemplateLibrary)),
		r("GET", "/api/templates/{id}/versions", rbac.TemplatesView, s.templateVersions),
		r("GET", "/api/templates/{id}/versions/{version}", rbac.TemplatesView, s.templateVersion),
		r("POST", "/api/templates/{id}/versions", rbac.TemplatesEdit, s.saveTemplateVersion),
		critical("template.save", r("PUT", "/api/templates/{id}/tags/{tag}", rbac.TemplatesEdit, s.setTemplateTag)),
		critical("template.save", r("DELETE", "/api/templates/{id}/tags/{tag}", rbac.TemplatesEdit, s.deleteTemplateTag)),
		r("POST", "/api/templates/{id}/push", rbac.TemplatesEdit, s.pushTemplates),
		r("POST", "/api/templates/{id}/pull", rbac.TemplatesEdit, s.pullTemplates),
		r("POST", "/api/templates/{id}/folders", rbac.TemplatesEdit, s.templateFolders),
		r("POST", "/api/templates/{id}/branches", rbac.TemplatesEdit, s.templateBranches),
		{Route: rbac.Route{Method: "GET", Pattern: "/api/projects/{p}/templates", Perm: rbac.PipelinesView, Judged: rbac.Project}, h: s.projectTemplateLibraries},
	}
}

type templateSyncJSON struct {
	Project    string  `json:"project"`
	Connection string  `json:"connection"`
	Repo       string  `json:"repo"`
	Branch     string  `json:"branch"`
	Folder     string  `json:"folder"`
	SyncedAt   *string `json:"syncedAt"`
	Commit     string  `json:"commit"`
}

type templateTagJSON struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	ID      string `json:"id"`
}

type templateLibraryJSON struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	AllProjects bool              `json:"allProjects"`
	Projects    []string          `json:"projects"`
	CreatedAt   string            `json:"createdAt"`
	Head        int               `json:"head"`
	HeadID      string            `json:"headId"`
	HeadAt      *string           `json:"headAt"`
	Sync        *templateSyncJSON `json:"sync"`
	Tags        []templateTagJSON `json:"tags,omitempty"`
	// Draft is the caller's own unsaved changes, when they saved a draft.
	Draft *templateDraftJSON `json:"draft,omitempty"`
}

type templateVersionJSON struct {
	Number    int               `json:"number"`
	ID        string            `json:"id"`
	Parent    string            `json:"parent"`
	Message   string            `json:"message"`
	Author    string            `json:"author"`
	CreatedAt string            `json:"createdAt"`
	Files     map[string]string `json:"files,omitempty"`
}

func toLibrary(l store.TemplateLibrary) templateLibraryJSON {
	out := templateLibraryJSON{ID: l.ID, Name: l.Name, Description: l.Description, AllProjects: l.AllProjects, Projects: l.Projects,
		CreatedAt: ts(l.CreatedAt), Head: l.Head, HeadID: l.HeadID, HeadAt: optTS(l.HeadAt)}
	if out.Projects == nil {
		out.Projects = []string{}
	}
	if l.Sync.Repo != "" {
		out.Sync = &templateSyncJSON{l.Sync.Project, l.Sync.Connection, l.Sync.Repo, l.Sync.Branch, l.Sync.Folder, optTS(l.Sync.At), l.Sync.Commit}
	}
	return out
}

func toVersion(v store.TemplateVersion) templateVersionJSON {
	return templateVersionJSON{v.Number, v.ID, v.Parent, v.Message, v.Author, ts(v.CreatedAt), v.Files}
}

// templateLibraries lists the libraries the caller can see.
func (s *Server) templateLibraries(c *call) error {
	ls, err := store.ListTemplateLibraries(c.ctx(), s.pool, c.p.Scope(rbac.TemplatesView, "").String(), c.p.User.ID, "")
	if err != nil {
		return err
	}
	items := make([]templateLibraryJSON, len(ls))
	for i, l := range ls {
		items[i] = toLibrary(l)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// projectTemplateLibraries lists the libraries that apply to project {p}, for pickers: anyone who
// may read the project's pipelines may know which libraries its pipelines can read, so it shows
// the name, the description and the head, but no files, sync or applicability.
func (s *Server) projectTemplateLibraries(c *call) error {
	ls, err := store.ListTemplateLibraries(c.ctx(), s.pool, "all", 0, c.r.PathValue("p"))
	if err != nil {
		return err
	}
	type item struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Head        int    `json:"head"`
		HeadID      string `json:"headId"`
	}
	items := make([]item, len(ls))
	for i, l := range ls {
		items[i] = item{l.Name, l.Description, l.Head, l.HeadID}
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// checkApplicability checks the projects field of a create or update body and spells each
// project as stored; a project that does not exist stays as typed and fails later.
func checkApplicability(c *call, projects []string) error {
	if len(projects) > 1000 {
		return badRequest("projects must list at most 1000 projects")
	}
	for i := range projects {
		if !nameRule.MatchString(projects[i]) {
			return badRequest("projects must be project names")
		}
		if err := c.project(&projects[i]); err != nil {
			return err
		}
	}
	return nil
}

// mayApply checks that the caller may make a library apply where it did not (ADR 0031): a library
// changes what a project's pipelines run, so adding project X needs pipelines.edit in X, and every
// project at once needs perm and pipelines.edit both at All on the global role. Taking projects
// away needs nothing more than perm on the library.
func mayApply(c *call, perm rbac.Permission, wasAll bool, was []string, all bool, projects []string) error {
	switch {
	case wasAll:
		return nil
	case all:
		if c.p.Scope(perm, "") != rbac.All || c.p.Scope(rbac.PipelinesEdit, "") != rbac.All {
			return &apiError{status: http.StatusForbidden, code: "forbidden", reason: "permission", perm: string(rbac.PipelinesEdit),
				msg: "a library applies to every project only for a caller who holds " + string(perm) + " and pipelines.edit at All on their global role"}
		}
		return nil
	}
	for _, p := range projects {
		if !slices.ContainsFunc(was, func(w string) bool { return strings.EqualFold(w, p) }) && !c.p.Can(rbac.PipelinesEdit, p) {
			return &apiError{status: http.StatusForbidden, code: "forbidden", reason: "permission", perm: string(rbac.PipelinesEdit),
				msg: "adding project " + p + " to a library needs pipelines.edit in " + p}
		}
	}
	return nil
}

// sameProjects reports whether a and b name the same projects without regard to case or order.
func sameProjects(a, b []string) bool {
	fold := func(l []string) []string {
		out := make([]string, len(l))
		for i, s := range l {
			out[i] = strings.ToLower(s)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(fold(a), fold(b))
}

// projectsErr turns an unknown project of an applicability into a 400.
func projectsErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return badRequest("projects names a project that does not exist")
	}
	return err
}

func (s *Server) createTemplateLibrary(c *call) error {
	var b struct {
		Name, Description string
		AllProjects       bool
		Projects          []string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if !templateName.MatchString(b.Name) {
		return badRequest("name must be 1 to 100 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if len(b.Description) > 1000 {
		return badRequest("description must be at most 1000 bytes")
	}
	if err := checkApplicability(c, b.Projects); err != nil {
		return err
	}
	// The caller will own what they create (plan R18).
	if err := access(c, rbac.TemplatesCreate, "", true, "template library"); err != nil {
		return err
	}
	if err := mayApply(c, rbac.TemplatesCreate, false, nil, b.AllProjects, b.Projects); err != nil {
		return err
	}
	l := store.TemplateLibrary{Name: b.Name, Description: strings.TrimSpace(b.Description), AllProjects: b.AllProjects, Projects: b.Projects,
		CreatedBy: &c.p.User.ID}
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		l, err = store.CreateTemplateLibrary(c.ctx(), tx, l)
		switch {
		case errors.Is(err, store.ErrConflict):
			return conflictErr("template library %q exists; names ignore case", l.Name)
		case err != nil:
			return projectsErr(err)
		}
		return c.audit(tx, "template.create", "templatelibrary", itoa(l.ID), map[string]any{"name": l.Name, "allProjects": l.AllProjects,
			"projects": l.Projects})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toLibrary(l))
	return nil
}

// pathLibrary loads the {id} library and checks perm on it.
func (s *Server) pathLibrary(c *call, perm rbac.Permission) (store.TemplateLibrary, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.TemplateLibrary{}, notFound("template library")
	}
	l, err := store.TemplateLibraryByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return l, notFound("template library")
	}
	if err != nil {
		return l, err
	}
	return l, access(c, perm, "", store.Owns(l.CreatedBy, c.p.User.ID), "template library")
}

// updateTemplateLibrary changes a library's description and the projects it applies to; a field
// left out keeps its value, and a change that changes nothing writes nothing.
func (s *Server) updateTemplateLibrary(c *call) error {
	var b struct {
		Description *string
		AllProjects *bool
		Projects    *[]string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Description != nil && len(*b.Description) > 1000 {
		return badRequest("description must be at most 1000 bytes")
	}
	if b.Projects != nil {
		if err := checkApplicability(c, *b.Projects); err != nil {
			return err
		}
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		// Under the library's lock, so two changes cannot each start from the same old value.
		if err := store.LockTemplateLibrary(c.ctx(), tx, l.ID); err != nil {
			return err
		}
		cur, err := store.TemplateLibraryByID(c.ctx(), tx, l.ID)
		if err != nil {
			return err
		}
		data := map[string]any{"name": cur.Name}
		if b.Description != nil && strings.TrimSpace(*b.Description) != cur.Description {
			data["description"] = strings.TrimSpace(*b.Description)
			if err := store.UpdateTemplateDescription(c.ctx(), tx, l.ID, data["description"].(string)); err != nil {
				return err
			}
		}
		all, projects := cur.AllProjects, cur.Projects
		if b.AllProjects != nil {
			all = *b.AllProjects
		}
		if b.Projects != nil {
			projects = *b.Projects
		}
		if all != cur.AllProjects || !all && !sameProjects(projects, cur.Projects) {
			if err := mayApply(c, rbac.TemplatesEdit, cur.AllProjects, cur.Projects, all, projects); err != nil {
				return err
			}
			if projects, err = store.SetTemplateProjects(c.ctx(), tx, l.ID, all, projects); err != nil {
				return projectsErr(err)
			}
			data["allProjects"], data["projects"] = all, projects
		}
		if len(data) == 1 {
			return nil
		}
		now, err := store.TemplateLibraryByID(c.ctx(), tx, l.ID)
		if err != nil {
			return err
		}
		view := func(l store.TemplateLibrary) any {
			return map[string]any{"description": l.Description, "allProjects": l.AllProjects, "projects": l.Projects}
		}
		return c.audit(tx, "template.update", "templatelibrary", itoa(l.ID), changed(data, view(cur), view(now)))
	})
	if err != nil {
		return err
	}
	return s.templateLibrary(c)
}

// templateLibrary returns a library with its tags and the caller's draft of it.
func (s *Server) templateLibrary(c *call) error {
	l, err := s.pathLibrary(c, rbac.TemplatesView)
	if err != nil {
		return err
	}
	tags, err := store.TemplateTags(c.ctx(), s.pool, l.ID)
	if err != nil {
		return err
	}
	out := toLibrary(l)
	out.Tags = []templateTagJSON{}
	for _, t := range tags {
		out.Tags = append(out.Tags, templateTagJSON{t.Name, t.Number, t.ID})
	}
	if out.Draft, err = s.templateDraft(c, l); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// deleteTemplateLibrary deletes a library with its history, even one that pipelines use: their
// next compile names the missing library.
func (s *Server) deleteTemplateLibrary(c *call) error {
	l, err := s.pathLibrary(c, rbac.TemplatesDelete)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteTemplateLibrary(c.ctx(), tx, l.ID); err != nil {
			return err
		}
		return c.audit(tx, "template.delete", "templatelibrary", itoa(l.ID), map[string]any{"name": l.Name})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// templateVersions lists a library's history, newest first, ?before= a version number.
func (s *Server) templateVersions(c *call) error {
	l, err := s.pathLibrary(c, rbac.TemplatesView)
	if err != nil {
		return err
	}
	before, err := strconv.Atoi(cmp.Or(c.r.URL.Query().Get("before"), "0"))
	if err != nil || before < 0 {
		return badRequest("before must be a version number")
	}
	vs, err := store.TemplateVersions(c.ctx(), s.pool, l.ID, before, 50)
	if err != nil {
		return err
	}
	items := make([]templateVersionJSON, len(vs))
	for i, v := range vs {
		items[i] = toVersion(v)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// loadVersion returns version ref of library id: "head", a number or a version id.
func (s *Server) loadVersion(c *call, id int64, ref string) (store.TemplateVersion, error) {
	var v store.TemplateVersion
	var err error
	if n, nerr := strconv.Atoi(ref); nerr == nil && n > 0 {
		v, err = store.TemplateVersionByNumber(c.ctx(), s.pool, id, n)
	} else if ref == "head" {
		v, err = store.TemplateVersionByNumber(c.ctx(), s.pool, id, 0)
	} else if versionHex.MatchString(ref) {
		v, err = store.TemplateVersionByID(c.ctx(), s.pool, id, ref)
	} else {
		return v, notFound("version")
	}
	if errors.Is(err, store.ErrNotFound) {
		return v, notFound("version")
	}
	return v, err
}

// templateVersion returns one version with its files.
func (s *Server) templateVersion(c *call) error {
	l, err := s.pathLibrary(c, rbac.TemplatesView)
	if err != nil {
		return err
	}
	v, err := s.loadVersion(c, l.ID, c.r.PathValue("version"))
	if err != nil {
		return err
	}
	if v.Files == nil {
		v.Files = map[string]string{}
	}
	writeJSON(c.w, http.StatusOK, toVersion(v))
	return nil
}

// checkTemplateFiles applies the limits of a version to files.
func checkTemplateFiles(files map[string]string) error {
	if len(files) > maxTemplateFiles {
		return unprocessable(nil, "a template library holds at most %d files", maxTemplateFiles)
	}
	total := 0
	for p, body := range files {
		if len(p) > maxTemplatePath || !templatePath.MatchString(p) || slices.Contains(strings.Split(p, "/"), "..") || slices.Contains(strings.Split(p, "/"), ".") {
			return unprocessable(nil, "file path %q must be a relative path of letters, digits, '.', '_' and '-' ending in .yml or .yaml, at most %d bytes", p, maxTemplatePath)
		}
		if len(body) > maxTemplateFileBytes {
			return unprocessable(nil, "%s is over the %d KB limit of a template file", p, maxTemplateFileBytes>>10)
		}
		if strings.ContainsRune(body, 0) {
			return unprocessable(nil, "%s holds a NUL byte, so it is not a text file", p)
		}
		total += len(body)
		// git holds a path as a file or as a folder, never both, so a push could not write it.
		for i := range len(p) {
			if _, file := files[p[:i]]; file && p[i] == '/' {
				return badRequest("%s is a file, so it cannot also be the folder of %s", p[:i], p)
			}
		}
	}
	if total > maxTemplateBytes {
		return unprocessable(nil, "the files of a version are over the %d MB limit", maxTemplateBytes>>20)
	}
	return nil
}

// addVersion adds files as the next version of library l on top of its head, under l's lock, and
// audits it as action. A head other than base is 409; files equal to the head add nothing and
// return the head with false.
func (s *Server) addVersion(c *call, tx pgx.Tx, l store.TemplateLibrary, base string, files map[string]string, message, action string, data map[string]any) (store.TemplateVersion, bool, error) {
	if err := store.LockTemplateLibrary(c.ctx(), tx, l.ID); err != nil {
		return store.TemplateVersion{}, false, err
	}
	head, err := store.TemplateVersionByNumber(c.ctx(), tx, l.ID, 0)
	if errors.Is(err, store.ErrNotFound) {
		err = nil
	}
	if err != nil {
		return head, false, err
	}
	if base != "-" && base != head.ID {
		return head, false, conflictErr("template library %s has a newer version (%d) than the one the change started from; reload it and make the change again", l.Name, head.Number)
	}
	if head.Number > 0 && maps.Equal(files, head.Files) {
		return head, false, nil
	}
	if err := checkTemplateFiles(files); err != nil {
		return head, false, err
	}
	u := c.p.User
	v := store.TemplateVersion{Number: head.Number + 1, ID: store.TemplateVersionID(head.ID, files), Parent: head.ID, Message: message,
		Files: files, AuthorID: &u.ID, Author: cmp.Or(u.DisplayName, u.Username)}
	if err := store.AddTemplateVersion(c.ctx(), tx, l.ID, v); err != nil {
		return v, false, err
	}
	data["name"], data["version"], data["id"] = l.Name, v.Number, v.ID
	v.CreatedAt = time.Now()
	return v, true, c.audit(tx, action, "templatelibrary", itoa(l.ID), data)
}

// saveTemplateVersion adds a version: the head's files with changes applied (a null content
// deletes the path), or the files of an earlier version to restore. base is the head's id the
// change started from, "" for a library without versions. Saving changes removes the caller's draft;
// a restore keeps it.
func (s *Server) saveTemplateVersion(c *call) error {
	var b struct {
		Base    string
		Changes map[string]*string
		Restore int
		Message string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if (len(b.Changes) == 0) == (b.Restore == 0) {
		return badRequest("send either changes or restore")
	}
	msg := strings.TrimSpace(b.Message)
	if len(msg) > maxCommitMessage {
		return badRequest("message must be at most %d bytes", maxCommitMessage)
	}
	if b.Base != "" && !versionHex.MatchString(b.Base) {
		return badRequest("base must be the id of the version the change started from")
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	var v store.TemplateVersion
	var added bool
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.LockTemplateLibrary(c.ctx(), tx, l.ID); err != nil {
			return err
		}
		head, err := store.TemplateVersionByNumber(c.ctx(), tx, l.ID, 0)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		files := maps.Clone(head.Files)
		if files == nil {
			files = map[string]string{}
		}
		data := map[string]any{}
		if b.Restore > 0 {
			old, err := store.TemplateVersionByNumber(c.ctx(), tx, l.ID, b.Restore)
			if errors.Is(err, store.ErrNotFound) {
				return notFound("version")
			} else if err != nil {
				return err
			}
			files, data["restored"] = old.Files, old.Number
			msg = cmp.Or(msg, fmt.Sprintf("Restore version %d", old.Number))
		} else {
			paths := slices.Sorted(maps.Keys(b.Changes))
			for _, p := range paths {
				if b.Changes[p] == nil {
					delete(files, p)
				} else {
					files[p] = *b.Changes[p]
				}
			}
			data["paths"] = paths
			msg = cmp.Or(msg, "Update "+strings.Join(paths, ", "))
		}
		v, added, err = s.addVersion(c, tx, l, b.Base, files, msg, "template.version.create", data)
		if err != nil || !added || b.Restore > 0 {
			return err
		}
		return store.DeleteTemplateDraft(c.ctx(), tx, c.p.User.ID, l.ID)
	})
	if err != nil {
		return err
	}
	if !added {
		return badRequest("the files are unchanged")
	}
	v.Files = nil
	writeJSON(c.w, http.StatusCreated, toVersion(v))
	return nil
}

// tagName reads and checks the {tag} path value: main, latest and version ids mean something else
// in a ref.
func tagName(c *call) (string, error) {
	t := c.r.PathValue("tag")
	if !templateName.MatchString(t) || t == "main" || t == "latest" || versionHex.MatchString(t) || gitprovider.CheckRef("refs/tags/"+t) != nil {
		return "", badRequest("tag must be 1 to 100 letters, digits, '.', '_' or '-', and not main, latest or a version id")
	}
	return t, nil
}

// setTemplateTag points a tag at a version, moving it when it exists.
func (s *Server) setTemplateTag(c *call) error {
	var b struct{ Version int }
	if err := decode(c, &b); err != nil {
		return err
	}
	tag, err := tagName(c)
	if err != nil {
		return err
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	v, err := s.loadVersion(c, l.ID, strconv.Itoa(b.Version))
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		tags, err := store.TemplateTags(c.ctx(), tx, l.ID)
		if err != nil {
			return err
		}
		if err := store.SetTemplateTag(c.ctx(), tx, l.ID, tag, v.Number); err != nil {
			return err
		}
		data := map[string]any{"name": l.Name, "tag": tag, "version": v.Number, "id": v.ID}
		for _, t := range tags {
			if t.Name == tag {
				changed(data, map[string]any{"version": t.Number}, map[string]any{"version": v.Number})
			}
		}
		return c.audit(tx, "template.tag.set", "templatelibrary", itoa(l.ID), data)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, templateTagJSON{tag, v.Number, v.ID})
	return nil
}

func (s *Server) deleteTemplateTag(c *call) error {
	tag, err := tagName(c)
	if err != nil {
		return err
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteTemplateTag(c.ctx(), tx, l.ID, tag); errors.Is(err, store.ErrNotFound) {
			return notFound("tag")
		} else if err != nil {
			return err
		}
		return c.audit(tx, "template.tag.delete", "templatelibrary", itoa(l.ID), map[string]any{"name": l.Name, "tag": tag})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// syncTarget is the git repository of a push or pull: a git connection the caller can see, of the
// project the body names (a library has none of its own), a repository, a branch and a folder.
type syncTarget struct {
	conn   store.Connection
	repo   string
	branch string
	folder string
	mirror *gitprovider.Mirror
	head   string // the branch head after a fetch
}

func (s *Server) openSyncTarget(c *call, b syncBody) (*syncTarget, error) {
	project := b.Project
	t := &syncTarget{repo: strings.Trim(strings.TrimSpace(b.Repo), "/"), branch: strings.TrimPrefix(strings.TrimSpace(b.Branch), "refs/heads/"),
		folder: strings.Trim(strings.TrimSpace(b.Folder), "/")}
	if err := c.project(&project); err != nil {
		return nil, err
	}
	switch {
	case project == "":
		return nil, badRequest("project must name the project of the git connection")
	case t.repo == "" || len(t.repo) > 300:
		return nil, badRequest("repo must be the repository path, at most 300 bytes")
	case gitprovider.CheckRef("refs/heads/"+t.branch) != nil:
		return nil, badRequest("branch must be a branch name")
	case !templateFolder.MatchString(t.folder) || slices.Contains(strings.Split(t.folder, "/"), ".."):
		return nil, badRequest("folder must be a relative folder of letters, digits, '.', '_' and '-'")
	}
	if s.opts.Mirrors == nil || s.opts.Sealer == nil {
		return nil, badGateway("this server reads no git repository")
	}
	var err error
	t.conn, err = store.ConnectionByName(c.ctx(), s.pool, project, b.Connection)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("connection")
	}
	if err != nil {
		return nil, err
	}
	if err := access(c, rbac.ConnectionsView, project, store.Owns(t.conn.CreatedBy, c.p.User.ID), "connection"); err != nil {
		return nil, err
	}
	// A push writes with the connection's token and a pull copies a repository of the project into
	// a global library: the same trust as committing a pipeline's YAML in that project.
	if !c.p.Can(rbac.PipelinesEdit, project) {
		return nil, missing(rbac.PipelinesEdit)
	}
	if !gitprovider.IsGit(t.conn.Kind) {
		return nil, badRequest("connection %q is %s, not a git connection", t.conn.Name, gitprovider.AConnection(t.conn.Kind))
	}
	remote, err := gitprovider.RemoteOf(s.opts.Sealer, t.conn, t.repo)
	if err != nil {
		return nil, badRequest("%v", err)
	}
	row, err := store.UpsertRepository(c.ctx(), s.pool, t.conn.ID, t.repo)
	if err != nil {
		return nil, err
	}
	t.mirror = s.opts.Mirrors.Mirror(row.ID, remote)
	if err := t.mirror.Fetch(c.ctx()); err != nil {
		return nil, hostUnreachable("%s could not be fetched: %v", t.repo, err)
	}
	if t.head, err = t.mirror.RevParse(c.ctx(), "refs/heads/"+t.branch); err != nil {
		return nil, notFound("branch " + t.branch)
	}
	return t, nil
}

// inFolder returns path relative to the target's folder, and whether it is inside it.
func (t *syncTarget) inFolder(path string) (string, bool) {
	if t.folder == "" {
		return path, true
	}
	return strings.CutPrefix(path, t.folder+"/")
}

func (t *syncTarget) record(commit string) store.TemplateSync {
	return store.TemplateSync{ConnectionID: &t.conn.ID, Repo: t.repo, Branch: t.branch, Folder: t.folder, Commit: commit}
}

type syncBody struct{ Project, Connection, Repo, Branch, Folder, Message string }

// templateBranches answers the branches of a git repository for the Sync dialog's branch picker, so
// a branch is chosen from the host's refs rather than typed. It reads only: ls-remote, no mirror
// fetch and no pin, admitted and timed out as a wizard check is. Its gates are the connection side
// of a sync: templates.edit on the library (the route) and connections.view on the connection of the
// project the body names.
func (s *Server) templateBranches(c *call) error {
	var b struct{ Project, Connection, Repo string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if _, err := s.pathLibrary(c, rbac.TemplatesEdit); err != nil {
		return err
	}
	project := b.Project
	if err := c.project(&project); err != nil {
		return err
	}
	repo := strings.Trim(strings.TrimSpace(b.Repo), "/")
	switch {
	case project == "":
		return badRequest("project must name the project of the git connection")
	case b.Connection == "" || repo == "":
		return badRequest("send connection and repo")
	}
	if s.opts.Mirrors == nil || s.opts.Sealer == nil {
		return badGateway("this server reads no git repository")
	}
	conn, err := store.ConnectionByName(c.ctx(), s.pool, project, b.Connection)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("connection")
	}
	if err != nil {
		return err
	}
	if err := access(c, rbac.ConnectionsView, project, store.Owns(conn.CreatedBy, c.p.User.ID), "connection"); err != nil {
		return err
	}
	if !gitprovider.IsGit(conn.Kind) {
		return badRequest("connection %q is %s, not a git connection", conn.Name, gitprovider.AConnection(conn.Kind))
	}
	remote, err := gitprovider.RemoteOf(s.opts.Sealer, conn, repo)
	if err != nil {
		return badRequest("%v", err)
	}
	release, err := s.admitCheck(c)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(c.ctx(), 2*time.Minute)
	defer cancel()
	// ls-remote needs no mirror folder, so the repository may not exist yet: 0 names none.
	return s.writeBranches(ctx, c, repo, s.opts.Mirrors.Mirror(0, remote))
}

// pushTemplates commits the library's head version into the folder of a branch as one commit by
// the caller, so the folder's .yml and .yaml files are then exactly the library's files. A push to
// the repository root deletes nothing.
// shortcut: the push goes straight to the branch, as the YAML editor's does; add "push to a new branch and open a pull request" when teams protect the branch (TD-144).
func (s *Server) pushTemplates(c *call) error {
	var b syncBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if len(b.Message) > maxCommitMessage {
		return badRequest("message must be at most %d bytes", maxCommitMessage)
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	head, err := store.TemplateVersionByNumber(c.ctx(), s.pool, l.ID, 0)
	if errors.Is(err, store.ErrNotFound) {
		return badRequest("template library %s has no version to push", l.Name)
	} else if err != nil {
		return err
	}
	t, err := s.openSyncTarget(c, b)
	if err != nil {
		return err
	}
	existing, err := t.mirror.YAMLFiles(c.ctx(), t.head, 100000)
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	for _, p := range existing {
		// At the repository root the YAML files are not the library's alone (pipelines, compose
		// files), so a root push adds and updates but never deletes.
		if rel, ok := t.inFolder(p); ok && t.folder != "" {
			if _, keep := head.Files[rel]; !keep {
				files[p] = nil
			}
		}
	}
	for p, body := range head.Files {
		files[strings.TrimPrefix(t.folder+"/"+p, "/")] = []byte(body)
	}
	msg := cmp.Or(strings.TrimSpace(b.Message), fmt.Sprintf("Templates %s version %d: %s", l.Name, head.Number, head.Message))
	u := c.p.User
	author := gitprovider.Author{Name: cmp.Or(u.DisplayName, u.Username), Email: cmp.Or(u.Email, u.Username+"@ci.invalid")}
	commit, err := t.mirror.CommitFiles(c.ctx(), t.branch, t.head, files, msg+"\n", author)
	unchanged := errors.Is(err, gitprovider.ErrUnchanged)
	switch {
	case unchanged:
		commit = t.head
	case errors.Is(err, gitprovider.ErrMoved):
		return conflictErr("%s has new commits since it was read; push again", t.branch)
	case err != nil:
		return badGateway("the git host did not take the commit: %v", err)
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.SetTemplateSync(c.ctx(), tx, l.ID, t.record(commit)); err != nil {
			return err
		}
		return c.audit(tx, "template.push", "templatelibrary", itoa(l.ID), map[string]any{"name": l.Name, "project": t.conn.Project,
			"version": head.Number, "connection": t.conn.Name, "repo": t.repo, "branch": t.branch, "folder": t.folder, "commit": commit})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"commit": commit, "version": head.Number, "unchanged": unchanged})
	return nil
}

// templateFolders lists the folders of a branch that hold .yml or .yaml files, at any depth, with
// how many a pull of each would read; "" is the repository root, listed whenever the branch holds one.
// Only the first maxCheckFiles files are counted, as the wizard's branch check lists them.
func (s *Server) templateFolders(c *call) error {
	var b syncBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if _, err := s.pathLibrary(c, rbac.TemplatesEdit); err != nil {
		return err
	}
	b.Folder = ""
	t, err := s.openSyncTarget(c, b)
	if err != nil {
		return err
	}
	paths, err := t.mirror.YAMLFiles(c.ctx(), t.head, maxCheckFiles+1)
	if err != nil {
		return err
	}
	truncated := len(paths) > maxCheckFiles
	counts := map[string]int{}
	for _, p := range paths[:min(len(paths), maxCheckFiles)] {
		counts[""]++ // the root pulls every file of the branch
		for i, ch := range p {
			if ch == '/' {
				counts[p[:i]]++
			}
		}
	}
	type folder struct {
		Path  string `json:"path"`
		Files int    `json:"files"`
	}
	folders := []folder{}
	for _, p := range slices.Sorted(maps.Keys(counts)) {
		// A folder a pull would refuse (a space, say) is not offered.
		if templateFolder.MatchString(p) {
			folders = append(folders, folder{p, counts[p]})
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"folders": folders, "truncated": truncated})
	return nil
}

// pullTemplates reads the .yml and .yaml files under the folder at the branch head and adds them
// as a version when they differ from the head.
func (s *Server) pullTemplates(c *call) error {
	var b syncBody
	if err := decode(c, &b); err != nil {
		return err
	}
	l, err := s.pathLibrary(c, rbac.TemplatesEdit)
	if err != nil {
		return err
	}
	t, err := s.openSyncTarget(c, b)
	if err != nil {
		return err
	}
	paths, err := t.mirror.YAMLFiles(c.ctx(), t.head, 100000)
	if err != nil {
		return err
	}
	files := map[string]string{}
	for _, p := range paths {
		rel, ok := t.inFolder(p)
		if !ok {
			continue
		}
		if len(files) == maxTemplateFiles {
			return unprocessable(nil, "%s has more than %d template files under '%s'", t.repo, maxTemplateFiles, t.folder)
		}
		body, err := t.mirror.ReadFile(c.ctx(), t.head, p)
		if err != nil {
			return unprocessable(nil, "%v", err)
		}
		files[rel] = string(body)
	}
	// An empty pull would replace every file with nothing; usually the folder name is wrong.
	if len(files) == 0 {
		return unprocessable(nil, "no .yml or .yaml files under '%s' on %s@%s; check the folder (a path in the repository, not a branch)", t.folder, t.repo, t.branch)
	}
	msg := cmp.Or(strings.TrimSpace(b.Message), fmt.Sprintf("Pull from %s@%s %s", t.repo, t.branch, t.head[:8]))
	var v store.TemplateVersion
	var added bool
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		v, added, err = s.addVersion(c, tx, l, "-", files, msg, "template.pull", map[string]any{"project": t.conn.Project, "connection": t.conn.Name,
			"repo": t.repo, "branch": t.branch, "folder": t.folder, "commit": t.head})
		if err != nil {
			return err
		}
		return store.SetTemplateSync(c.ctx(), tx, l.ID, t.record(t.head))
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"commit": t.head, "version": v.Number, "unchanged": !added})
	return nil
}
