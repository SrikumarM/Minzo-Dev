// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/rbac"
	"github.com/batikair/pipelines/internal/server/runs"
	"github.com/batikair/pipelines/internal/server/store"
)

var (
	errSizeMismatch = &apiError{status: http.StatusBadRequest, code: "size_mismatch",
		msg: "the stored object's size differs from the reported size; publish the artifact again"}
	errUploadExpired = &apiError{status: http.StatusGone, code: "expired", msg: "the upload expired before commit; publish the artifact again"}
)

// objectStore returns the store the artifact routes hand out URLs for.
func (s *Server) objectStore() (objects.Store, error) {
	if s.opts.Objects == nil {
		return nil, errors.New("the artifact routes need an object store")
	}
	return s.opts.Objects, nil
}

// artifactError answers a refused artifact write like any job route, a second publish of a name
// as 409 conflict and an expired upload as 410.
func artifactError(err error) error {
	var p *store.Published
	switch {
	case errors.As(err, &p):
		return conflictErr("%s", p.Msg)
	case errors.Is(err, store.ErrExpired):
		return errUploadExpired
	}
	return jobError(err)
}

// presignArtifact hands the agent a URL for one object: an upload of an artifact of its own run,
// or a download of an artifact of a run resolve may pick.
func (s *Server) presignArtifact(c *agentCall) error {
	var req protocol.PresignRequest
	if err := readJSON(c.w, c.r, &req); err != nil {
		return err
	}
	k, err := tokenKey(c, req.DispatchID)
	if err != nil {
		return err
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	run, err := store.JobRun(ctx, s.pool, k)
	if err != nil {
		return jobError(err)
	}
	switch req.Op {
	case protocol.ArtifactPut:
		if err := protocol.ArtifactNameError(req.Artifact); err != nil {
			return badRequest("%v", err)
		}
		if err := checkSize(req.Size); err != nil {
			return err
		}
		// The key comes from the gated dispatch's own run; a body runId never chooses where an upload goes.
		key, err := artifactKey(run, req.Artifact, k.Dispatch, req.File)
		if err != nil {
			return err
		}
		if err := store.MarkUpload(ctx, s.pool, k, req.Artifact, key, req.Size); err != nil {
			var p *store.Published
			if errors.As(err, &p) {
				body := protocol.PresignConflict{CommittedBy: p.CommittedBy, CommittedSHA256: p.SHA256}
				body.Error.Code, body.Error.Message = "conflict", p.Msg
				writeJSON(c.w, http.StatusConflict, body)
				return nil
			}
			return artifactError(err)
		}
		var u, contentType string
		if ns, ok := st.(objects.NamedStore); ok && req.File != "" {
			contentType = fileContentType(req.File)
			u, err = ns.PresignPutAs(ctx, key, req.Size, contentType, protocol.ArtifactURLTTL)
		} else {
			u, err = st.PresignPut(ctx, key, req.Size, protocol.ArtifactURLTTL)
		}
		if err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, protocol.PresignResponse{URL: u, ContentType: contentType})
		return nil
	case protocol.ArtifactGet:
		target, err := s.readableRun(ctx, run, cmp.Or(req.RunID, current(run)))
		if err != nil {
			return err
		}
		a, err := store.RunArtifact(ctx, s.pool, target.ID, req.Artifact)
		if errors.Is(err, store.ErrNotFound) {
			return notFound(fmt.Sprintf("artifact '%s' of run %d", req.Artifact, target.ID))
		} else if err != nil {
			return err
		}
		if a.PrunedAt != nil {
			return prunedErr(a, target.ID)
		}
		u, err := st.PresignGet(ctx, a.ObjectKey, protocol.ArtifactURLTTL)
		if err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, protocol.PresignResponse{URL: u, SHA256: a.SHA256, Size: a.Size})
		return nil
	}
	return badRequest("op must be put or get")
}

// downloadArtifact sends a signed-in reader of the run to a presigned download of one of its
// artifacts, so the bytes go from the bucket to the browser and not through the server. The
// download is saved as the original file name, or as <artifact>.tar.gz for a folder.
func (s *Server) downloadArtifact(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	name := c.r.PathValue("name")
	a, err := store.RunArtifact(c.ctx(), s.pool, r.ID, name)
	if errors.Is(err, store.ErrNotFound) {
		return notFound(fmt.Sprintf("artifact '%s' of run %d", name, r.ID))
	} else if err != nil {
		return err
	}
	if a.PrunedAt != nil {
		return prunedErr(a, r.ID)
	}
	file, ok := objects.FileName(a.ObjectKey)
	if !ok {
		file = a.Name + ".tar.gz"
	}
	var u string
	if ns, ok := st.(objects.NamedStore); ok {
		u, err = ns.PresignGetAs(c.ctx(), a.ObjectKey, file, protocol.ArtifactURLTTL)
	} else {
		u, err = st.PresignGet(c.ctx(), a.ObjectKey, protocol.ArtifactURLTTL)
	}
	if err != nil {
		return err
	}
	c.w.Header().Set("Cache-Control", "no-store")
	http.Redirect(c.w, c.r, u, http.StatusFound)
	return nil
}

// commitArtifact records an upload once the stored object has the reported size (R4).
func (s *Server) commitArtifact(c *agentCall) error {
	var req protocol.CommitRequest
	if err := readJSON(c.w, c.r, &req); err != nil {
		return err
	}
	k, err := tokenKey(c, req.DispatchID)
	if err != nil {
		return err
	}
	if err := protocol.ArtifactNameError(req.Artifact); err != nil {
		return badRequest("%v", err)
	}
	if b, err := hex.DecodeString(req.SHA256); err != nil || len(b) != 32 || strings.ToLower(req.SHA256) != req.SHA256 {
		return badRequest("sha256 must be 64 lowercase hex digits")
	}
	if err := checkSize(req.Size); err != nil {
		return err
	}
	if err := checkProperties(req.Properties); err != nil {
		return err
	}
	// A step builds properties from expanded macros, which the agent does not mask (R20).
	if len(req.Properties) > 0 && string(req.Properties) != "null" {
		m, err := s.masker(c, k.Dispatch)
		if err != nil {
			return err
		}
		d := json.NewDecoder(bytes.NewReader(req.Properties))
		d.UseNumber()
		var props any
		d.Decode(&props) // checkProperties read it as an object
		req.Properties, _ = json.Marshal(maskJSON(m, props))
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	// The gate first, so a wrong token never reaches the store; then the size, outside any
	// transaction, so a slow store holds no row lock.
	run, err := store.JobRun(ctx, s.pool, k)
	if err != nil {
		return jobError(err)
	}
	key, err := artifactKey(run, req.Artifact, k.Dispatch, req.File)
	if err != nil {
		return err
	}
	switch size, err := st.Size(ctx, key); {
	case errors.Is(err, objects.ErrNotFound):
		return errUploadExpired
	case err != nil:
		return err
	case size != req.Size:
		return errSizeMismatch
	}
	created, err := store.CommitArtifact(ctx, s.pool, k, store.NewArtifact{Name: req.Artifact, ObjectKey: key, SHA256: req.SHA256,
		Size: req.Size, Properties: req.Properties})
	if err != nil {
		return artifactError(err)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(c.w, status, protocol.ResolvedArtifact{Name: req.Artifact, SHA256: req.SHA256, Size: req.Size})
	return nil
}

// artifactKey is the object key of an upload: a folder's tar.gz, or with file set one file stored
// as it is under its own name.
func artifactKey(run store.Run, artifact string, dispatch int64, file string) (string, error) {
	if file == "" {
		return objects.Key(run.Project, run.Pipeline, run.ID, artifact, dispatch), nil
	}
	if err := objects.CheckFileName(file); err != nil {
		return "", badRequest("%v", err)
	}
	return objects.FileKey(run.Project, run.Pipeline, run.ID, artifact, dispatch, file), nil
}

// fileContentType is the Content-Type an uploaded file is stored with: the one its extension names.
func fileContentType(file string) string {
	return cmp.Or(mime.TypeByExtension(strings.ToLower(path.Ext(file))), "application/octet-stream")
}

func checkSize(n int64) error {
	if n < 0 || n > protocol.MaxArtifactSize {
		return badRequest("an artifact archive must be at most %d bytes", int64(protocol.MaxArtifactSize))
	}
	return nil
}

func prunedErr(a store.Artifact, runID int64) error {
	return &apiError{status: http.StatusNotFound, code: "not_found",
		msg: fmt.Sprintf("artifact '%s' of run %d was pruned by retention", a.Name, runID)}
}

// checkProperties accepts nothing, or a JSON object of at most protocol.MaxArtifactProperties bytes
// whose keys start with user- (R8, R50).
// maskJSON masks every string, key and number in v, at any depth; a number that held a secret
// becomes a string (R20).
func maskJSON(m *mask.Masker, v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[m.Mask(k)] = maskJSON(m, x)
		}
		return out
	case []any:
		for i, x := range v {
			v[i] = maskJSON(m, x)
		}
	case string:
		return m.Mask(v)
	case json.Number:
		if s := m.Mask(v.String()); s != v.String() {
			return s
		}
	}
	return v
}

func checkProperties(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if len(raw) > protocol.MaxArtifactProperties {
		return badRequest("properties must be at most %d bytes", protocol.MaxArtifactProperties)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return badRequest("properties must be a JSON object")
	}
	for k := range m {
		if !strings.HasPrefix(k, "user-") {
			return badRequest("property '%s' must start with user-", k)
		}
	}
	return nil
}

// resolveArtifacts names the run an ArtifactDownload@1 step's inputs select, and its artifacts
// that are not pruned (KTD7).
func (s *Server) resolveArtifacts(c *agentCall) error {
	var req protocol.ResolveRequest
	if err := readJSON(c.w, c.r, &req); err != nil {
		return err
	}
	k, err := tokenKey(c, req.DispatchID)
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	run, err := store.JobRun(ctx, s.pool, k)
	if err != nil {
		return jobError(err)
	}
	id, err := s.pickRun(ctx, run, req)
	if err != nil {
		return err
	}
	target, err := s.readableRun(ctx, run, id)
	if err != nil {
		return err
	}
	all, err := store.RunArtifacts(ctx, s.pool, target.ID)
	if err != nil {
		return err
	}
	out := protocol.ResolveResponse{RunID: target.ID, BuildNumber: target.BuildNumber, Artifacts: []protocol.ResolvedArtifact{}}
	for _, a := range all {
		if req.Artifact != "" && !strings.EqualFold(a.Name, req.Artifact) {
			continue
		}
		if a.PrunedAt != nil {
			if req.Artifact != "" {
				return prunedErr(a, target.ID)
			}
			continue
		}
		file, _ := objects.FileName(a.ObjectKey)
		out.Artifacts = append(out.Artifacts, protocol.ResolvedArtifact{Name: a.Name, SHA256: a.SHA256, Size: a.Size, File: file})
	}
	if req.Artifact != "" && len(out.Artifacts) == 0 {
		return notFound(fmt.Sprintf("artifact '%s' of run %d", req.Artifact, target.ID))
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// current is the run a current download reads: a redeploy run's source, else the run itself (R23).
func current(run store.Run) int64 {
	if run.RedeployOfRunID != nil {
		return *run.RedeployOfRunID
	}
	return run.ID
}

// errPinnedOnly refuses a run picked by rule in a redeploy run (R51).
var errPinnedOnly = forbidden("redeploy", "a redeploy deploys only pinned bytes: download from current, a pipeline resource or a run id (pipelineId), not by latest, latestFromBranch or a triggering run that was not pinned")

// pickRun returns the id of the run req selects, for run (docs/tasks/ArtifactDownload.md step 1).
func (s *Server) pickRun(ctx context.Context, run store.Run, req protocol.ResolveRequest) (int64, error) {
	redeploy := run.RedeployOfRunID != nil
	switch req.BuildType {
	case "", "current":
		return current(run), nil
	case "specific":
	default:
		return pinnedRun(run, req.BuildType)
	}
	if req.Definition == "" {
		return 0, badRequest("definition is required when buildType is specific")
	}
	project := cmp.Or(req.Project, run.Project)
	if strings.EqualFold(project, run.Project) {
		project = run.Project
	} else {
		// The project may be given by id.
		id, perr := strconv.ParseInt(project, 10, 64)
		own, err := store.ListProjects(ctx, s.pool, []string{run.Project}, 0, 1)
		if err != nil {
			return 0, err
		}
		if perr != nil || len(own) == 0 || own[0].ID != id {
			return 0, crossProject(project)
		}
		project = run.Project
	}
	pl, err := store.PipelineByName(ctx, s.pool, project, req.Definition)
	if errors.Is(err, store.ErrNotFound) {
		if id, perr := strconv.ParseInt(req.Definition, 10, 64); perr == nil {
			pl, err = store.PipelineByID(ctx, s.pool, id)
		}
	}
	if errors.Is(err, store.ErrNotFound) || err == nil && pl.Project != run.Project {
		return 0, notFound(fmt.Sprintf("pipeline '%s' in project '%s'", req.Definition, project))
	} else if err != nil {
		return 0, err
	}
	version := cmp.Or(req.BuildVersionToDownload, "latest")
	if version == "specific" {
		id, err := strconv.ParseInt(req.PipelineID, 10, 64)
		if err != nil {
			return 0, badRequest("pipelineId must be a run id")
		}
		r, err := store.RunByID(ctx, s.pool, id)
		if errors.Is(err, store.ErrNotFound) || err == nil && r.PipelineID != pl.ID {
			return 0, notFound(fmt.Sprintf("run %d of pipeline '%s'", id, pl.Name))
		}
		return id, err
	}
	if req.SpecificBuildWithTriggering {
		for _, e := range runs.PipelineEntries(run.Resources) {
			if e.Pipeline == pl.ID && e.Run != 0 {
				return e.Run, nil
			}
		}
	}
	if redeploy {
		return 0, errPinnedOnly
	}
	if req.Tags != "" {
		// shortcut: runs carry no tags, so a tags filter matches no run, add run tags with the
		// build.addbuildtag command (TD-58).
		return 0, errNoTags
	}
	results := []string{protocol.Succeeded}
	if req.AllowPartiallySucceededBuilds {
		results = append(results, protocol.SucceededWithIssues)
	}
	if req.AllowFailedBuilds {
		results = append(results, protocol.Failed)
	}
	branch := ""
	switch version {
	case "latest":
	case "latestFromBranch":
		branch = cmp.Or(req.BranchName, "refs/heads/master")
		if !strings.HasPrefix(branch, "refs/") {
			branch = "refs/heads/" + branch
		}
	default:
		return 0, badRequest("buildVersionToDownload must be latest, latestFromBranch or specific")
	}
	r, err := store.NewestRun(ctx, s.pool, pl.ID, branch, results)
	if errors.Is(err, store.ErrNotFound) {
		return 0, notFound(fmt.Sprintf("a run of pipeline '%s' that matches", pl.Name))
	}
	return r.ID, err
}

var errNoTags = badRequest("run tags are not supported: a tags filter matches no run")

// pinnedRun returns the run pipeline resource alias pinned for run (R24, R37).
func pinnedRun(run store.Run, alias string) (int64, error) {
	e, ok := runs.PipelineEntries(run.Resources)[alias]
	if !ok {
		return 0, badRequest("buildType must be current, specific or a pipeline resource alias; '%s' is none", alias)
	}
	if e.Run != 0 {
		return e.Run, nil
	}
	var p plan.Plan
	if json.Unmarshal(run.Plan, &p) == nil {
		for _, r := range p.Resources.Pipelines {
			if r.Alias == alias && len(r.Tags) > 0 {
				return 0, errNoTags
			}
		}
	}
	return 0, notFound(fmt.Sprintf("a run pinned by pipeline resource '%s'", alias))
}

func crossProject(project string) error {
	return forbidden("cross_project", "downloads from another project's runs are not supported (project '%s')", project)
}

// readableRun returns run id if run may read its artifacts (KTD7): a fork pull request run reads
// only its own artifacts and no other run reads a fork run's (R49), and a run reads only runs of
// its own project (R16).
func (s *Server) readableRun(ctx context.Context, run store.Run, id int64) (store.Run, error) {
	if id == run.ID {
		return run, nil
	}
	target, err := store.RunByID(ctx, s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return target, notFound(fmt.Sprintf("run %d", id))
	} else if err != nil {
		return target, err
	}
	switch {
	case target.ID != run.ID && run.IsFork():
		return target, forbidden("fork", "a pull request run from a fork reads only its own artifacts")
	case target.ID != run.ID && target.IsFork():
		return target, forbidden("fork", "artifacts of a pull request run from a fork are readable only by that run")
	case target.Project != run.Project:
		// shortcut: no run reads another project's artifacts, add a grant on the source project,
		// checked here, when teams need to share artifacts across projects (TD-57).
		return target, crossProject(target.Project)
	}
	return target, nil
}
