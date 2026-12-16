// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/store"
)

// maxAgentUpload is the largest agent file the server accepts, matching the limit the agent's own
// DownloadUpdate reads with, so nothing can be stored that every agent would truncate.
const maxAgentUpload = 256 << 20

// Uploader is an object store the server streams an upload into. The S3 store is one. A presigned
// browser PUT is deliberately not used: an on-prem bucket usually has no CORS rules, and the
// server would have to trust a hash a browser computed over bytes the server never saw (ADR 0058).
type Uploader interface {
	Upload(ctx context.Context, key string, r io.Reader) (int64, error)
}

type agentVersionJSON struct {
	Version   string                   `json:"version"`
	CreatedBy string                   `json:"createdBy,omitempty"`
	CreatedAt string                   `json:"createdAt"`
	Files     []store.AgentVersionFile `json:"files"`
	Running   int                      `json:"running"`
	Updating  int                      `json:"updating"`
	Failed    int                      `json:"failed"`
	Default   bool                     `json:"default"`
}

// agentVersions lists the uploaded versions with their files and how many agents report, are
// updating to, or failed on each.
func (s *Server) agentVersions(c *call) error {
	vs, err := store.ListAgentVersions(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	items := make([]agentVersionJSON, len(vs))
	for i, v := range vs {
		items[i] = agentVersionJSON{Version: v.Version, CreatedBy: v.CreatedBy, CreatedAt: ts(v.CreatedAt),
			Files: v.Files, Running: v.Running, Updating: v.Updating, Failed: v.Failed, Default: v.Default}
		if items[i].Files == nil {
			items[i].Files = []store.AgentVersionFile{}
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": items})
	return nil
}

// uploadAgentVersion stores the body as the agent file the path names, and records it. The name
// carries the version, because the server cannot read a version out of a binary built without
// ldflags; it checks the name against the five anchored patterns and the bytes against the header
// that name claims, and the agent is what finally verifies a binary (ADR 0058).
func (s *Server) uploadAgentVersion(c *call) error {
	f, version, err := parseAgentFileName(c.r.PathValue("name"))
	if errors.Is(err, errUnknownName) {
		return badRequest("the file name must be one of %s", agentFileNamesHelp())
	}
	if err != nil {
		return badRequest("%v", err)
	}
	up, ok := s.opts.Objects.(Uploader)
	if !ok {
		return &apiError{status: http.StatusServiceUnavailable, code: "unavailable",
			msg: "this server has no object store to keep agent versions in"}
	}
	if c.r.ContentLength > maxAgentUpload {
		return tooLargeUpload()
	}
	// The row refuses a second upload of the same file too, but checking first means the ordinary
	// re-upload does not write an object only to delete it again.
	held, err := store.AgentFilesNamed(c.ctx(), s.pool, f.name)
	if err != nil {
		return err
	}
	if _, found := pickVersion(held, version, ""); found {
		return refused(http.StatusConflict, "exists", "version %s already holds %s; a stored file is never "+
			"replaced, because an agent part-way through downloading it would fail its checksum", version, f.name)
	}

	body := bufio.NewReaderSize(http.MaxBytesReader(c.w, c.r.Body, maxAgentUpload), scriptMax+1)
	if err := checkAgentFileBytes(f, body); err != nil {
		return unprocessable(nil, "%v", err)
	}
	// A random part in the key, so a refused or racing upload can never compute the key of the row
	// that won and have its own cleanup delete that row's object.
	key := fmt.Sprintf("agent-versions/%s/%s/%s", version, rand.Text(), savedName(f.name, f.name))
	h := sha256.New()
	size, err := up.Upload(c.ctx(), key, io.TeeReader(body, h))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return tooLargeUpload()
	case err != nil:
		return err
	}
	row := store.AgentVersionFile{Version: version, Name: f.name, OS: f.os, Arch: f.arch, Kind: f.kind,
		ObjectKey: key, Size: size, SHA256: hex.EncodeToString(h.Sum(nil))}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.InsertAgentVersionFile(c.ctx(), tx, row, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "agent.version.upload", "agentVersion", version,
			map[string]any{"name": f.name, "kind": f.kind, "size": size, "sha256": row.SHA256})
	})
	if err != nil {
		// WithoutCancel: the object is already stored, so it has to go even when the request that
		// stored it has gone away, or the bucket keeps bytes no row names, as importTask does.
		if derr := s.opts.Objects.Delete(context.WithoutCancel(c.ctx()), key); derr != nil {
			s.log.Error("an agent file could not be recorded and its object is left behind", "key", key, "err", derr)
		}
		if errors.Is(err, store.ErrConflict) {
			return refused(http.StatusConflict, "exists", "version %s already holds %s", version, f.name)
		}
		return err
	}
	writeJSON(c.w, http.StatusCreated, row)
	return nil
}

func tooLargeUpload() error {
	return &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large",
		msg: "an agent file must be at most " + strconv.Itoa(maxAgentUpload>>20) + " MiB"}
}

// deleteAgentVersion removes a version and queues its objects. It is refused while any agent
// reports the version or has it requested. Deleting the newest is allowed on purpose: which
// version is current is derived rather than stored, and a rule against it would leave a bad
// upload undeletable; the UI warns instead.
func (s *Server) deleteAgentVersion(c *call) error {
	version := c.r.PathValue("version")
	var use store.AgentVersionInUse
	err := s.tx(c, func(tx pgx.Tx) error {
		var err error
		if use, err = store.DeleteAgentVersion(c.ctx(), tx, version); err != nil {
			return err
		}
		return c.audit(tx, "agent.version.delete", "agentVersion", version, nil)
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFound("agent version")
	case errors.Is(err, store.ErrConflict):
		return refused(http.StatusConflict, "in_use", "version %s is in use: %d agents report it and %d "+
			"have it requested", version, use.Running, use.Requested)
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// setDefaultAgentVersion marks the version the plain download names serve (what the install
// scripts fetch) and the fleet update offer targets. Body {"version": "1.0.1"}; "" clears it, so
// the newest upload is served again.
func (s *Server) setDefaultAgentVersion(c *call) error {
	var body struct {
		Version string `json:"version"`
	}
	if err := decode(c, &body); err != nil {
		return err
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		was, err := store.DefaultAgentVersion(c.ctx(), tx)
		if err != nil {
			return err
		}
		if err := store.SetDefaultAgentVersion(c.ctx(), tx, body.Version); err != nil {
			return err
		}
		return c.audit(tx, "agent.version.default", "agentVersion", body.Version, changed(map[string]any{}, map[string]any{"version": was}, body))
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent version")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteAgentVersionFile removes one file (one platform) of a version and queues its object, keeping
// the version's other files. A binary is refused while an agent of its own platform reports or has
// requested the version; the version row goes once its last file is deleted.
func (s *Server) deleteAgentVersionFile(c *call) error {
	version := c.r.PathValue("version")
	name := c.r.PathValue("name")
	var use store.AgentVersionInUse
	err := s.tx(c, func(tx pgx.Tx) error {
		var err error
		if use, err = store.DeleteAgentVersionFile(c.ctx(), tx, version, name); err != nil {
			return err
		}
		return c.audit(tx, "agent.version.file.delete", "agentVersion", version, map[string]any{"name": name})
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFound("agent version file")
	case errors.Is(err, store.ErrConflict):
		return refused(http.StatusConflict, "in_use", "%s of version %s is in use: %d agents of that platform "+
			"report it and %d have it requested", name, version, use.Running, use.Requested)
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// pickVersion returns the file of the given version, or when version is "" the file of the default
// version def if it has one for this name, else the newest upload. The newest is chosen with the same version comparison the update button uses, so the version list,
// the download, the update offer and the downloads page never disagree about which file is
// current; the store's order breaks a tie the same way on every replica, because 1.4.0 and
// 1.4.0-rc1 compare equal.
func pickVersion(files []store.AgentVersionFile, version, def string) (store.AgentVersionFile, bool) {
	if version == "" && def != "" {
		for _, f := range files {
			if f.Version == def {
				return f, true
			}
		}
	}
	var best store.AgentVersionFile
	var found bool
	for _, f := range files {
		if version != "" {
			if f.Version == version {
				return f, true
			}
			continue
		}
		if !found || olderVersion(best.Version, f.Version) {
			best, found = f, true
		}
	}
	return best, found && version == ""
}

// agentFile resolves one served file: the uploaded version asked for, or the newest upload when
// version is "". ErrNotFound means nothing is uploaded under that name at all, and the caller
// falls back to the copy in MZ_AGENT_DIR; a name that has uploads but not this version is a
// no_such_version error instead, so the server never answers with a different build than the one
// it was asked for.
func (s *Server) agentFile(ctx context.Context, name, version string) (store.AgentVersionFile, error) {
	files, err := store.AgentFilesNamed(ctx, s.pool, name)
	if err != nil {
		return store.AgentVersionFile{}, err
	}
	def := ""
	if version == "" {
		if def, err = store.DefaultAgentVersion(ctx, s.pool); err != nil {
			return store.AgentVersionFile{}, err
		}
	}
	if f, ok := pickVersion(files, version, def); ok {
		return f, nil
	}
	if len(files) > 0 {
		return store.AgentVersionFile{}, &apiError{status: http.StatusNotFound, code: "no_such_version",
			msg: "the server holds no " + name + " of version " + version}
	}
	return store.AgentVersionFile{}, store.ErrNotFound
}

// openAgentFile opens an uploaded file's bytes. Every caller streams them: the server never
// redirects and never hands out a presigned URL for an agent file, because the agent refuses a
// redirect outright and will not follow an address off this server
// (deploy/client/internal/agent/client.go).
func (s *Server) openAgentFile(ctx context.Context, f store.AgentVersionFile) (io.ReadCloser, error) {
	b, ok := s.opts.Objects.(objects.Bytes)
	if !ok {
		return nil, errors.New("this server cannot read agent files out of its object store")
	}
	return b.Get(ctx, f.ObjectKey)
}

// versionedName is the name an uploaded file is also served under, carrying its version, so an
// agent self-updating to an older build downloads that build and not whatever is newest.
func versionedName(f store.AgentVersionFile) string {
	for _, v := range versionedFiles {
		if v.name == f.Name {
			return v.prefix + f.Version + v.suffix
		}
	}
	return f.Name
}

// Downloads serves the agent files without sign-in, so a new machine can fetch the agent before
// it has any credential (docs/agents.md). It answers the unversioned names of AgentFiles,
// which resolve to the newest upload, the versioned names of every upload, and <name>.sha256 for
// either. Nothing else is reachable: a name that is not in the table and does not parse as one of
// the five versioned patterns is a 404 before any store is touched.
//
// The bytes are always streamed. The server never redirects and never answers with a presigned
// URL here, because the agent refuses a redirect and will not follow an address off this server,
// so either would break every self-update.
func (s *Server) Downloads() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		checksum := strings.HasSuffix(name, ".sha256")
		lookup := strings.TrimSuffix(name, ".sha256")

		// Which file, and which version of it: an unversioned name means the newest upload.
		file, version := "", ""
		if f, ok := AgentFiles[lookup]; ok {
			file = f
		} else if v, ver, err := parseAgentFileName(lookup); err == nil {
			file, version = v.name, ver
		} else {
			http.NotFound(w, r)
			return
		}

		row, err := s.agentFile(r.Context(), file, version)
		switch {
		case err == nil:
			s.serveUploadedFile(w, r, name, checksum, row)
			return
		case errors.Is(err, store.ErrNotFound) && version == "":
			s.serveAgentDirFile(w, r, name, checksum, file) // nothing uploaded: the server image's copy
			return
		default:
			http.NotFound(w, r)
			return
		}
	})
}

// savedName is the name a browser saves the download of file under, asked for as name. An agent
// binary is saved as the command its own help and the docs write, minzo-client, without the platform
// and the version the address needs; a package and a script keep the name they were asked for.
func savedName(file, name string) string {
	switch file {
	case "minzo-client-linux-amd64":
		return "minzo-client"
	case "minzo-client-windows-amd64.exe":
		return "minzo-client.exe"
	}
	return name
}

// serveUploadedFile streams one uploaded file out of the bucket.
func (s *Server) serveUploadedFile(w http.ResponseWriter, r *http.Request, name string, checksum bool, f store.AgentVersionFile) {
	if checksum {
		// The digest was computed as the upload streamed through the server, so this is the hash
		// of the bytes the server stored, not one the uploader claimed.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "%s  %s\n", f.SHA256, strings.TrimSuffix(name, ".sha256"))
		return
	}
	body, err := s.openAgentFile(r.Context(), f)
	if err != nil {
		s.log.Error("an agent file could not be read out of the object store", "name", f.Name, "version", f.Version, "err", err)
		http.Error(w, "the agent file could not be read", http.StatusServiceUnavailable)
		return
	}
	defer body.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("Content-Disposition", `attachment; filename="`+savedName(f.Name, name)+`"`)
	if _, err := io.Copy(w, body); err != nil {
		s.log.Warn("an agent file download broke off", "name", f.Name, "version", f.Version, "err", err)
	}
}

// serveAgentDirFile streams the copy of file in MZ_AGENT_DIR, the fallback for a server whose
// bucket holds no uploads yet: the binaries the server image was built with.
func (s *Server) serveAgentDirFile(w http.ResponseWriter, r *http.Request, name string, checksum bool, file string) {
	path, ok := AgentFiles[file]
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(s.opts.AgentDir, path))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if checksum {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			http.Error(w, "checksum failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), strings.TrimSuffix(name, ".sha256"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+savedName(file, name)+`"`)
	http.ServeContent(w, r, name, st.ModTime(), f)
}
