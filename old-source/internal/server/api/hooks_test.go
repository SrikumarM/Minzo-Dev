// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

type hookEnv struct {
	*env
	sealer *secrets.Sealer
	woken  *atomic.Int32
}

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	s, err := secrets.New(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	woken := new(atomic.Int32)
	return &hookEnv{env: newEnvWith(t, Options{Sealer: s, Wake: func() { woken.Add(1) }}), sealer: s, woken: woken}
}

// connection creates a connection of kind in project; secret "" means none.
func (e *hookEnv) connection(project, kind, mode, secret string) store.Connection {
	e.t.Helper()
	store.CreateProject(ctx, e.pool, project) // may exist already
	c := store.Connection{Project: project, Name: kind + "-" + mode, Kind: kind, URL: "https://git.example",
		Auth: gitprovider.SealAuth(e.sealer, gitprovider.Auth{Token: "t"}), TriggerMode: mode, PollIntervalSeconds: 60}
	if secret != "" {
		c.WebhookSecret = e.sealer.Seal(gitprovider.WebhookSecretPurpose, []byte(secret))
	}
	c, err := store.CreateConnection(ctx, e.pool, c)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *hookEnv) repository(c store.Connection, path string) store.Repository {
	e.t.Helper()
	r, err := store.UpsertRepository(ctx, e.pool, c.ID, path)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *hookEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

var (
	hookA = strings.Repeat("a", 40)
	hookB = strings.Repeat("b", 40)
	hookC = strings.Repeat("c", 40)
)

func genericPush(before, after string) string {
	return fmt.Sprintf(`{"repository": "team/app", "ref": "refs/heads/main", "before": %q, "after": %q}`, before, after)
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// deliver posts a generic-git delivery signed with secret, and delivery id when not "".
func (e *hookEnv) deliver(c store.Connection, secret, body, id string) resp {
	e.t.Helper()
	h := map[string]string{"X-Signature-256": sign(secret, body)}
	if id != "" {
		h["X-Delivery-Id"] = id
	}
	return e.do(req{method: "POST", path: fmt.Sprintf("/api/hooks/%d", c.ID), body: body, headers: h})
}

func TestHookRecordsPush(t *testing.T) {
	e := newHookEnv(t)
	c := e.connection("a", gitprovider.GenericGit, "both", "s3cret")
	repo := e.repository(c, "team/app")
	if r := e.deliver(c, "s3cret", genericPush(hookA, hookB), ""); r.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", r.Code, r.Body)
	}
	ref, err := store.RefByName(ctx, e.pool, repo.ID, "branch", "refs/heads/main")
	if err != nil || ref.SHA != hookB {
		t.Fatalf("main %+v, %v; want B", ref, err)
	}
	if n := e.count("SELECT count(*) FROM trigger_events WHERE kind = 'ref' AND repository_id = $1", repo.ID); n != 1 {
		t.Errorf("%d ref events, want 1", n)
	}
	if n := e.woken.Load(); n != 1 {
		t.Errorf("woken %d times, want once", n)
	}
}

func TestHookRepeatedDeliveryID(t *testing.T) {
	e := newHookEnv(t)
	c := e.connection("a", gitprovider.GenericGit, "webhook", "s3cret")
	repo := e.repository(c, "team/app")
	for _, body := range []string{genericPush(hookA, hookB), genericPush(hookB, hookC)} {
		if r := e.deliver(c, "s3cret", body, "delivery-1"); r.Code != http.StatusAccepted {
			t.Fatalf("status %d: %s", r.Code, r.Body)
		}
	}
	if ref, err := store.RefByName(ctx, e.pool, repo.ID, "branch", "refs/heads/main"); err != nil || ref.SHA != hookB {
		t.Errorf("main %+v, %v; want B: the repeated id must record nothing", ref, err)
	}
	if n := e.count("SELECT count(*) FROM trigger_events"); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	if n := e.woken.Load(); n != 1 {
		t.Errorf("woken %d times, want once", n)
	}
}

func TestHookOtherConnectionsRepository(t *testing.T) {
	e := newHookEnv(t)
	mine := e.connection("a", gitprovider.GenericGit, "both", "secret-a")
	e.repository(e.connection("b", gitprovider.GenericGit, "both", "secret-b"), "team/app")
	if r := e.deliver(mine, "secret-a", genericPush(hookA, hookB), ""); r.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", r.Code, r.Body)
	}
	if n := e.count("SELECT (SELECT count(*) FROM repo_refs) + (SELECT count(*) FROM trigger_events)"); n != 0 {
		t.Errorf("a delivery naming another connection's repository wrote %d rows", n)
	}
}

func TestHookRefused(t *testing.T) {
	e := newHookEnv(t)
	good := e.connection("a", gitprovider.GenericGit, "webhook", "s3cret")
	e.repository(good, "team/app")
	poll := e.connection("a", gitprovider.GenericGit, "poll", "s3cret")
	noSecret := e.connection("a", gitprovider.GenericGit, "both", "")
	registry := e.connection("a", "registry", "webhook", "s3cret")
	body := genericPush(hookA, hookB)
	signed := map[string]string{"X-Signature-256": sign("s3cret", body)}
	for _, tt := range []struct {
		name, path string
		headers    map[string]string
	}{
		{"wrong signature", fmt.Sprintf("/api/hooks/%d", good.ID), map[string]string{"X-Signature-256": sign("other", body)}},
		{"poll mode", fmt.Sprintf("/api/hooks/%d", poll.ID), signed},
		{"no secret", fmt.Sprintf("/api/hooks/%d", noSecret.ID), signed},
		{"not a git kind", fmt.Sprintf("/api/hooks/%d", registry.ID), signed},
		{"unknown connection", "/api/hooks/999999", signed},
		{"not an id", "/api/hooks/x", signed},
	} {
		r := e.do(req{method: "POST", path: tt.path, body: body, headers: tt.headers})
		if r.Code != http.StatusUnauthorized || r.json()["error"].(map[string]any)["code"] != "unauthorized" {
			t.Errorf("%s: status %d: %s", tt.name, r.Code, r.Body)
		}
	}
	if n := e.count("SELECT count(*) FROM trigger_events"); n != 0 {
		t.Errorf("refused deliveries queued %d events", n)
	}
}

func TestHookBodyOverLimit(t *testing.T) {
	e := newHookEnv(t)
	c := e.connection("a", gitprovider.GenericGit, "webhook", "s3cret")
	body := strings.Repeat("x", 25<<20+1)
	r := e.do(req{method: "POST", path: fmt.Sprintf("/api/hooks/%d", c.ID), body: body,
		headers: map[string]string{"X-Signature-256": sign("s3cret", body)}})
	if r.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", r.Code)
	}
}

// readSpy is a body that records whether anything read it.
type readSpy struct{ read bool }

func (s *readSpy) Read([]byte) (int, error) { s.read = true; return 0, io.EOF }

func TestHookHeaderCheckBeforeBody(t *testing.T) {
	e := newHookEnv(t)
	c := e.connection("a", gitprovider.GitLab, "webhook", "s3cret")
	spy := &readSpy{}
	hr := httptest.NewRequest("POST", fmt.Sprintf("/api/hooks/%d", c.ID), spy)
	hr.Header.Set("X-Gitlab-Token", "wrong")
	rec := httptest.NewRecorder()
	e.s.ServeHTTP(rec, hr)
	if rec.Code != http.StatusUnauthorized || spy.read {
		t.Errorf("status %d, body read %v; want 401 without reading", rec.Code, spy.read)
	}
}

func TestHookStoreErrorIs503(t *testing.T) {
	e := newHookEnv(t)
	c := e.connection("a", gitprovider.GenericGit, "webhook", "s3cret")
	e.repository(c, "team/app")
	if _, err := e.pool.Exec(ctx, "DROP TABLE webhook_deliveries"); err != nil {
		t.Fatal(err)
	}
	if r := e.deliver(c, "s3cret", genericPush(hookA, hookB), "delivery-1"); r.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d: %s; want 503", r.Code, r.Body)
	}
}
