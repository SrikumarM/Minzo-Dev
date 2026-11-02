// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// uploadFile presigns a put of one file, stores body under the presigned key and commits it.
func (j job) uploadFile(name, file string, body []byte) resp {
	j.f.t.Helper()
	got := j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: name, Size: int64(len(body)), File: file})
	if got.Code != http.StatusOK {
		return got
	}
	var p protocol.PresignResponse
	decodeBody(j.f.t, got, &p)
	put, _ := http.NewRequest(http.MethodPut, p.URL, bytes.NewReader(body))
	r, err := http.DefaultClient.Do(put)
	if err != nil || r.StatusCode != http.StatusOK {
		j.f.t.Fatalf("PUT: %v %v", r, err)
	}
	r.Body.Close()
	return j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: name, SHA256: shaA, Size: int64(len(body)), File: file})
}

// A single file is stored under <dispatch>/<file>, resolves and lists with its file name, and a
// folder's archive keeps its old key and no file name.
func TestArtifactSingleFile(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	run := f.run(pl, "", store.NewRun{})
	j := f.job(run)
	j.uploadFile("build", "dev-build.zip", []byte("PK")).want(http.StatusCreated)
	j.upload("folder", []byte("archive")).want(http.StatusCreated)

	arts, _ := store.RunArtifacts(ctx, f.pool, run.ID)
	keys := map[string]string{}
	for _, a := range arts {
		keys[a.Name] = a.ObjectKey
	}
	if want := objects.FileKey("alpha", "app", run.ID, "build", j.id, "dev-build.zip"); keys["build"] != want {
		t.Errorf("file key %q, want %q", keys["build"], want)
	}
	if want := objects.Key("alpha", "app", run.ID, "folder", j.id); keys["folder"] != want {
		t.Errorf("folder key %q, want %q", keys["folder"], want)
	}
	if n, ok := objects.FileName(keys["build"]); !ok || n != "dev-build.zip" {
		t.Errorf("FileName = %q, %v", n, ok)
	}
	if _, ok := objects.FileName(keys["folder"]); ok {
		t.Error("an archive key reads as a file")
	}

	var r protocol.ResolveResponse
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "current"}).want(http.StatusOK), &r)
	got := map[string]string{}
	for _, a := range r.Artifacts {
		got[a.Name] = a.File
	}
	if got["build"] != "dev-build.zip" || got["folder"] != "" || len(got) != 2 {
		t.Errorf("resolved files %v", got)
	}

	// The run lists the file name too.
	tok := f.token(f.user("admin", global("admin")))
	detail := f.do(req{method: "GET", path: "/api/runs/" + itoa(run.ID), bearer: tok}).want(http.StatusOK).json()
	files := map[string]any{}
	for _, a := range detail["artifacts"].([]any) {
		m := a.(map[string]any)
		files[m["name"].(string)] = m["file"]
	}
	if files["build"] != "dev-build.zip" || files["folder"] != "" {
		t.Errorf("run artifacts %v", files)
	}

	// A name that is a path, or too long, is refused; a commit with another name finds no object.
	for _, name := range []string{"..", "a/b", `a\b`, "a:b", strings.Repeat("n", 256), "a\tb"} {
		j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: "bad", Size: 1, File: name}).want(http.StatusBadRequest)
	}
	j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: "other", Size: 2, File: "a.txt"}).want(http.StatusOK)
	f.objs.Put(objects.FileKey("alpha", "app", run.ID, "other", j.id, "a.txt"), []byte("xx"))
	j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "other", SHA256: shaA, Size: 2, File: "b.txt"}).want(http.StatusGone)
	j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "other", SHA256: shaA, Size: 2, File: "a.txt"}).want(http.StatusCreated)
}

// GET /api/runs/{id}/artifacts/{name}/download redirects a reader of the run to the presigned URL
// and refuses anyone else.
func TestArtifactDownloadRoute(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	run := f.run(pl, "", store.NewRun{})
	j := f.job(run)
	j.uploadFile("build", "dev-build.zip", []byte("PK")).want(http.StatusCreated)
	j.upload("folder", []byte("archive")).want(http.StatusCreated)
	admin := f.token(f.user("admin", global("admin")))
	path := "/api/runs/" + itoa(run.ID) + "/artifacts/"

	for name, key := range map[string]string{
		"build":  objects.FileKey("alpha", "app", run.ID, "build", j.id, "dev-build.zip"),
		"folder": objects.Key("alpha", "app", run.ID, "folder", j.id),
	} {
		got := f.do(req{method: "GET", path: path + name + "/download", bearer: admin}).want(http.StatusFound)
		if loc := got.Header().Get("Location"); !strings.Contains(loc, "X-Amz-Signature=") || !strings.Contains(loc, url.PathEscape(key)) {
			t.Errorf("%s: Location %q does not name %s", name, loc, key)
		}
		if got.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", name, got.Header().Get("Cache-Control"))
		}
	}
	f.do(req{method: "GET", path: path + "missing/download", bearer: admin}).want(http.StatusNotFound)

	// Anyone without runs.view on the project, and anyone not signed in, is refused.
	outsider := f.token(f.user("outsider", store.Assignment{Role: "viewer", Project: "beta"}))
	f.do(req{method: "GET", path: path + "build/download", bearer: outsider}).want(http.StatusNotFound)
	f.do(req{method: "GET", path: path + "build/download"}).want(http.StatusUnauthorized)

	// A pruned artifact cannot be downloaded.
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := store.PruneRun(ctx, tx, run.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.do(req{method: "GET", path: path + "build/download", bearer: admin}).want(http.StatusNotFound)
}
