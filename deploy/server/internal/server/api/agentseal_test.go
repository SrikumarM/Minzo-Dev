// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// TestClaimSealedSecrets: an agent without a seal key gets a claim's secrets and connection auth in
// plain, as before; an agent with one gets them only inside the sealed field, which opens with its
// key for that dispatch and agent, and no secret value is anywhere in the raw answer.
// MZ_REQUIRE_SEALED_SECRETS fails a job with secrets for an agent without a key, and POST /seal-key
// gives an older agent a key once.
func TestClaimSealedSecrets(t *testing.T) {
	e := newEnvWith(t, Options{PollStop: ctx})
	sealer := e.s.opts.Sealer
	store.CreatePool(ctx, e.pool, "linux", "", false)
	pool := e.poolID("linux")
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	oldID, oldSecret := e.agent(tok, "old", "linux")
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	sealKey := base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes())
	register := func(name, sealKey string) resp {
		return e.do(req{method: "POST", path: agentAPI + "/register", body: protocol.RegisterRequest{Token: tok, Name: name,
			Pool: "linux", OS: "Linux", Arch: "X64", Version: "dev", SealKey: sealKey}})
	}
	register("bad", base64.RawStdEncoding.EncodeToString(make([]byte, 32))).want(http.StatusBadRequest)
	var reg protocol.RegisterResponse
	json.Unmarshal(register("new", sealKey).want(http.StatusOK).Body.Bytes(), &reg)
	if rows := e.audits("agent.register"); len(rows) != 2 || rows[1].Data["sealKeyFingerprint"] != sealFingerprint(key.PublicKey().Bytes()) {
		t.Fatalf("register audit %+v", rows)
	}
	for _, s := range []string{oldSecret, reg.Secret} {
		e.heartbeat(s, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	}

	store.CreateProject(ctx, e.pool, "platform")
	conn := func(name, kind string, a gitprovider.Auth) store.Connection {
		t.Helper()
		c, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: gitprovider.SealAuth(sealer, a), TriggerMode: "webhook", PollIntervalSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	repos := conn("repos", "generic-git", gitprovider.Auth{Token: "git-token-value"})
	conn("api", "generic", gitprovider.Auth{Token: "api-token-value"})
	repo, _ := store.UpsertRepository(ctx, e.pool, repos.ID, "platform/app")
	pl, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	var run int64
	if err := store.InTx(ctx, e.pool, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, pl.ID); err != nil {
			return err
		}
		r, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
		run = r.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateVariableGroup(ctx, e.pool, store.VariableGroup{Project: "platform", Name: "g",
		Variables: map[string]store.GroupVariable{"S": {IsSecret: true}},
		Secrets:   sealer.Seal(secrets.VariableGroupPurpose, []byte(`{"S": "value-of-s"}`))}); err != nil {
		t.Fatal(err)
	}

	// claim queues a dispatch pinned to agent, with a secret and a connection unless plain, polls
	// for it and returns the dispatch id and the answer; the dispatch is finished afterwards.
	claim := func(agent int64, secret string, plain bool) (int64, resp) {
		t.Helper()
		nd := store.NewDispatch{PoolID: pool, RunID: &run, PinnedAgentID: &agent,
			Message: map[string]any{"secrets": map[string]string{}, "connections": map[string]any{}}}
		if !plain {
			nd.SecretRefs = map[string]store.SecretRef{"S": {Group: "g", Name: "S"}}
			nd.ConnectionRefs = map[string]string{"api": "generic"}
		}
		id, err := store.CreateDispatch(ctx, e.pool, nd)
		if err != nil {
			t.Fatal(err)
		}
		r := e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=1", bearer: secret})
		e.pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', finished_at = now() WHERE id = $1 AND status <> 'finished'", id)
		return id, r
	}
	values := []string{"value-of-s", "api-token-value", "git-token-value"}
	// opened checks a sealed answer for dispatch id and agent and returns its plaintext.
	opened := func(id, agent int64, r resp) protocol.Sealed {
		t.Helper()
		body := r.want(http.StatusOK).Body.String()
		for _, v := range values {
			if strings.Contains(body, v) {
				t.Fatalf("the sealed answer holds %q: %s", v, body)
			}
		}
		var job protocol.JobMessage
		var m struct {
			Secrets     map[string]string                     `json:"secrets"`
			Connections map[string]map[string]json.RawMessage `json:"connections"`
		}
		json.Unmarshal([]byte(body), &job)
		json.Unmarshal([]byte(body), &m)
		if job.Sealed == "" || len(m.Secrets) != 0 || string(m.Connections["api"]["auth"]) != "{}" || string(m.Connections["api"]["kind"]) != `"generic"` {
			t.Fatalf("sealed answer %s", body)
		}
		if _, err := protocol.OpenSecrets(key, id+1, agent, job.Sealed); err == nil {
			t.Fatal("the blob opened for another dispatch")
		}
		plain, err := protocol.OpenSecrets(key, id, agent, job.Sealed)
		if err != nil {
			t.Fatal(err)
		}
		var p protocol.Sealed
		var s map[string]string
		var a protocol.ConnectionAuth
		if json.Unmarshal(plain, &p) != nil || json.Unmarshal(p.Secrets, &s) != nil || json.Unmarshal(p.Auth["api"], &a) != nil ||
			s["S"] != "value-of-s" || a.Token != "api-token-value" {
			t.Fatalf("sealed plaintext %s", plain)
		}
		return p
	}

	// An older agent gets plain values; a new one sealed ones.
	_, r := claim(oldID, oldSecret, false)
	if body := r.want(http.StatusOK).Body.String(); !strings.Contains(body, "value-of-s") || !strings.Contains(body, "api-token-value") ||
		strings.Contains(body, `"sealed"`) {
		t.Fatalf("plain answer %s", body)
	}
	id, r := claim(reg.AgentID, reg.Secret, false)
	opened(id, reg.AgentID, r)
	// A job without secrets carries no sealed field.
	if _, r := claim(reg.AgentID, reg.Secret, true); strings.Contains(r.want(http.StatusOK).Body.String(), `"sealed"`) {
		t.Fatalf("plain job got a sealed field: %s", r.Body.String())
	}

	// MZ_REQUIRE_SEALED_SECRETS: no secret goes to the older agent; its job fails, naming why. A job
	// without secrets still goes to it, and the new agent still gets sealed values.
	e.s.opts.RequireSealedSecrets = true
	id, r = claim(oldID, oldSecret, false)
	r.want(http.StatusNoContent)
	if d, _ := store.DispatchByID(ctx, e.pool, id); d.Result == nil || *d.Result != protocol.Failed || len(d.Issues) != 1 ||
		!strings.Contains(d.Issues[0].Message, "MZ_REQUIRE_SEALED_SECRETS") {
		t.Fatalf("required seal: dispatch %+v", d)
	}
	if _, r := claim(oldID, oldSecret, true); r.Code != http.StatusOK {
		t.Fatalf("plain job under the setting: %d %s", r.Code, r.Body.String())
	}
	id, r = claim(reg.AgentID, reg.Secret, false)
	opened(id, reg.AgentID, r)

	// POST /seal-key gives the older agent a key once: the same key again changes nothing, another
	// is refused, and its claims are sealed from then on.
	setKey := func(secret, k string) resp {
		return e.do(req{method: "POST", path: agentAPI + "/seal-key", bearer: secret, body: protocol.SealKeyRequest{SealKey: k}})
	}
	setKey(oldSecret, "AAAA").want(http.StatusBadRequest)
	setKey(oldSecret, sealKey).want(http.StatusNoContent)
	setKey(oldSecret, sealKey).want(http.StatusNoContent)
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	setKey(oldSecret, base64.RawStdEncoding.EncodeToString(other.PublicKey().Bytes())).want(http.StatusConflict)
	setKey("mzs_nope", sealKey).want(http.StatusUnauthorized)
	if rows := e.audits("agent.sealkey.set"); len(rows) != 1 || rows[0].TargetID != itoa(oldID) ||
		rows[0].Data["sealKeyFingerprint"] != sealFingerprint(key.PublicKey().Bytes()) {
		t.Fatalf("seal key audit %+v", rows)
	}
	id, r = claim(oldID, oldSecret, false)
	opened(id, oldID, r)
}
