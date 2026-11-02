// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bytes"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestAgentAcceptance is the M5 roadmap acceptance with the default timers: a real agent
// registers, shows online, is killed, and shows offline within 60 seconds, with AgentLost on the
// job it held (AE7, F1-F3). It takes about two minutes.
func TestAgentAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about two minutes")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go tool is not on PATH, so the agent cannot be built")
	}
	bin := filepath.Join(t.TempDir(), "agenthall-client")
	build := exec.Command(goTool, "build", "-o", bin, "./cmd/agenthall-client")
	build.Dir = "../../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build agenthall-client: %v\n%s", err, out)
	}

	url := storetest.Database(t, false)
	env := map[string]string{"CI_DATABASE_URL": url, "CI_LISTEN": "127.0.0.1:0", "CI_AGENT_DIR": t.TempDir(),
		"CI_PUBLIC_URL": publicURL, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"}
	if code, _, errs := run(t, env, "bootstrap-admin", "--username", "admin"); code != 0 {
		t.Fatalf("bootstrap-admin: %s", errs)
	}
	started := time.Now()
	s := startServe(t, env)
	db := connect(t, url)
	db.Exec(ctx, "UPDATE users SET must_change_password = false WHERE username = 'admin'")
	admin, _ := store.UserByName(ctx, db, "admin")
	apiToken, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	api := func(path string, body, out any) {
		t.Helper()
		if code := post(t, s.base+path, apiToken, body, out); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	api("/api/pools", map[string]string{"name": "linux"}, nil)
	api("/api/projects", map[string]string{"name": "shop"}, nil)
	api("/api/environments", map[string]string{"project": "shop", "name": "production"}, nil)
	var rt struct{ Token string }
	api("/api/regtokens", map[string]any{"name": "e2e", "allowedPools": []string{"linux"}, "allowedEnvironments": []string{"shop/production"},
		"expiresAt": time.Now().Add(time.Hour), "maxUses": 1}, &rt)

	root := t.TempDir()
	agentEnv := []string{"CI_AGENT_CONFIG_DIR=" + filepath.Join(root, "etc"), "PATH=/usr/bin:/bin"}
	configure := exec.Command(bin, "configure", "--url", s.base, "--token", rt.Token, "--pool", "linux", "--name", "e2e-01",
		"--environment", "shop/production", "--tags", "web", "--work", filepath.Join(root, "work"), "--insecure-dev")
	configure.Env = agentEnv
	if out, err := configure.CombinedOutput(); err != nil {
		t.Fatalf("configure: %v\n%s", err, out)
	}
	var logs bytes.Buffer
	agent := exec.Command(bin, "run")
	agent.Env, agent.Stderr = agentEnv, &logs
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		agent.Process.Kill()
		agent.Wait()
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	}()

	var id int64
	waitFor(t, 30*time.Second, "the agent to come online", func() bool {
		return db.QueryRow(ctx, "SELECT id FROM agents WHERE name = 'e2e-01' AND online").Scan(&id) == nil
	})
	a, err := store.AgentByID(ctx, db, id)
	if err != nil || a.State != "idle" || len(a.Environments) != 1 || a.Environments[0].Project != "shop" || a.SystemCapabilities["Agent.OS"] != "Linux" {
		t.Fatalf("agent %+v, %v", a, err)
	}

	// The watchdog started in grace with the server; offline-within-60-s holds after it (AS15).
	time.Sleep(time.Until(started.Add(50 * time.Second)))
	if err := agent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	agent.Wait()
	var killed time.Time
	db.QueryRow(ctx, "SELECT now()").Scan(&killed)
	// A live agent would have finished any dispatch it claimed at once (R21), so the job it
	// held is put in place after the kill.
	job, _ := store.CreateDispatch(ctx, db, store.NewDispatch{PoolID: a.PoolID})
	db.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		timeout_at = now() + interval '1 hour' WHERE id = $1`, job, id)

	var offlineAt time.Time
	waitFor(t, 75*time.Second, "the agent to go offline", func() bool {
		return db.QueryRow(ctx, "SELECT offline_at FROM agents WHERE id = $1 AND NOT online", id).Scan(&offlineAt) == nil
	})
	// The bound is the 45 s timeout plus one 15 s tick after the last heartbeat, which came
	// before the kill; the extra second covers the statements' own time.
	if d := offlineAt.Sub(killed); d > 61*time.Second {
		t.Fatalf("offline %v after the kill", d)
	}
	waitFor(t, 5*time.Second, "the held job to fail", func() bool {
		d, _ := store.DispatchByID(ctx, db, job)
		return d.Status == "finished" && len(d.Issues) == 1 && d.Issues[0].Code == protocol.IssueAgentLost
	})
	if !strings.Contains(logs.String(), "agent online") {
		t.Fatalf("agent log without its start:\n%s", logs.String())
	}
}

func waitFor(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !cond(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
