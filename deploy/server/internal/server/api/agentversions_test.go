// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/store"
)

// elf is the smallest body the Linux binary check accepts.
const elf = "\x7fELF\x02\x01\x01 a linux binary"

// uploadFile puts one agent file on e's server as an admin, failing the test if it is refused. It
// gives e an object store first if it has none.
func uploadFile(t *testing.T, e *env, name, body string) {
	t.Helper()
	if e.s.opts.Objects == nil {
		e.s.opts.Objects = objectstest.New(t)
	}
	admin := e.session(e.user("uploader-"+name, global("admin")))
	w := e.do(req{method: "POST", path: "/api/agent-versions/" + name, cookie: admin, csrf: true, body: body})
	if w.Code != http.StatusCreated {
		t.Fatalf("uploading %s: %d %s", name, w.Code, w.Body.String())
	}
}

// TestUploadAgentVersion covers the upload: the permission, the stored object and row, the
// digest taken over the bytes the server itself stored, the 409 on a re-upload, and the refusals
// of a bad name and of bytes that are not what the name says (ADR 0058).
func TestUploadAgentVersion(t *testing.T) {
	fake := objectstest.New(t)
	e := newEnvWith(t, Options{Objects: fake})
	admin := e.session(e.user("admin", global("admin")))
	// A role with agents.update but not agents.versions may roll agents forward but not publish
	// the code they will run.
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('updater', 'Updater');
		INSERT INTO role_grants VALUES ('updater', 'agents.view', 'all'), ('updater', 'agents.update', 'all');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	updater := e.session(e.user("una", global("updater")))
	post := func(name, body, cookie string) resp {
		return e.do(req{method: "POST", path: "/api/agent-versions/" + name, cookie: cookie, csrf: true, body: body})
	}

	post("minzo-client-linux-amd64-1.4.0", elf, updater).want(http.StatusForbidden)
	e.do(req{method: "POST", path: "/api/agent-versions/minzo-client-linux-amd64-1.4.0", body: elf}).want(http.StatusUnauthorized)
	if n := len(fake.Keys()); n != 0 {
		t.Fatalf("a refused upload stored %d objects", n)
	}

	// The name is checked before anything is stored. A name holding a separator never reaches the
	// handler at all, because the mux normalises the path first; the grammar's own refusals are
	// covered by the table test in agentnames_test.go.
	post("minzo-client-linux-amd64-1.4.0-rc.1.tar.gz", elf, admin).want(http.StatusBadRequest)
	post("minzo-server-1.4.0", elf, admin).want(http.StatusBadRequest)
	// Then the bytes: a Windows executable uploaded under the Linux binary's name is refused.
	post("minzo-client-linux-amd64-1.4.0", "MZ\x90\x00", admin).want(http.StatusUnprocessableEntity)
	if n := len(fake.Keys()); n != 0 {
		t.Fatalf("a refused upload stored %d objects", n)
	}

	post("minzo-client-linux-amd64-1.4.0", elf, admin).want(http.StatusCreated)
	keys := fake.Keys()
	if len(keys) != 1 || !strings.HasPrefix(keys[0], "agent-versions/1.4.0/") ||
		!strings.HasSuffix(keys[0], "/minzo-client-linux-amd64") {
		t.Fatalf("stored keys %q", keys)
	}
	if b, _ := fake.Get(keys[0]); string(b) != elf {
		t.Fatalf("stored body %q", b)
	}
	// The recorded digest is of the bytes the server stored, not one the uploader claimed.
	sum := sha256.Sum256([]byte(elf))
	var row store.AgentVersionFile
	e.pool.QueryRow(ctx, "SELECT version, name, kind, sha256, size FROM agent_version_files").
		Scan(&row.Version, &row.Name, &row.Kind, &row.SHA256, &row.Size)
	if row.Version != "1.4.0" || row.Name != "minzo-client-linux-amd64" || row.Kind != "binary" ||
		row.SHA256 != hex.EncodeToString(sum[:]) || row.Size != int64(len(elf)) {
		t.Fatalf("row %+v", row)
	}
	if rows := e.audits("agent.version.upload"); len(rows) != 1 || rows[0].Data["name"] != "minzo-client-linux-amd64" {
		t.Fatalf("audit rows %+v", rows)
	}

	// A file is immutable: the second upload is refused and stores nothing new, because replacing
	// the object would break the checksum of any agent part-way through downloading it.
	w := post("minzo-client-linux-amd64-1.4.0", elf+" changed", admin).want(http.StatusConflict)
	if !strings.Contains(w.Body.String(), "exists") {
		t.Fatalf("re-upload body %s", w.Body.String())
	}
	if len(fake.Keys()) != 1 {
		t.Fatalf("a refused re-upload left %q", fake.Keys())
	}
	if b, _ := fake.Get(keys[0]); string(b) != elf {
		t.Fatalf("a refused re-upload replaced the stored object with %q", b)
	}

	// The other four names, so every pattern is exercised end to end.
	post("minzo-client-windows-amd64-1.4.0.exe", "MZ\x90\x00 a windows binary", admin).want(http.StatusCreated)
	post("minzo-client-linux-amd64-1.4.0.tar.gz", "\x1f\x8b\x08 a package", admin).want(http.StatusCreated)
	post("install-agent-1.4.0.sh", "#!/bin/sh\necho install\n", admin).want(http.StatusCreated)
	post("install-agent-1.4.0.ps1", "Write-Host install\n", admin).want(http.StatusCreated)

	items := listVersions(t, e, admin)
	if len(items) != 1 || items[0].Version != "1.4.0" || len(items[0].Files) != 5 || items[0].CreatedBy != "admin" {
		t.Fatalf("versions %+v", items)
	}
}

// TestUploadAgentVersionDeletesTheObjectWhenTheInsertFails covers the cleanup: an object whose
// row could not be written is deleted, so the bucket never keeps bytes no row names.
func TestUploadAgentVersionDeletesTheObjectWhenTheInsertFails(t *testing.T) {
	fake := objectstest.New(t)
	e := newEnvWith(t, Options{Objects: fake})
	admin := e.session(e.user("admin", global("admin")))
	// A row that already claims linux/amd64 as version 1.4.0's self-update binary, under another
	// name. The upload's own pre-check looks for its name and so passes, and the insert then
	// breaks the one-binary-per-platform index -- which is the race two replicas can lose.
	if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		return store.InsertAgentVersionFile(ctx, tx, store.AgentVersionFile{Version: "1.4.0",
			Name: "minzo-client-linux-amd64-held", OS: "linux", Arch: "amd64", Kind: "binary",
			ObjectKey: "agent-versions/1.4.0/held/minzo-client-linux-amd64", Size: 1, SHA256: "aa"}, 0)
	}); err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "POST", path: "/api/agent-versions/minzo-client-linux-amd64-1.4.0",
		cookie: admin, csrf: true, body: elf}).want(http.StatusConflict)
	if keys := fake.Keys(); len(keys) != 0 {
		t.Fatalf("the object of a failed insert was left in the bucket: %q", keys)
	}
	var rows int
	e.pool.QueryRow(ctx, "SELECT count(*) FROM agent_version_files WHERE name = 'minzo-client-linux-amd64'").Scan(&rows)
	if rows != 0 {
		t.Fatalf("%d rows were written by a failed insert", rows)
	}
}

// TestDeleteAgentVersion covers the delete rules and the 409 that names the counts.
func TestDeleteAgentVersion(t *testing.T) {
	fake := objectstest.New(t)
	e := newEnvWith(t, Options{Objects: fake})
	admin := e.session(e.user("admin", global("admin")))
	store.CreatePool(ctx, e.pool, "linux", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	id, _ := e.agent(rt, "a1", "linux")
	uploadFile(t, e, "minzo-client-linux-amd64-1.4.0", elf)
	uploadFile(t, e, "minzo-client-linux-amd64-1.5.0", elf+" newer")

	del := func(version string) resp {
		return e.do(req{method: "DELETE", path: "/api/agent-versions/" + version, cookie: admin, csrf: true})
	}
	del("9.9.9").want(http.StatusNotFound)

	e.pool.Exec(ctx, "UPDATE agents SET version = '1.4.0' WHERE id = $1", id)
	w := del("1.4.0").want(http.StatusConflict)
	if !strings.Contains(w.Body.String(), "in_use") || !strings.Contains(w.Body.String(), "1 agents report it") {
		t.Fatalf("delete while in use: %s", w.Body.String())
	}
	e.pool.Exec(ctx, "UPDATE agents SET version = '1.3.0', update_requested_version = '1.4.0' WHERE id = $1", id)
	w = del("1.4.0").want(http.StatusConflict)
	if !strings.Contains(w.Body.String(), "0 agents report it and 1 have it requested") {
		t.Fatalf("delete while requested: %s", w.Body.String())
	}

	// A version nothing uses goes, and its object is queued for deletion in the same transaction.
	keys := fake.Keys()
	del("1.5.0").want(http.StatusNoContent)
	var queued int
	e.pool.QueryRow(ctx, "SELECT count(*) FROM object_deletions WHERE object_key = ANY($1) AND due_at <= now()",
		keys).Scan(&queued)
	if queued != 1 {
		t.Fatalf("%d of %q were queued for deletion, want 1", queued, keys)
	}
	if items := listVersions(t, e, admin); len(items) != 1 || items[0].Version != "1.4.0" {
		t.Fatalf("versions after the delete %+v", items)
	}
}

// TestDownloadServesTheUploadedVersion covers serving: a versioned name gives that version's
// bytes, the unversioned name gives the newest, the checksum comes from the stored digest, and
// nothing is ever answered with a redirect, which every agent refuses.
func TestDownloadServesTheUploadedVersion(t *testing.T) {
	// A real bucket, not the in-memory fake: this is the one path that reads the stored bytes
	// back out and streams them, so it is worth proving against the store the server really uses.
	e := newEnvWith(t, Options{Objects: objectstest.S3(t)})
	uploadFile(t, e, "minzo-client-linux-amd64-1.4.0", elf+" old")
	uploadFile(t, e, "minzo-client-linux-amd64-1.5.0", elf+" new")

	for name, want := range map[string]string{
		"minzo-client-linux-amd64-1.4.0": elf + " old",
		"minzo-client-linux-amd64-1.5.0": elf + " new",
		"minzo-client-linux-amd64":       elf + " new", // the unversioned name is the newest upload
		"ci-agent-linux-amd64":           elf + " new", // and so is the alias from before the rename
	} {
		w := serveDownload(e, name)
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("%s: %d %q, want %q", name, w.Code, w.Body.String(), want)
		}
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("%s was answered with a redirect to %s; every agent refuses one", name, loc)
		}
	}
	sum := sha256.Sum256([]byte(elf + " old"))
	w := serveDownload(e, "minzo-client-linux-amd64-1.4.0.sha256")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), hex.EncodeToString(sum[:])) {
		t.Errorf("checksum: %d %q", w.Code, w.Body.String())
	}
	// A version that was never uploaded is a 404, not the newest one under a wrong name.
	if w := serveDownload(e, "minzo-client-linux-amd64-1.9.9"); w.Code != http.StatusNotFound {
		t.Errorf("an unknown version answered %d, want 404", w.Code)
	}
}

func listVersions(t *testing.T, e *env, cookie string) []agentVersionJSON {
	t.Helper()
	w := e.do(req{method: "GET", path: "/api/agent-versions", cookie: cookie}).want(http.StatusOK)
	var out struct{ Items []agentVersionJSON }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}
