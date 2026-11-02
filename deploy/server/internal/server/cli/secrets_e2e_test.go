// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// secretsPipeline uses a group secret plainly, in base64, through env and as a secret output that
// a later job maps and prints, and downloads a secure file.
const secretsPipeline = `variables:
  - group: docker-api-secrets
pool: linux-docker-builds
jobs:
  - job: A
    steps:
      - bash: |
          echo "plain $REGISTRY_TOKEN"
          echo "b64 $(printf '%s' "$REGISTRY_TOKEN" | base64)"
          echo "##ci[task.setvariable variable=tok;isOutput=true;isSecret=true]$REGISTRY_TOKEN"
        name: out
        env:
          REGISTRY_TOKEN: $(REGISTRY_TOKEN)
      - task: SecureFileDownload@1
        name: kf
        inputs:
          secureFile: release.keystore
      - bash: grep -q keystore-bytes '$(kf.secureFilePath)'
  - job: B
    dependsOn: A
    variables:
      TOK: $[ dependencies.A.outputs['out.tok'] ]
    steps:
      - bash: echo "output $(TOK)"
`

// asOldAgent moves a claimed message's secrets into its variables, so the executor treats them
// as plain values and masks none of them, as an agent older than M11 would (KTD11).
func asOldAgent(raw json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	vars, _ := m["variables"].(map[string]any)
	secrets, _ := m["secrets"].(map[string]any)
	for k, v := range secrets {
		vars[k] = v
	}
	m["secrets"] = map[string]any{}
	out, _ := json.Marshal(m)
	return out
}

// TestSecretsAcceptance is the M11 roadmap acceptance (R21, F1, F2): a pipeline uses a group
// secret plainly, in base64, through env and as a secret output a later job prints, and downloads
// a secure file. With the agent's own masking of it off, the value and its base64 form are in no
// stored row: log lines, the Plan, the job messages, the timeline, issues, outputs, artifacts or
// the audit log.
func TestSecretsAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real jobs")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	const token = "rt-7f3k9-registry-token"
	host := gittest.New(t, "")
	dbURL := storetest.Database(t, true)
	db := connect(t, dbURL)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	admin, _ := store.UserByName(ctx, db, "admin")
	apiToken, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Cleanup(func() { gitCA, hostClient = "", http.DefaultClient })
	gitCA, hostClient = host.CAFile, host.Client()
	s := startServe(t, map[string]string{"CI_DATABASE_URL": dbURL, "CI_LISTEN": addr, "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": "http://" + addr, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: apiToken}
	for path, body := range map[string]any{"/api/pools": map[string]string{"name": "linux-docker-builds"},
		"/api/projects": map[string]string{"name": "shop"}} {
		if code := e.call("POST", path, body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	if code := e.call("POST", "/api/variable-groups", map[string]any{"project": "shop", "name": "docker-api-secrets",
		"variables": map[string]any{"REGISTRY_TOKEN": map[string]any{"value": token, "isSecret": true},
			"REGISTRY_HOST": map[string]any{"value": "registry.internal"}}}, nil); code != http.StatusCreated {
		t.Fatalf("POST /api/variable-groups: %d", code)
	}
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	w.WriteField("project", "shop")
	w.WriteField("name", "release.keystore")
	fw, _ := w.CreateFormFile("file", "release.keystore")
	fw.Write([]byte("keystore-bytes"))
	w.Close()
	r, _ := http.NewRequest("POST", e.s.base+"/api/secure-files", &form)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+apiToken)
	if resp, err := http.DefaultClient.Do(r); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/secure-files: %v %v", resp, err)
	}
	host.Repo(t, "team/app").Commit("main", "init", map[string]string{"pipeline.yml": secretsPipeline})
	if code := e.call("POST", "/api/connections", map[string]any{"project": "shop", "name": "app", "kind": "generic-git",
		"url": host.URL}, nil); code != http.StatusCreated {
		t.Fatalf("POST /api/connections: %d", code)
	}
	var p, run struct{ ID int64 }
	if code := e.call("POST", "/api/projects/shop/pipelines", map[string]any{"name": "app", "connection": "app",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p); code != http.StatusCreated {
		t.Fatalf("POST /api/projects/shop/pipelines: %d", code)
	}
	startAgentWith(t, e, asOldAgent)
	if code := e.call("POST", fmt.Sprintf("/api/projects/shop/pipelines/%d/runs", p.ID), map[string]string{"branch": "main"}, &run); code != http.StatusCreated {
		t.Fatalf("queue: %d", code)
	}
	var got struct {
		Status string
		Result *string
	}
	waitFor(t, 2*time.Minute, fmt.Sprintf("run %d to complete", run.ID), func() bool {
		e.call("GET", fmt.Sprintf("/api/runs/%d", run.ID), nil, &got)
		return got.Status == "completed"
	})
	logs := e.runLogs(run.ID)
	if got.Result == nil || *got.Result != "Succeeded" {
		t.Fatalf("run result %v; timeline:\n%s\nlogs:\n%s", got.Result, e.timelineText(run.ID), logs)
	}
	for _, want := range []string{"plain ***", "b64 ***", "output ***"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the logs do not show %q:\n%s", want, logs)
		}
	}

	// PostgreSQL stores no NUL in text or jsonb, so no secret marker can be in a row either.
	var leaks int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM (
			SELECT text AS t FROM log_lines
			UNION ALL SELECT plan::text FROM runs
			UNION ALL SELECT message::text || issues::text || outputs::text || coalesce(secret_refs::text, '') FROM dispatches
			UNION ALL SELECT name || issues::text FROM timeline
			UNION ALL SELECT issues::text FROM run_jobs
			UNION ALL SELECT properties::text FROM artifacts
			UNION ALL SELECT data::text FROM audit_log
			UNION ALL SELECT variables::text FROM variable_groups) x
		WHERE strpos(t, $1) > 0 OR strpos(t, $2) > 0`, token, base64.StdEncoding.EncodeToString([]byte(token))).Scan(&leaks); err != nil {
		t.Fatal(err)
	}
	if leaks != 0 {
		t.Fatalf("%d stored rows hold the secret or its base64 form", leaks)
	}
	var groups struct{ Items []map[string]any }
	if e.call("GET", "/api/variable-groups", nil, &groups); len(groups.Items) != 1 ||
		fmt.Sprint(groups.Items[0]["variables"]) != "map[REGISTRY_HOST:map[isSecret:false value:registry.internal] REGISTRY_TOKEN:map[isSecret:true]]" {
		t.Fatalf("GET /api/variable-groups: %+v", groups)
	}
}
