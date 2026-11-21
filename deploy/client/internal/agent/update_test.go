// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

func sumHex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// exeState is the running test binary; StageUpdate works on it as it would on the agent.
func exeState(t *testing.T) (string, os.FileInfo) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	return exe, fi
}

func TestStageUpdateChecksumMismatchKeepsOldBinary(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte("not the release"))
	}))
	defer srv.Close()
	exe, before := exeState(t)
	err := StageUpdate(context.Background(), NewClient(srv.URL, ""), protocol.AgentUpdate{
		Version: "9.9.9", URL: "/download/minzo-client-linux-amd64", SHA256: sumHex([]byte("the release"))})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("StageUpdate = %v, want a checksum error", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
	after, statErr := os.Stat(exe)
	if statErr != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the running binary changed: %v %v", after, statErr)
	}
	for _, left := range []string{exe + ".new", exe + ".old"} {
		if _, err := os.Stat(left); !os.IsNotExist(err) {
			t.Errorf("%s was left behind (%v)", left, err)
		}
	}
}

// A download that passes the hash but is not a runnable agent of the announced version is also refused.
func TestStageUpdateRejectsBinaryThatDoesNotStart(t *testing.T) {
	body := []byte("#!/bin/sh\necho wrong\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	exe, before := exeState(t)
	err := StageUpdate(context.Background(), NewClient(srv.URL, ""), protocol.AgentUpdate{
		Version: "9.9.9", URL: "/download/minzo-client-linux-amd64", SHA256: sumHex(body)})
	if err == nil {
		t.Fatal("StageUpdate accepted a binary that is not an agent")
	}
	if after, _ := os.Stat(exe); after.Size() != before.Size() {
		t.Fatal("the running binary changed")
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatalf("%s.new was left behind", exe)
	}
}

func TestDownloadUpdateOnlyFromThisServersAgentFiles(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/download/minzo-client-moved" {
			http.Redirect(w, r, other.URL+"/download/minzo-client-x", http.StatusFound)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	for _, p := range []string{
		other.URL + "/download/minzo-client-linux-amd64", "//evil.example/download/minzo-client-x",
		"/download/ci-agent-linux-amd64", "/download/", "/other/minzo-client-x", "download/minzo-client-x",
		"/download/minzo-client-../../etc/passwd", "/download/minzo-client-a/b", "/download/minzo-client-a?x=1",
		"/download/minzo-client-a#f", "/download/minzo-client-%2e%2e", "/download/minzo-client-a\\b",
		"/download/minzo-client-a@evil.example", "",
	} {
		if err := c.DownloadUpdate(context.Background(), p, new(strings.Builder)); err == nil {
			t.Errorf("DownloadUpdate(%q) was allowed", p)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("refused paths still reached a server %d times", hits.Load())
	}
	var got strings.Builder
	if err := c.DownloadUpdate(context.Background(), "/download/minzo-client-linux-amd64", &got); err != nil || got.String() != "ok" {
		t.Fatalf("a valid path: %q, %v", got.String(), err)
	}
	// A redirect is an error and is not followed, even to a name that looks right.
	hits.Store(0)
	if err := c.DownloadUpdate(context.Background(), "/download/minzo-client-moved", new(strings.Builder)); err == nil {
		t.Fatal("a redirect was followed")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after a redirect = %d, want 1 (the redirect target must not be called)", hits.Load())
	}
}

// updateServer answers every heartbeat with update, and records the requests.
func updateServer(t *testing.T, update *protocol.AgentUpdate, seen *[]protocol.HeartbeatRequest) *Client {
	f := &fakeServer{heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
		*seen = append(*seen, r)
		return http.StatusOK, protocol.HeartbeatResponse{Cancel: []int64{}, Update: update}
	}}
	return startFake(t, f)
}

func TestHeartbeatUpdatesOnlyWhenIdle(t *testing.T) {
	var seen []protocol.HeartbeatRequest
	c := updateServer(t, &protocol.AgentUpdate{Version: "2.0.0", URL: "/download/minzo-client-linux-amd64", SHA256: "x"}, &seen)
	var calls atomic.Int32
	l := newLoop(c, &warnings{})
	l.Update = func(context.Context, protocol.AgentUpdate) error { calls.Add(1); return nil }

	l.current.Store(42) // a job is running
	if _, err := l.beat(context.Background()); err != nil || calls.Load() != 0 {
		t.Fatalf("busy beat: err %v, Update called %d times", err, calls.Load())
	}
	if seen[0].Status != protocol.StatusBusy {
		t.Fatalf("heartbeat status %q while a job runs", seen[0].Status)
	}

	l.current.Store(0)
	if _, err := l.beat(context.Background()); !errors.Is(err, ErrUpdateReady) || calls.Load() != 1 {
		t.Fatalf("idle beat: err %v, Update called %d times", err, calls.Load())
	}
}

func TestHeartbeatWithoutUpdaterIgnoresUpdate(t *testing.T) {
	var seen []protocol.HeartbeatRequest
	c := updateServer(t, &protocol.AgentUpdate{Version: "2.0.0"}, &seen)
	l := newLoop(c, &warnings{})
	if _, err := l.beat(context.Background()); err != nil {
		t.Fatalf("beat = %v", err)
	}
}

// A job that starts while the new binary downloads is not killed for the restart.
func TestUpdateDoesNotKillAJobThatStartedMeanwhile(t *testing.T) {
	var seen []protocol.HeartbeatRequest
	c := updateServer(t, &protocol.AgentUpdate{Version: "2.0.0"}, &seen)
	l := newLoop(c, &warnings{})
	l.Update = func(context.Context, protocol.AgentUpdate) error { l.current.Store(7); return nil }
	if _, err := l.beat(context.Background()); err != nil {
		t.Fatalf("beat = %v, want the update to wait for the job", err)
	}
}

func TestFailedUpdateIsReportedOnceAndAgentKeepsRunning(t *testing.T) {
	var seen []protocol.HeartbeatRequest
	var n atomic.Int32
	f := &fakeServer{heartbeat: func(i int, r protocol.HeartbeatRequest) (int, any) {
		seen = append(seen, r)
		resp := protocol.HeartbeatResponse{Cancel: []int64{}}
		if i == 1 {
			resp.Update = &protocol.AgentUpdate{Version: "2.0.0", URL: "/download/minzo-client-linux-amd64", SHA256: "x"}
		}
		return http.StatusOK, resp
	}}
	l := newLoop(startFake(t, f), &warnings{})
	l.Version = "1.0.0"
	l.Update = func(context.Context, protocol.AgentUpdate) error {
		n.Add(1)
		return errors.New("download checksum is a, want b")
	}
	ctx := context.Background()
	if _, err := l.beat(ctx); err == nil || errors.Is(err, ErrUpdateReady) {
		t.Fatalf("first beat = %v, want the update error", err)
	}
	if _, err := l.beat(ctx); err != nil {
		t.Fatalf("second beat = %v", err)
	}
	if _, err := l.beat(ctx); err != nil {
		t.Fatalf("third beat = %v", err)
	}
	r := seen[1]
	if r.UpdateVersion != "2.0.0" || r.UpdateStatus != "failed" || !strings.Contains(r.UpdateError, "checksum") || r.Version != "1.0.0" {
		t.Fatalf("failure report %+v", r)
	}
	if seen[2].UpdateStatus != "" || seen[2].UpdateError != "" {
		t.Fatalf("failure reported twice: %+v", seen[2])
	}
	if n.Load() != 1 {
		t.Fatalf("Update ran %d times", n.Load())
	}
}

// Run returns ErrUpdateReady, which the command turns into exit code 4.
func TestRunEndsWithErrUpdateReady(t *testing.T) {
	var seen []protocol.HeartbeatRequest
	c := updateServer(t, &protocol.AgentUpdate{Version: "2.0.0"}, &seen)
	l := newLoop(c, &warnings{})
	l.Update = func(context.Context, protocol.AgentUpdate) error { return nil }
	if err := l.Run(context.Background()); !errors.Is(err, ErrUpdateReady) {
		t.Fatalf("Run = %v, want ErrUpdateReady", err)
	}
}

// TestDownloadUpdateAcceptsVersionedNames covers the names the server offers once agent versions
// can be uploaded (ADR 0058). The grammar the server validates an upload against was chosen so
// that every name it can produce passes this agent's own guard, which is what stops a tampered
// update row from turning the agent into a general downloader.
//
// This says nothing about agents installed before the rename to Minzo Dev: those accept only
// /download/agenthall-client-* and refuse every minzo-client name, versioned or not, so the whole
// fleet has to be reinstalled once by hand. That is a consequence of the rename, not of versions.
func TestDownloadUpdateAcceptsVersionedNames(t *testing.T) {
	var served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		w.Write([]byte("body of " + r.URL.Path))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")

	// Every self-update target the server's five patterns can produce for a binary. The install
	// scripts and the .tar.gz are never self-update targets, so they are not here: the agent
	// downloads a bare binary and swaps it in.
	for _, name := range []string{
		"minzo-client-linux-amd64-1.4.0",
		"minzo-client-linux-amd64-2",
		"minzo-client-linux-amd64-1.2.3.4",
		"minzo-client-linux-amd64-1.4.0-rc1",
		"minzo-client-windows-amd64-1.4.0.exe",
		"minzo-client-linux-amd64", // the unversioned name still works
	} {
		var got strings.Builder
		if err := c.DownloadUpdate(context.Background(), "/download/"+name, &got); err != nil {
			t.Errorf("DownloadUpdate(/download/%s) = %v", name, err)
			continue
		}
		if got.String() != "body of /download/"+name {
			t.Errorf("DownloadUpdate(/download/%s) read %q", name, got.String())
		}
	}

	// The guard still refuses everything it refused before: another origin, another folder, a
	// name that is not an agent binary, and the escapes a crafted update row would reach for.
	before := served.Load()
	for _, path := range []string{
		"https://evil.example.com/download/minzo-client-linux-amd64-1.4.0",
		"/download/../minzo-client-linux-amd64-1.4.0",
		"/download/minzo-client-linux-amd64-1.4.0/../../etc/passwd",
		"/download/minzo-client-linux-amd64-1.4.0%2f..",
		"/download/minzo-client-linux-amd64-1.4.0?x=1",
		"/download/minzo-client-linux-amd64-1.4.0#f",
		"/etc/passwd",
		"/download/install-agent-1.4.0.sh",
		"/download/minzo-server",
	} {
		var got strings.Builder
		if err := c.DownloadUpdate(context.Background(), path, &got); err == nil {
			t.Errorf("DownloadUpdate(%q) was accepted and read %q", path, got.String())
		}
	}
	if n := served.Load(); n != before {
		t.Errorf("%d refused paths still reached the server", n-before)
	}
}
