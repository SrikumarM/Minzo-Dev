// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

func TestAgentReleaseIsHashedAndCached(t *testing.T) {
	dir := t.TempDir()
	name := "minzo-client-linux-amd64"
	contents := []byte("release one")
	if err := os.WriteFile(filepath.Join(dir, name), contents, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{opts: Options{AgentDir: dir, AgentVersion: "1.2.3"}}
	release, err := s.agentRelease("Linux", "X64", "")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(contents)
	if release.Version != "1.2.3" || release.URL != "/download/"+name || release.SHA256 != hex.EncodeToString(h[:]) {
		t.Fatalf("unexpected release: %+v", release)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("changed without restart"), 0o755); err != nil {
		t.Fatal(err)
	}
	cached, err := s.agentRelease("linux", "amd64", "")
	if err != nil || cached != release {
		t.Fatalf("cached release = %+v, %v; want %+v", cached, err, release)
	}
}

func TestAgentReleaseVersionComesFromSidecar(t *testing.T) {
	dir := t.TempDir()
	name := "minzo-client-windows-amd64.exe"
	os.WriteFile(filepath.Join(dir, name), []byte("exe"), 0o755)
	os.WriteFile(filepath.Join(dir, name+".version"), []byte("1.4.0\n"), 0o644)
	s := &Server{opts: Options{AgentDir: dir, AgentVersion: "1.0.0"}}
	if r, err := s.agentRelease("windows", "x64", ""); err != nil || r.Version != "1.4.0" {
		t.Fatalf("release = %+v, %v; want version 1.4.0", r, err)
	}
	if _, err := s.agentRelease("linux", "amd64", ""); err == nil {
		t.Fatal("a missing linux binary was published")
	}
	if _, err := s.agentRelease("darwin", "arm64", ""); err == nil {
		t.Fatal("a platform with no central binary was published")
	}
}

func TestOlderVersion(t *testing.T) {
	for _, c := range []struct {
		have, want string
		older      bool
	}{
		{"1.2.9", "1.2.10", true},
		{"1.2.10", "1.2.9", false},
		{"1.0.0", "1.0.0", false},
		{"1.0", "1.0.0", false},
		{"1.0", "1.0.1", true},
		{"dev", "1.0.0", true},
		{"", "1.0.0", true},
		{"1.0.0", "dev", false}, // never downgrade to an unnumbered build
		{"dev", "dev", false},
		{"1.2.3-rc1", "1.2.3", false}, // a release candidate compares by its number
		{"1.2.2-rc1", "1.2.3", true},
		{"2.0.0", "1.9.9", false},
		{"v1.0.0", "1.0.1", true}, // an unparsable prefix counts as unnumbered
	} {
		if got := olderVersion(c.have, c.want); got != c.older {
			t.Errorf("olderVersion(%q, %q) = %v, want %v", c.have, c.want, got, c.older)
		}
	}
}

// TestAgentUpdateRequest covers the permission, the idle-only hand-out, the claim hold and the
// failure report of an admin-triggered agent update (ADR 0034).
func TestAgentUpdateRequest(t *testing.T) {
	dir := t.TempDir()
	bin := []byte("release")
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64"), bin, 0o755)
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64.version"), []byte("1.2.0"), 0o644)
	sum := sha256.Sum256(bin)
	e := newEnvWith(t, Options{AgentDir: dir, AgentVersion: "1.0.0"})
	admin := e.token(e.user("admin", global("admin")))
	viewer := e.token(e.user("vera", global("viewer")))
	store.CreatePool(ctx, e.pool, "linux", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	id, secret := e.agent(rt, "a1", "linux")
	_, currentSecret := e.agent(rt, "a2", "linux")
	idleBeat := protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.0.0"}
	e.heartbeat(secret, idleBeat).want(http.StatusOK)
	e.heartbeat(currentSecret, protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.2.0"}).want(http.StatusOK)
	agentPath := "/api/agents/" + itoa(id) + "/update"
	poolPath := "/api/pools/" + itoa(e.poolID("linux")) + "/agents/update"
	post := func(path, bearer string) resp { return e.do(req{method: "POST", path: path, bearer: bearer}) }

	// agents.update is required, and agents.view is not enough.
	post(agentPath, viewer).want(http.StatusForbidden)
	post(poolPath, viewer).want(http.StatusForbidden)
	e.do(req{method: "POST", path: agentPath}).want(http.StatusUnauthorized)
	if n := len(e.audits("agent.update.request")); n != 0 {
		t.Fatalf("%d update requests were recorded for refused calls", n)
	}
	post("/api/agents/999/update", admin).want(http.StatusNotFound)

	// An agent already on the published version cannot be asked to update.
	var a2 int64
	e.pool.QueryRow(ctx, "SELECT id FROM agents WHERE name = 'a2'").Scan(&a2)
	post("/api/agents/"+itoa(a2)+"/update", admin).want(http.StatusConflict)

	post(agentPath, admin).want(http.StatusAccepted)
	if rows := e.audits("agent.update.request"); len(rows) != 1 || rows[0].Data["version"] != "1.2.0" {
		t.Fatalf("audit rows %+v", rows)
	}
	beat := func(b protocol.HeartbeatRequest) protocol.HeartbeatResponse {
		var out protocol.HeartbeatResponse
		if err := json.Unmarshal(e.heartbeat(secret, b).want(http.StatusOK).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// A busy agent is not handed the update; an idle one is, with the sidecar version and the hash.
	if got := beat(protocol.HeartbeatRequest{Status: protocol.StatusBusy, Version: "1.0.0"}); got.Update != nil {
		t.Fatalf("a busy agent was handed %+v", got.Update)
	}
	got := beat(idleBeat)
	if got.Update == nil || got.Update.Version != "1.2.0" || got.Update.URL != "/download/minzo-client-linux-amd64" ||
		got.Update.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("idle agent was handed %+v", got.Update)
	}

	// While the update is requested the agent claims nothing.
	linux := e.poolID("linux")
	store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: linux})
	e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: secret}).want(http.StatusNoContent)

	// A failure report keeps the old version and releases the hold.
	beat(protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.0.0", UpdateVersion: "1.2.0",
		UpdateStatus: "failed", UpdateError: "download checksum is x, want y"})
	if got := beat(idleBeat); got.Update != nil {
		t.Fatalf("a failed update was handed out again: %+v", got.Update)
	}
	as, _ := decodeList[agentJSON](t, e.do(req{method: "GET", path: "/api/agents?pool=linux", bearer: admin}))
	for _, a := range as {
		if a.ID == id && (a.UpdateStatus != "failed" || a.UpdateError == "" || a.Version != "1.0.0" || !a.UpdateAvailable) {
			t.Fatalf("agent after the failure: %+v", a)
		}
	}
	e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: secret}).want(http.StatusOK)

	// The pool call asks only the agents that are older (a2 is current).
	post(poolPath, admin).want(http.StatusAccepted)
	if rows := e.audits("agent.update.pool.request"); len(rows) != 1 || rows[0].Data["agents"] != float64(1) {
		t.Fatalf("pool audit rows %+v", rows)
	}
}

// publishAgentRelease gives e's server a Linux agent binary of the given version, once.
func publishAgentRelease(e *env, version string) {
	if e.s.opts.AgentDir != "" {
		return
	}
	dir, err := os.MkdirTemp("", "agents")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { os.RemoveAll(dir) })
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64"), []byte("release"), 0o755)
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64.version"), []byte(version), 0o644)
	e.s.opts.AgentDir = dir
	e.s.releaseOnce = sync.Once{} // an earlier GET /api/agents cached the missing binary
}

// TestHeartbeatOffersTheRequestedVersion covers the bug that blocked rollback (ADR 0058): the
// heartbeat used to answer with the newest published build whatever version the agent had been
// asked for, so an agent asked for an older one installed the newest, never matched
// update_requested_version and stayed drained for ever.
func TestHeartbeatOffersTheRequestedVersion(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64"), []byte("release"), 0o755)
	os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64.version"), []byte("1.5.0"), 0o644)
	e := newEnvWith(t, Options{AgentDir: dir, AgentVersion: "1.5.0"})
	store.CreatePool(ctx, e.pool, "linux", "", false)
	rt := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	id, secret := e.agent(rt, "a1", "linux")
	idle := protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: "1.3.0"}
	e.heartbeat(secret, idle).want(http.StatusOK)

	beat := func() protocol.HeartbeatResponse {
		var out protocol.HeartbeatResponse
		if err := json.Unmarshal(e.heartbeat(secret, idle).want(http.StatusOK).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// 1.4.0 is requested while 1.5.0 is the published build: nothing is offered, because offering
	// 1.5.0 would install a version the agent was not asked for.
	if err := store.RequestAgentUpdate(ctx, e.pool, id, "1.4.0"); err != nil {
		t.Fatal(err)
	}
	if got := beat().Update; got != nil {
		t.Fatalf("an agent asked for 1.4.0 was offered %+v", got)
	}
	// The same agent asked for the version the server holds is offered exactly that one.
	if err := store.RequestAgentUpdate(ctx, e.pool, id, "1.5.0"); err != nil {
		t.Fatal(err)
	}
	if got := beat().Update; got == nil || got.Version != "1.5.0" {
		t.Fatalf("an agent asked for 1.5.0 was offered %+v", got)
	}
}
