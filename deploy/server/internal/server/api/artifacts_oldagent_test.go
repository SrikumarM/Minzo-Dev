// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// An agent that does not report singleFileArtifacts packs everything into a tar.gz, so the run
// lists its tar.gz artifacts with a warning; once the agent reports it, or the artifact is a
// stored file, there is none.
func TestArtifactWarnsOfAnAgentOlderThanSingleFiles(t *testing.T) {
	f := newArtFixture(t)
	run := f.run(f.pipeline("alpha", "app"), "", store.NewRun{})
	old := f.job(run)
	old.upload("packed", []byte("archive")).want(http.StatusCreated)
	cur := f.job(run)
	if _, err := f.pool.Exec(ctx, `UPDATE agents SET system_capabilities = jsonb_build_object($2::text, 'true')
		WHERE id = (SELECT agent_id FROM dispatches WHERE id = $1)`, cur.id, protocol.CapabilityFileArtifacts); err != nil {
		t.Fatal(err)
	}
	cur.upload("folder", []byte("archive")).want(http.StatusCreated)
	cur.uploadFile("build", "dev-build.zip", []byte("PK")).want(http.StatusCreated)

	tok := f.token(f.user("admin", global("admin")))
	detail := f.do(req{method: "GET", path: "/api/runs/" + itoa(run.ID), bearer: tok}).want(http.StatusOK).json()
	warn := map[string]string{}
	for _, a := range detail["artifacts"].([]any) {
		m := a.(map[string]any)
		w, _ := m["warning"].(string)
		warn[m["name"].(string)] = w
	}
	if !strings.Contains(warn["packed"], "older than single-file artifacts") || !strings.Contains(warn["packed"], "build-1") {
		t.Errorf("warning of the old agent's artifact %q", warn["packed"])
	}
	if warn["folder"] != "" || warn["build"] != "" {
		t.Errorf("warnings of the current agent's artifacts %q", warn)
	}
}
