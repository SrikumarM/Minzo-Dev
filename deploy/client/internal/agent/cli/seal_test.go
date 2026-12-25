// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/protocol"
)

// TestConfigureSealKey: configure sends the public half of a new seal key and keeps the private
// half in seal.key, private; a server older than seal keys refuses the field, and configure then
// registers without it, keeping no seal.key.
func TestConfigureSealKey(t *testing.T) {
	url, calls, got := fakeRegister(t)
	env, args := dirs(t)
	if code, _, errs := run(env, append([]string{"configure", "--url", url, "--name", "a"}, args...)...); code != 0 || calls.Load() != 1 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	_, cr, err := agent.Load(env["MZ_AGENT_CONFIG_DIR"])
	if err != nil || cr.SealKey == nil || got.SealKey != base64.RawStdEncoding.EncodeToString(cr.SealKey.PublicKey().Bytes()) {
		t.Fatalf("sent %q, saved %v, %v", got.SealKey, cr.SealKey, err)
	}
	if _, err := protocol.ParseSealKey(got.SealKey); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(env["MZ_AGENT_CONFIG_DIR"], agent.SealKeyFile)); st.Mode().Perm() != 0o600 {
			t.Fatalf("seal.key mode %v", st.Mode().Perm())
		}
	}

	var bodies []protocol.RegisterRequest
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		raw, _ := json.Marshal(b)
		var req protocol.RegisterRequest
		json.Unmarshal(raw, &req)
		bodies = append(bodies, req)
		if _, ok := b["sealKey"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "bad_request",
				"message": `invalid JSON body: json: unknown field "sealKey"`}})
			return
		}
		json.NewEncoder(w).Encode(protocol.RegisterResponse{AgentID: 58, HeartbeatSeconds: 10, PollWaitSeconds: 30})
	}))
	t.Cleanup(old.Close)
	// The same folder: the seal.key of the earlier registration goes.
	if code, _, errs := run(env, append([]string{"configure", "--url", old.URL, "--name", "a"}, args...)...); code != 0 ||
		len(bodies) != 2 || bodies[0].SealKey == "" || bodies[1].SealKey != "" {
		t.Fatalf("code %d, requests %+v, stderr %q", code, bodies, errs)
	}
	if _, err := os.Stat(filepath.Join(env["MZ_AGENT_CONFIG_DIR"], agent.SealKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("seal.key kept for a server that has no seal key: %v", err)
	}
}
