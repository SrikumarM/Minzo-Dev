// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// form is a multipart/form-data request body.
type form struct{ contentType, data string }

// newForm is an upload's form; an empty project and name leave both out, as a replace sends it.
func newForm(project, name string, content []byte) form {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	if project != "" || name != "" {
		w.WriteField("project", project)
		w.WriteField("name", name)
	}
	fw, _ := w.CreateFormFile("file", "upload.bin")
	fw.Write(content)
	w.Close()
	return form{w.FormDataContentType(), b.String()}
}

// TestSecureFiles covers R15 and R16: an upload is sealed and capped at 1 MiB, a name is unique
// in its project and stays inside the agent's temp folder, and no answer or audit row holds
// content.
func TestSecureFiles(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	content := []byte("keystore-bytes-7d1e")
	r := e.call("POST", "/api/secure-files", newForm("platform", "release.keystore", content)).want(http.StatusCreated).json()
	if r["name"] != "release.keystore" || r["size"] != float64(len(content)) || r["uploadedBy"] != "admin" || r["uploadedAt"] == "" {
		t.Fatalf("upload answered %v", r)
	}
	var sealed []byte
	e.pool.QueryRow(ctx, "SELECT content FROM secure_files WHERE id = $1", int64(r["id"].(float64))).Scan(&sealed)
	if plain, err := e.sealer.Open(secrets.SecureFilePurpose, sealed); err != nil || !bytes.Equal(plain, content) || bytes.Contains(sealed, content) {
		t.Fatalf("stored %x: %q, %v", sealed, plain, err)
	}

	e.call("POST", "/api/secure-files", newForm("platform", "Release.Keystore", content)).want(http.StatusConflict)
	e.call("POST", "/api/secure-files", newForm("platform", "big", make([]byte, maxSecureFile+1))).want(http.StatusRequestEntityTooLarge)
	e.call("POST", "/api/secure-files", newForm("platform", "exact", make([]byte, maxSecureFile))).want(http.StatusCreated)
	for _, name := range []string{"../x", "a/b"} {
		e.call("POST", "/api/secure-files", newForm("platform", name, content)).want(http.StatusUnprocessableEntity)
	}
	noFile := func() form {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		w.WriteField("project", "platform")
		w.WriteField("name", "x")
		w.Close()
		return form{w.FormDataContentType(), b.String()}
	}()
	e.call("POST", "/api/secure-files", noFile).want(http.StatusBadRequest)
	e.call("POST", "/api/secure-files", newForm("platform", "", content)).want(http.StatusBadRequest)
	e.call("POST", "/api/secure-files", map[string]string{"project": "platform", "name": "x"}).want(http.StatusBadRequest)

	list := e.call("GET", "/api/secure-files", nil).want(http.StatusOK)
	if items := list.json()["items"].([]any); len(items) != 2 || strings.Contains(list.Body.String(), "keystore-bytes") {
		t.Fatalf("list %s", list.Body)
	}
	var n int
	e.pool.QueryRow(ctx, "SELECT count(*) FROM secure_files").Scan(&n)
	if n != 2 {
		t.Fatalf("%d files stored, want 2", n)
	}

	outsider := e.token(e.user("outsider", store.Assignment{Role: "admin", Project: "payments"}))
	path := "/api/secure-files/" + itoa(int64(r["id"].(float64)))
	e.do(req{method: "DELETE", path: path, bearer: outsider}).want(http.StatusNotFound)
	e.call("DELETE", path, nil).want(http.StatusNoContent)
	e.call("DELETE", path, nil).want(http.StatusNotFound)
	// A ref of digits means an id unless a file has that name, so no new name may be digits only (R36).
	if r := e.call("POST", "/api/secure-files", newForm("platform", "0042", content)).want(http.StatusUnprocessableEntity); !strings.Contains(r.Body.String(), "digits only") {
		t.Fatalf("0042: %s", r.Body)
	}
	e.call("POST", "/api/secure-files", newForm("platform", "v42.pfx", content)).want(http.StatusCreated)
	for _, action := range []string{"securefile.upload", "securefile.delete"} {
		a := e.audits(action)
		b, _ := json.Marshal(a)
		if len(a) == 0 || a[0].Data["name"] != "release.keystore" || a[0].Data["size"] != float64(len(content)) ||
			strings.Contains(string(b), "keystore-bytes") {
			t.Fatalf("%s: %s", action, b)
		}
	}
}

// TestSecureFilesOwnScope covers plan R18 and R20 for secure files: at securefiles.view Own a file
// someone else uploaded is absent from the list and not found.
func TestSecureFilesOwnScope(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	e.scopedRole("filesown", "securefiles.view own", "securefiles.upload own", "securefiles.delete own")
	tok := e.token(e.user("ops.ng", global("filesown")))
	theirs := e.call("POST", "/api/secure-files", newForm("platform", "theirs.pfx", []byte{1})).want(http.StatusCreated).json()
	e.do(req{method: "POST", path: "/api/secure-files", body: newForm("platform", "mine.pfx", []byte{2}), bearer: tok}).want(http.StatusCreated)
	items := e.do(req{method: "GET", path: "/api/secure-files", bearer: tok}).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "mine.pfx" {
		t.Fatalf("ops.ng lists %v", items)
	}
	e.do(req{method: "DELETE", path: "/api/secure-files/" + itoa(int64(theirs["id"].(float64))), bearer: tok}).want(http.StatusNotFound)
}

// TestSecureFileEdit covers ADR 0076's routes: rename under the upload's rules, properties, a new
// content under the same name, pipeline permissions of the file's project only, checks limited to
// approval and branch control, and a delete refused while a stage waits on the file.
func TestSecureFileEdit(t *testing.T) {
	e := newGitEnv(t, "")
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateProject(ctx, e.pool, "payments")
	f := e.call("POST", "/api/secure-files", newForm("platform", "a.pfx", []byte("one"))).want(http.StatusCreated).json()
	e.call("POST", "/api/secure-files", newForm("platform", "b.pfx", []byte("two"))).want(http.StatusCreated)
	path := "/api/secure-files/" + itoa(int64(f["id"].(float64)))

	got := e.call("PATCH", path, map[string]any{"name": "c.pfx", "properties": map[string]string{"owner": "ops"}}).want(http.StatusOK).json()
	if got["name"] != "c.pfx" || got["properties"].(map[string]any)["owner"] != "ops" || got["allPipelines"] != true {
		t.Fatalf("patch answered %v", got)
	}
	e.call("PATCH", path, map[string]any{"name": "B.PFX"}).want(http.StatusConflict)
	for _, bad := range []map[string]any{{"name": "../x"}, {"name": "42"}, {"properties": map[string]string{"a b": "x"}},
		{"properties": map[string]string{"x": strings.Repeat("v", 1001)}}, {"properties": map[string]string{"k": "1", "K": "2"}}} {
		e.call("PATCH", path, bad).want(http.StatusUnprocessableEntity)
	}
	e.call("PATCH", path, map[string]any{}).want(http.StatusBadRequest)

	if r := e.call("POST", path+"/content", newForm("", "", []byte("three!"))).want(http.StatusOK).json(); r["name"] != "c.pfx" || r["size"] != 6.0 {
		t.Fatalf("replace answered %v", r)
	}
	e.call("POST", path+"/content", newForm("", "", make([]byte, maxSecureFile+1))).want(http.StatusRequestEntityTooLarge)

	mine, theirs := consumerPipeline(t, e, "platform"), consumerPipeline(t, e, "payments")
	e.call("PUT", path+"/pipelines", map[string]any{"allPipelines": false, "pipelineIds": []int64{theirs.ID}}).want(http.StatusUnprocessableEntity)
	r := e.call("PUT", path+"/pipelines", map[string]any{"allPipelines": false, "pipelineIds": []int64{mine.ID}}).want(http.StatusOK).json()
	if ps := r["pipelines"].([]any); r["allPipelines"] != false || len(ps) != 1 || ps[0].(map[string]any)["name"] != "consumer" {
		t.Fatalf("pipelines answered %v", r)
	}

	e.call("POST", path+"/checks", []map[string]any{{"kind": "exclusive_lock", "config": map[string]any{}}}).want(http.StatusUnprocessableEntity)
	e.call("POST", path+"/checks", []map[string]any{{"kind": "branch_control", "config": map[string]any{"allowedBranches": []string{"main"}}}}).want(http.StatusOK)
	if cs := e.call("GET", path+"/checks", nil).want(http.StatusOK).Body.String(); !strings.Contains(cs, "branch_control") {
		t.Fatalf("checks %s", cs)
	}
	for _, a := range []string{"securefile.rename", "securefile.properties", "securefile.replace", "securefile.pipelines", "securefile.checks"} {
		if len(e.audits(a)) == 0 {
			t.Errorf("no %s audit row", a)
		}
	}

	run := createRun(t, e.pool, mine.ID, nil, false)
	if _, err := e.pool.Exec(ctx, `INSERT INTO run_stages (run_id, name, position, status, waiting_reason, waiting_secure_file_id)
		VALUES ($1, 'Deploy', 0, 'waiting', 'approval', $2)`, run.ID, int64(f["id"].(float64))); err != nil {
		t.Fatal(err)
	}
	e.call("DELETE", path, nil).want(http.StatusConflict)
	e.call("PATCH", path, map[string]any{"name": "d.pfx"}).want(http.StatusConflict)
	e.call("PATCH", path, map[string]any{"name": "C.pfx"}).want(http.StatusOK)
}
