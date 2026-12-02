// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// server is a running serve.
type server struct {
	base string
	stop context.CancelFunc
	done chan error
}

func startServe(t *testing.T, env map[string]string) *server {
	t.Helper()
	// Keep the first-run setup token out of the host's /var/lib (ADR 0062): a test that starts on
	// an empty database mints one and writes it.
	if env["MZ_STATE_DIR"] == "" {
		env["MZ_STATE_DIR"] = t.TempDir()
	}
	sctx, stop := context.WithCancel(ctx)
	s := &server{stop: stop, done: make(chan error, 1)}
	addr := make(chan string, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { s.done <- serve(sctx, getenv(env), log, func(a string) { addr <- a }) }()
	select {
	case a := <-addr:
		s.base = "http://" + a
	case err := <-s.done:
		t.Fatalf("serve stopped: %v", err)
	}
	t.Cleanup(func() {
		stop()
		select {
		case <-s.done:
		case <-time.After(15 * time.Second):
			t.Error("serve did not stop")
		}
	})
	return s
}

// post sends a JSON body with an optional bearer credential and decodes a JSON answer into out.
func post(t *testing.T, url, bearer string, body, out any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", url, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

// TestServeAgents covers downloads and the shutdown of held polls (U6).
func TestServeAgents(t *testing.T) {
	dir := t.TempDir()
	binary := bytes.Repeat([]byte("minzocli"), 4<<20) // 32 MiB: more than the socket buffers hold
	if err := os.WriteFile(filepath.Join(dir, "minzo-client-linux-amd64"), binary, 0o644); err != nil {
		t.Fatal(err)
	}
	url := storetest.Database(t, false)
	s := startServe(t, map[string]string{"MZ_DATABASE_URL": url, "MZ_LISTEN": "127.0.0.1:0", "MZ_AGENT_DIR": dir,
		"MZ_PUBLIC_URL": publicURL, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts"})

	r, _ := http.NewRequest("GET", s.base+"/download/minzo-client-linux-amd64", nil)
	r.Header.Set("Range", "bytes=0-7")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(part) != "minzocli" {
		t.Fatalf("range: %d %q", resp.StatusCode, part)
	}
	for _, name := range []string{"minzo-client-windows-amd64.exe", "minzo-server", "..%2fetc%2fpasswd"} {
		resp, err := http.Get(s.base + "/download/" + name)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, resp.StatusCode)
		}
	}

	// An idle agent holds a poll.
	db := connect(t, url)
	if _, err := store.CreatePool(ctx, db, "linux", "", false); err != nil {
		t.Fatal(err)
	}
	token, hash := auth.NewRegToken()
	store.CreateRegToken(ctx, db, store.RegToken{Name: "t", AllowedPools: []string{"linux"}, AllowedEnvironments: []string{},
		ExpiresAt: time.Now().Add(time.Hour)}, hash)
	var reg protocol.RegisterResponse
	if code := post(t, s.base+protocol.BasePath+"/register", "", protocol.RegisterRequest{Token: token, Name: "a", Pool: "linux"}, &reg); code != http.StatusOK {
		t.Fatalf("register: %d", code)
	}
	if code := post(t, s.base+protocol.BasePath+"/heartbeat", reg.Secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}, nil); code != http.StatusOK {
		t.Fatalf("heartbeat: %d", code)
	}
	polled := make(chan int, 1)
	go func() {
		r, _ := http.NewRequest("GET", s.base+protocol.BasePath+"/jobs/next?wait=30", nil)
		r.Header.Set("Authorization", "Bearer "+reg.Secret)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			polled <- 0
			return
		}
		resp.Body.Close()
		polled <- resp.StatusCode
	}()

	// A download is in flight when shutdown starts.
	resp, err = http.Get(s.base + "/download/minzo-client-linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	head := make([]byte, 8)
	io.ReadFull(resp.Body, head)
	time.Sleep(300 * time.Millisecond) // the poll is held by now

	began := time.Now()
	s.stop()
	if code := <-polled; code != http.StatusNoContent || time.Since(began) > 2*time.Second {
		t.Fatalf("held poll at shutdown: %d after %v", code, time.Since(began))
	}
	rest, err := io.ReadAll(resp.Body)
	if err != nil || len(head)+len(rest) != len(binary) {
		t.Fatalf("download during shutdown: %d of %d bytes, %v", len(head)+len(rest), len(binary), err)
	}
	if err := <-s.done; err != nil || time.Since(began) > 5*time.Second {
		t.Fatalf("serve returned %v after %v", err, time.Since(began))
	}
	s.done <- nil // for the cleanup
}

// TestServeGit covers the M6 and M7 wiring (U12): a webhook delivery reaches the API without the
// X-Requested-With header, the git proxy is mounted outside the API's gates, the leader runs the
// scheduler, and shutdown ends a poll and a queue worker that wait on a silent host, the cron
// loop, the scheduler and the status workers within the 10 s shutdown timeout.
func TestServeGit(t *testing.T) {
	url := storetest.Database(t, true)
	// The silent host accepts connections and never answers, so git waits until it is killed.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conns := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		for len(conns) > 0 {
			(<-conns).Close()
		}
	})
	db := connect(t, url)
	key, _ := base64.StdEncoding.DecodeString(masterKey)
	sealer, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	store.CreateProject(ctx, db, "shop")
	c, err := store.CreateConnection(ctx, db, store.Connection{Project: "shop", Name: "silent", Kind: gitprovider.GenericGit,
		URL: "https://" + ln.Addr().String(), Auth: gitprovider.SealAuth(sealer, gitprovider.Auth{}), TriggerMode: "poll",
		PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := store.UpsertRepository(ctx, db, c.ID, "team/app")
	p, err := store.CreatePipeline(ctx, db, store.NewPipeline{Project: "shop", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	store.QueueEvent(ctx, db, store.NewEvent{Kind: "refresh", RepositoryID: repo.ID, PipelineID: p.ID})
	store.SyncPollSet(ctx, db)
	// A run with no Plan, which only the scheduler on the leader completes.
	var run store.Run
	if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
		run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, BuildNumber: "1", Name: "1", Reason: "Manual",
			SourceBranch: "refs/heads/main"})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	s := startServe(t, map[string]string{"MZ_DATABASE_URL": url, "MZ_LISTEN": "127.0.0.1:0", "MZ_GIT_CACHE_DIR": t.TempDir(),
		"MZ_PUBLIC_URL": publicURL, "MZ_MASTER_KEY": masterKey, "MZ_S3_BUCKET": "minzo-artifacts"})
	if code := post(t, s.base+"/api/hooks/999", "", map[string]string{}, nil); code != http.StatusUnauthorized {
		t.Fatalf("POST /api/hooks/999: %d, want 401", code)
	}
	resp, err := http.Get(s.base + protocol.BasePath + "/git/1/self.git/info/refs?service=git-upload-pack")
	if err != nil {
		t.Fatal(err)
	}
	var refused protocol.ErrorBody
	json.NewDecoder(resp.Body).Decode(&refused)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || refused.Error.Code != protocol.CodeJobTokenInvalid {
		t.Fatalf("git proxy without a job token: %d %+v", resp.StatusCode, refused)
	}
	// The poll's ls-remote and the refresh's fetch both wait on the host.
	waitFor(t, 15*time.Second, "the poll and the refresh to reach the host", func() bool { return len(conns) >= 2 })
	waitFor(t, 15*time.Second, "the scheduler to complete the run", func() bool {
		r, _ := store.RunByID(ctx, db, run.ID)
		return r.Status == "completed"
	})

	began := time.Now()
	s.stop()
	select {
	case err := <-s.done:
		if err != nil || time.Since(began) > 10*time.Second {
			t.Fatalf("serve returned %v after %v", err, time.Since(began))
		}
		s.done <- nil // for the cleanup
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop within 15 s")
	}
}
