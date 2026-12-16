// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"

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
	// A role with agents.update but not binaries.manage may roll agents forward but not publish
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
		!strings.HasSuffix(keys[0], "/minzo-client") {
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
		"minzo-client":                   elf + " new", // and so is the short one
	} {
		w := serveDownload(e, name)
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("%s: %d %q, want %q", name, w.Code, w.Body.String(), want)
		}
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("%s was answered with a redirect to %s; every agent refuses one", name, loc)
		}
		if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="minzo-client"` {
			t.Errorf("%s: Content-Disposition %q, want it saved as minzo-client", name, cd)
		}
	}
	sum := sha256.Sum256([]byte(elf + " old"))
	w := serveDownload(e, "minzo-client-linux-amd64-1.4.0.sha256")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), hex.EncodeToString(sum[:])) {
		t.Errorf("checksum: %d %q", w.Code, w.Body.String())
	}
	sum = sha256.Sum256([]byte(elf + " new"))
	if w := serveDownload(e, "minzo-client.sha256"); w.Body.String() != hex.EncodeToString(sum[:])+"  minzo-client\n" {
		t.Errorf("checksum of the short name: %d %q", w.Code, w.Body.String())
	}
	// Nothing is uploaded for Windows, so its short name must not answer with the Linux file.
	if w := serveDownload(e, "minzo-client.exe"); w.Code != http.StatusNotFound {
		t.Errorf("minzo-client.exe without a Windows upload answered %d, want 404", w.Code)
	}
	// A version that was never uploaded is a 404, not the newest one under a wrong name.
	if w := serveDownload(e, "minzo-client-linux-amd64-1.9.9"); w.Code != http.StatusNotFound {
		t.Errorf("an unknown version answered %d, want 404", w.Code)
	}
}

func TestSavedName(t *testing.T) {
	for _, c := range []struct{ file, name, want string }{
		{"minzo-client-windows-amd64.exe", "minzo-client-windows-amd64-1.0.5.exe", "minzo-client.exe"},
		{"minzo-client-linux-amd64", "minzo-client-linux-amd64", "minzo-client"},
		{"minzo-client-linux-amd64.tar.gz", "minzo-client-linux-amd64-1.0.5.tar.gz", "minzo-client-linux-amd64-1.0.5.tar.gz"},
		{"install-agent.ps1", "install-agent.ps1", "install-agent.ps1"},
	} {
		if got := savedName(c.file, c.name); got != c.want {
			t.Errorf("savedName(%q, %q) = %q, want %q", c.file, c.name, got, c.want)
		}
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

// TestRollbackAnAgentToAnUploadedVersion covers the whole chain this milestone exists for: an
// agent on the newest build is sent back to an older uploaded one, is offered exactly that build,
// and reaching it finishes the update instead of leaving the agent drained (ADR 0058).
func TestRollbackAnAgentToAnUploadedVersion(t *testing.T) {
	e := newEnvWith(t, Options{Objects: objectstest.New(t)})
	admin := e.session(e.user("admin", global("admin")))
	store.CreatePool(ctx, e.pool, "linux", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	id, secret := e.agent(rt, "a1", "linux")
	uploadFile(t, e, "minzo-client-linux-amd64-1.4.0", elf+" old")
	uploadFile(t, e, "minzo-client-linux-amd64-1.5.0", elf+" new")
	old := listVersions(t, e, admin)
	var sum140 string
	for _, v := range old {
		if v.Version == "1.4.0" {
			sum140 = v.Files[0].SHA256
		}
	}

	beat := func(b protocol.HeartbeatRequest) protocol.HeartbeatResponse {
		t.Helper()
		var out protocol.HeartbeatResponse
		if err := json.Unmarshal(e.heartbeat(secret, b).want(http.StatusOK).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	idle := func(v string) protocol.HeartbeatRequest {
		return protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: v}
	}
	update := func(body any) resp {
		return e.do(req{method: "POST", path: "/api/agents/" + itoa(id) + "/update", cookie: admin, csrf: true, body: body})
	}
	beat(idle("1.5.0")) // the agent is on the newest build

	// No version, and an empty object, both mean "the newest", which it already runs.
	update(nil).want(http.StatusConflict)
	update(map[string]any{}).want(http.StatusConflict)
	// A version nothing was uploaded for is a 404, not the newest under another name.
	update(map[string]any{"version": "9.9.9"}).want(http.StatusNotFound)
	update(map[string]any{"version": "../etc/passwd"}).want(http.StatusBadRequest)

	// The rollback itself.
	update(map[string]any{"version": "1.4.0"}).want(http.StatusAccepted)
	rows := e.audits("agent.update.request")
	if len(rows) != 1 || rows[0].Data["version"] != "1.4.0" || rows[0].Data["from"] != "1.5.0" ||
		rows[0].Data["rollback"] != true {
		t.Fatalf("audit rows %+v", rows)
	}
	// The agent is offered 1.4.0 under its versioned name with 1.4.0's digest, not the newest
	// build: that mismatch is the bug that left an agent drained for ever.
	got := beat(idle("1.5.0")).Update
	if got == nil || got.Version != "1.4.0" || got.URL != "/download/minzo-client-linux-amd64-1.4.0" || got.SHA256 != sum140 {
		t.Fatalf("the agent was offered %+v, want 1.4.0 and sha %s", got, sum140)
	}
	// Installing it completes the update: the request clears and nothing is offered again.
	if u := beat(idle("1.4.0")).Update; u != nil {
		t.Fatalf("after the rollback the agent was offered %+v", u)
	}
	var status string
	var requested *string
	e.pool.QueryRow(ctx, "SELECT update_status, update_requested_version FROM agents WHERE id = $1", id).
		Scan(&status, &requested)
	if status != "done" || requested != nil {
		t.Fatalf("after the rollback: status %q, requested %v; want done and cleared", status, requested)
	}
	if u := beat(protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.4.0"}); u.Drain {
		t.Fatal("the agent is still drained after the rollback finished")
	}

	// The pool route takes a version too, and rolls the whole pool back.
	w := e.do(req{method: "POST", path: "/api/pools/" + itoa(e.poolID("linux")) + "/agents/update",
		cookie: admin, csrf: true, body: map[string]any{"version": "1.5.0"}}).want(http.StatusAccepted)
	if !strings.Contains(w.Body.String(), `"agents":1`) {
		t.Fatalf("pool update body %s", w.Body.String())
	}
}

// TestUpdateRefusesAVersionDeletedMidRequest covers the lock. The version is resolved outside the
// update's transaction, so a delete committing in between would leave the agent asked for a
// version that is gone -- and an agent with a pending update claims no work, so it would be
// drained for ever. The share lock turns that race into a 409.
func TestUpdateRefusesAVersionDeletedMidRequest(t *testing.T) {
	e := newEnvWith(t, Options{Objects: objectstest.New(t)})
	admin := e.session(e.user("admin", global("admin")))
	store.CreatePool(ctx, e.pool, "linux", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	id, secret := e.agent(rt, "a1", "linux")
	uploadFile(t, e, "minzo-client-linux-amd64-1.4.0", elf+" old")
	uploadFile(t, e, "minzo-client-linux-amd64-1.5.0", elf+" new")
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.3.0"}).want(http.StatusOK)

	// Hold a delete of 1.5.0 open with its FOR UPDATE taken, so the update request below blocks
	// on the same row rather than racing it by luck.
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteAgentVersion(ctx, tx, "1.5.0"); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		done <- e.do(req{method: "POST", path: "/api/agents/" + itoa(id) + "/update",
			cookie: admin, csrf: true, body: map[string]any{"version": "1.5.0"}}).Code
	}()
	// Let the request reach the lock, then let the delete win.
	time.Sleep(200 * time.Millisecond)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != http.StatusConflict {
		t.Fatalf("an update to a version deleted mid-request answered %d, want 409", code)
	}
	var requested *string
	e.pool.QueryRow(ctx, "SELECT update_requested_version FROM agents WHERE id = $1", id).Scan(&requested)
	if requested != nil {
		t.Fatalf("the agent was left asking for %q, which no longer exists", *requested)
	}
}

// The default version wins for the plain name when it has that file; otherwise the newest does.
func TestPickVersionDefault(t *testing.T) {
	files := []store.AgentVersionFile{{Version: "1.0.2"}, {Version: "1.0.1"}}
	for _, c := range []struct{ version, def, want string }{
		{"", "", "1.0.2"}, {"", "1.0.1", "1.0.1"}, {"", "0.9.0", "1.0.2"}, {"1.0.2", "1.0.1", "1.0.2"},
	} {
		if f, ok := pickVersion(files, c.version, c.def); !ok || f.Version != c.want {
			t.Errorf("pickVersion(%q, %q) = %q, %v; want %q", c.version, c.def, f.Version, ok, c.want)
		}
	}
}
