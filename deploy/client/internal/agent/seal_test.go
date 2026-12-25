// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/protocol"
)

// TestSealKeyFile: seal.key is written private and read back; a broken one stops Load.
func TestSealKeyFile(t *testing.T) {
	dir := t.TempDir()
	key, err := NewSealKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSealKey(dir, key); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(dir, SealKeyFile)); st.Mode().Perm() != 0o600 {
			t.Fatalf("seal.key mode %v", st.Mode().Perm())
		}
	}
	if got, err := ReadSealKey(filepath.Join(dir, SealKeyFile)); err != nil || !got.Equal(key) {
		t.Fatalf("read back: %v", err)
	}
	os.WriteFile(filepath.Join(dir, ConfigFile), []byte(`{"url":"https://ci.example","agentId":5,"work":"/w"}`), 0o644)
	os.WriteFile(filepath.Join(dir, CredentialsFile), []byte(`{"secret":"mzs_x"}`), 0o600)
	if _, cr, err := Load(dir); err != nil || !cr.SealKey.Equal(key) {
		t.Fatalf("load: %v", err)
	}
	os.WriteFile(filepath.Join(dir, SealKeyFile), []byte("not a key"), 0o600)
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), SealKeyFile) {
		t.Fatalf("a broken seal.key loaded: %v", err)
	}
}

// sealedJob is the message a server sends for dispatch 7 of agent 5, sealed to pub.
func sealedJob(t *testing.T, pub []byte) map[string]any {
	t.Helper()
	blob, err := protocol.SealSecrets(pub, 7, 5, []byte(`{"secrets":{"S":"value-of-s"},"auth":{"api":{"token":"api-token"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"protocol": "v1", "dispatchId": 7, "jobToken": "mzj_x", "timeoutInMinutes": 60, "secrets": map[string]string{},
		"connections": map[string]any{"api": map[string]any{"kind": "generic", "url": "https://api.example", "auth": map[string]any{}}},
		"sealed":      blob}
}

// TestOpenSealed: the opened message is the one an unsealed claim carries; a blob for another
// agent, another key or changed on the way is refused.
func TestOpenSealed(t *testing.T) {
	key, _ := NewSealKey()
	raw, _ := json.Marshal(sealedJob(t, key.PublicKey().Bytes()))
	var job protocol.JobMessage
	json.Unmarshal(raw, &job)
	out, err := openSealed(raw, job, key, 5)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Secrets     map[string]string              `json:"secrets"`
		Connections map[string]protocol.Connection `json:"connections"`
		Sealed      *string                        `json:"sealed"`
	}
	if json.Unmarshal(out, &m) != nil || m.Secrets["S"] != "value-of-s" || m.Connections["api"].Auth.Token != "api-token" ||
		m.Connections["api"].Kind != "generic" || m.Sealed != nil {
		t.Fatalf("opened %s", out)
	}
	if same, err := openSealed([]byte(`{"dispatchId":7}`), protocol.JobMessage{DispatchID: 7}, nil, 5); err != nil || string(same) != `{"dispatchId":7}` {
		t.Fatalf("unsealed message: %s, %v", same, err)
	}
	other, _ := NewSealKey()
	ct, _ := base64.RawStdEncoding.DecodeString(job.Sealed)
	ct[40] ^= 1
	changed := job
	changed.Sealed = base64.RawStdEncoding.EncodeToString(ct)
	for name, c := range map[string]struct {
		job   protocol.JobMessage
		key   *ecdh.PrivateKey
		agent int64
	}{
		"other agent": {job, key, 6},
		"other key":   {job, other, 5},
		"no key":      {job, nil, 5},
		"changed":     {changed, key, 5},
	} {
		if out, err := openSealed(raw, c.job, c.key, c.agent); err == nil || strings.Contains(string(out), "value-of-s") {
			t.Errorf("%s: opened %s", name, out)
		}
	}
}

// TestSealedJob: the runner gets the opened message; a job whose blob does not open fails with an
// issue that says so, and no step runs.
func TestSealedJob(t *testing.T) {
	key, _ := NewSealKey()
	other, _ := NewSealKey()
	for _, c := range []struct {
		name   string
		sealTo *ecdh.PrivateKey
		ran    bool
	}{{"opens", key, true}, {"another key", other, false}} {
		var mu sync.Mutex
		var got []protocol.CompleteRequest
		var ran json.RawMessage
		f := &fakeServer{
			next: func(n int) (int, any) {
				if n == 1 {
					return http.StatusOK, sealedJob(t, c.sealTo.PublicKey().Bytes())
				}
				return idle(n)
			},
			complete: func(_ int, _ string, _ string, r protocol.CompleteRequest) (int, any) {
				mu.Lock()
				got = append(got, r)
				mu.Unlock()
				return http.StatusNoContent, nil
			},
		}
		l := newLoop(startFake(t, f), &warnings{})
		l.SealKey, l.AgentID = key, 5
		l.Runner = func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
			ran = raw
			return failJob(ctx, ctl, raw)
		}
		if err := run(t, l, func() bool { return f.count("complete") == 1 }); err != nil {
			t.Fatal(err)
		}
		if c.ran != (ran != nil) || c.ran && !strings.Contains(string(ran), `"S":"value-of-s"`) {
			t.Fatalf("%s: runner got %s", c.name, ran)
		}
		if !c.ran && (got[0].Result != protocol.Failed || !strings.Contains(got[0].Issues[0].Message, "could not be opened with this agent's seal key")) {
			t.Fatalf("%s: complete %+v", c.name, got)
		}
	}
}

// TestEnsureSealKey: an agent without seal.key makes one and sends it; a server that takes none
// leaves the key in use; a folder it cannot write leaves it without one, and nothing is sent.
func TestEnsureSealKey(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	status := http.StatusNoContent
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b protocol.SealKeyRequest
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		sent = append(sent, r.Method+" "+r.URL.Path+" "+b.SealKey)
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)
	c := NewClient(s.URL, "mzs_test")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	key := EnsureSealKey(context.Background(), dir, nil, c, log)
	saved, err := ReadSealKey(filepath.Join(dir, SealKeyFile))
	if key == nil || err != nil || !saved.Equal(key) {
		t.Fatalf("key %v, saved %v", key, err)
	}
	want := "POST /api/agent/v1/seal-key " + base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes())
	if len(sent) != 1 || sent[0] != want {
		t.Fatalf("sent %q", sent)
	}
	status = http.StatusNotFound // an older server
	if again := EnsureSealKey(context.Background(), dir, key, c, log); again != key || len(sent) != 2 || sent[1] != want {
		t.Fatalf("again %v, sent %q", again, sent)
	}
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	if k := EnsureSealKey(context.Background(), file, nil, c, log); k != nil || len(sent) != 2 {
		t.Fatalf("unwritable folder: key %v, sent %q", k, sent)
	}
}

// TestEnsureSealKeyRetries: a seal key the server could not take at start, such as while it is out
// of reach after a restart, is sent again until it is taken, and then no more.
func TestEnsureSealKeyRetries(t *testing.T) {
	old := sealRetry
	sealRetry = 10 * time.Millisecond
	t.Cleanup(func() { sealRetry = old })
	var mu sync.Mutex
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(s.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if EnsureSealKey(ctx, t.TempDir(), nil, NewClient(s.URL, "mzs_test"), log) == nil {
		t.Fatal("no key")
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return calls }
	for end := time.Now().Add(10 * time.Second); count() < 3 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // a taken key is not sent again
	if n := count(); n != 3 {
		t.Fatalf("sent %d times, want 3", n)
	}
}

// TestSecureFileSealed: a client with a seal key asks for the secure file sealed and opens it; one
// without asks for none.
func TestSecureFileSealed(t *testing.T) {
	key, _ := NewSealKey()
	var asked []bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b protocol.SecureFileRequest
		json.NewDecoder(r.Body).Decode(&b)
		asked = append(asked, b.Seal)
		out := protocol.SecureFileResponse{Name: b.SecureFile, Content: []byte("pfx bytes")}
		if b.Seal {
			out.Sealed, _ = protocol.SealSecrets(key.PublicKey().Bytes(), 7, 0, out.Content)
			out.Content = nil
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(s.Close)
	c := NewClient(s.URL, "mzs_test")
	for _, k := range []*ecdh.PrivateKey{nil, key} {
		c.UseSealKey(k)
		f, err := c.SecureFile(context.Background(), 7, "mzj_x", "a.pfx")
		if err != nil || string(f.Content) != "pfx bytes" || f.Sealed != "" {
			t.Fatalf("key %v: %+v %v", k != nil, f, err)
		}
	}
	if len(asked) != 2 || asked[0] || !asked[1] {
		t.Fatalf("asked %v", asked)
	}
}

// TestSecureFileOldServer: a server older than the seal field refuses it as unknown (400), so the
// client asks once more without it and gets the content.
func TestSecureFileOldServer(t *testing.T) {
	key, _ := NewSealKey()
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var b struct {
			SecureFile string `json:"secureFile"`
		}
		if err := d.Decode(&b); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"code": "bad_request", "message": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(protocol.SecureFileResponse{Name: b.SecureFile, Content: []byte("pfx bytes")})
	}))
	t.Cleanup(s.Close)
	c := NewClient(s.URL, "mzs_test")
	c.UseSealKey(key)
	f, err := c.SecureFile(context.Background(), 7, "mzj_x", "a.pfx")
	if err != nil || string(f.Content) != "pfx bytes" || calls != 2 {
		t.Fatalf("%+v %v, %d calls", f, err, calls)
	}
}
