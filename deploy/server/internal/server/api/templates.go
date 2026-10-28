// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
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

// templateRoutes declares the template library routes (ADR 0027); table appends them.
func (s *Server) templateRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Project}, h: h}
	}
	return []route{
		r("GET", "/api/projects/{p}/templates", rbac.TemplatesView, s.templateLibraries),
		r("POST", "/api/projects/{p}/templates", rbac.TemplatesCreate, s.createTemplateLibrary),
		r("GET", "/api/projects/{p}/templates/{id}", rbac.TemplatesView, s.templateLibrary),
		r("DELETE", "/api/projects/{p}/templates/{id}", rbac.TemplatesDelete, s.deleteTemplateLibrary),
		r("GET", "/api/projects/{p}/templates/{id}/versions", rbac.TemplatesView, s.templateVersions),
		r("GET", "/api/projects/{p}/templates/{id}/versions/{version}", rbac.TemplatesView, s.templateVersion),
		r("POST", "/api/projects/{p}/templates/{id}/versions", rbac.TemplatesEdit, s.saveTemplateVersion),
		r("PUT", "/api/projects/{p}/templates/{id}/tags/{tag}", rbac.TemplatesEdit, s.setTemplateTag),
		r("DELETE", "/api/projects/{p}/templates/{id}/tags/{tag}", rbac.TemplatesEdit, s.deleteTemplateTag),
		r("POST", "/api/projects/{p}/templates/{id}/push", rbac.TemplatesEdit, s.pushTemplates),
		r("POST", "/api/projects/{p}/templates/{id}/pull", rbac.TemplatesEdit, s.pullTemplates),
	}
}

type templateSyncJSON struct {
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
	Project     string            `json:"project"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	CreatedAt   string            `json:"createdAt"`
	Head        int               `json:"head"`
	HeadID      string            `json:"headId"`
	HeadAt      *string           `json:"headAt"`
	Sync        *templateSyncJSON `json:"sync"`
	Tags        []templateTagJSON `json:"tags,omitempty"`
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
	out := templateLibraryJSON{ID: l.ID, Project: l.Project, Name: l.Name, Description: l.Description, CreatedAt: ts(l.CreatedAt),
		Head: l.Head, HeadID: l.HeadID, HeadAt: optTS(l.HeadAt)}
	if l.Sync.Repo != "" {
		out.Sync = &templateSyncJSON{l.Sync.Connection, l.Sync.Repo, l.Sync.Branch, l.Sync.Folder, optTS(l.Sync.At), l.Sync.Commit}
	}
	return out
}

func toVersion(v store.TemplateVersion) templateVersionJSON {
	return templateVersionJSON{v.Number, v.ID, v.Parent, v.Message, v.Author, ts(v.CreatedAt), v.Files}
}

// templateLibraries lists the project's libraries the caller can see.
func (s *Server) templateLibraries(c *call) error {
	ls, err := store.ListTemplateLibraries(c.ctx(), s.pool, c.r.PathValue("p"), c.p.Visibility(rbac.TemplatesView))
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

func (s *Server) createTemplateLibrary(c *call) error {
	var b struct{ Name, Description string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if !templateName.MatchString(b.Name) {
		return badRequest("name must be 1 to 100 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if len(b.Description) > 1000 {
		return badRequest("description must be at most 1000 bytes")
	}
	project := c.r.PathValue("p")
	// The caller will own what they create (plan R18).
	if err := access(c, rbac.TemplatesCreate, project, true, "project"); err != nil {
		return err
	}
	l := store.TemplateLibrary{Project: project, Name: b.Name, Description: strings.TrimSpace(b.Description), CreatedBy: &c.p.User.ID}
	err := s.tx(c, func(tx pgx.Tx) (err error) {
		l, err = store.CreateTemplateLibrary(c.ctx(), tx, l)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("template library %q exists in project %q", l.Name, l.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "template.create", "templatelibrary", itoa(l.ID), map[string]any{"project": l.Project, "name": l.Name})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toLibrary(l))
	return nil
}

// pathLibrary loads the {id} library of project {p} and checks perm on it.
func (s *Server) pathLibrary(c *call, perm rbac.Permission) (store.TemplateLibrary, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.TemplateLibrary{}, notFound("template library")
	}
	l, err := store.TemplateLibraryByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && l.Project != c.r.PathValue("p") {
		return l, notFound("template library")
	}
	if err != nil {
		return l, err
	}
	return l, access(c, perm, l.Project, store.Owns(l.CreatedBy, c.p.User.ID), "template library")
}

// templateLibrary returns a library with its tags.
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
		return c.audit(tx, "template.delete", "templatelibrary", itoa(l.ID), map[string]any{"project": l.Project, "name": l.Name})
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
	data["project"], data["name"], data["version"], data["id"] = l.Project, l.Name, v.Number, v.ID
	v.CreatedAt = time.Now()
	return v, true, c.audit(tx, action, "templatelibrary", itoa(l.ID), data)
}

// saveTemplateVersion adds a version: the head's files with changes applied (a null content
// deletes the path), or the files of an earlier version to restore. base is the head's id the
// change started from, "" for a library without versions.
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
		return err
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
		if err := store.SetTemplateTag(c.ctx(), tx, l.ID, tag, v.Number); err != nil {
			return err
		}
		return c.audit(tx, "template.tag.set", "templatelibrary", itoa(l.ID), map[string]any{"project": l.Project, "name": l.Name,
			"tag": tag, "version": v.Number, "id": v.ID})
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
		return c.audit(tx, "template.tag.delete", "templatelibrary", itoa(l.ID), map[string]any{"project": l.Project, "name": l.Name, "tag": tag})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// syncTarget is the git repository of a push or pull: a git connection of the library's project
// the caller can see, a repository, a branch and a folder.
type syncTarget struct {
	conn   store.Connection
	repo   string
	branch string
	folder string
	mirror *gitprovider.Mirror
	head   string // the branch head after a fetch
}

func (s *Server) openSyncTarget(c *call, l store.TemplateLibrary, conn, repo, branch, folder string) (*syncTarget, error) {
	t := &syncTarget{repo: strings.Trim(strings.TrimSpace(repo), "/"), branch: strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/"),
		folder: strings.Trim(strings.TrimSpace(folder), "/")}
	switch {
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
	t.conn, err = store.ConnectionByName(c.ctx(), s.pool, l.Project, conn)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("connection")
	}
	if err != nil {
		return nil, err
	}
	if err := access(c, rbac.ConnectionsView, l.Project, store.Owns(t.conn.CreatedBy, c.p.User.ID), "connection"); err != nil {
		return nil, err
	}
	if !gitprovider.IsGit(t.conn.Kind) {
		return nil, badRequest("connection %q is a %s connection, not a git connection", t.conn.Name, t.conn.Kind)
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

type syncBody struct{ Connection, Repo, Branch, Folder, Message string }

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
	t, err := s.openSyncTarget(c, l, b.Connection, b.Repo, b.Branch, b.Folder)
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
		return c.audit(tx, "template.push", "templatelibrary", itoa(l.ID), map[string]any{"project": l.Project, "name": l.Name,
			"version": head.Number, "connection": t.conn.Name, "repo": t.repo, "branch": t.branch, "folder": t.folder, "commit": commit})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"commit": commit, "version": head.Number, "unchanged": unchanged})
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
	t, err := s.openSyncTarget(c, l, b.Connection, b.Repo, b.Branch, b.Folder)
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
	msg := cmp.Or(strings.TrimSpace(b.Message), fmt.Sprintf("Pull from %s@%s %s", t.repo, t.branch, t.head[:8]))
	var v store.TemplateVersion
	var added bool
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		v, added, err = s.addVersion(c, tx, l, "-", files, msg, "template.pull", map[string]any{"connection": t.conn.Name,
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
