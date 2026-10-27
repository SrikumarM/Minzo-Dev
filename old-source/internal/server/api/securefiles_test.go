// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// form is a multipart/form-data request body.
type form struct{ contentType, data string }

// newForm returns the upload body of a secure file.
func newForm(project, name string, content []byte) form {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("project", project)
	w.WriteField("name", name)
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
