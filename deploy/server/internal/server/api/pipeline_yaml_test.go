// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"os/exec"
	"strings"
	"testing"
)

// allowPush lets the test host take pushes to the bare repository at path.
func allowPush(t testing.TB, path string) {
	t.Helper()
	if out, err := exec.Command("git", "--git-dir", path, "config", "http.receivepack", "true").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func hostGit(t testing.TB, path string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"--git-dir", path}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The editor reads the pipeline file at a branch head and commits a change on top of it as the
// caller; a branch that moved since, an unchanged file and a host that refuses the push are errors
// that change nothing.
func TestPipelineYAMLEdit(t *testing.T) {
	e := newGitEnv(t, "")
	repo := e.host.Repo(t, "team/app")
	head := repo.Commit("main", "init", map[string]string{"ci/build.yaml": minimalPipeline})
	e.connection("repos", "generic-git", nil)
	got := e.call("POST", "/api/projects/platform/pipelines", map[string]any{"name": "app", "connection": "repos", "repo": "team/app",
		"defaultBranch": "main", "yamlPath": "ci/build.yaml"}).want(http.StatusCreated).json()
	base := "/api/projects/platform/pipelines/" + itoa(int64(got["id"].(float64))) + "/yaml"

	file := e.call("GET", base, nil).want(http.StatusOK).json()
	if file["branch"] != "main" || file["commit"] != head || file["exists"] != true || file["yaml"] != minimalPipeline || file["path"] != "ci/build.yaml" {
		t.Fatalf("read %v", file)
	}
	e.call("GET", base+"?branch=nope", nil).want(http.StatusNotFound)
	edited := "# edited\n" + minimalPipeline
	body := map[string]any{"commit": head, "yaml": edited, "message": "Tune the build"}

	// git http-backend refuses an anonymous push until the repository allows it.
	if r := e.call("PUT", base, body).want(http.StatusBadGateway); !strings.Contains(r.Body.String(), "did not take the commit") {
		t.Errorf("refused push: %s", r.Body)
	}
	allowPush(t, repo.Path)
	sha := e.call("PUT", base, body).want(http.StatusOK).json()["commit"].(string)
	if hostGit(t, repo.Path, "rev-parse", "main") != sha || hostGit(t, repo.Path, "show", "main:ci/build.yaml")+"\n" != edited {
		t.Fatal("the host does not hold the edit")
	}
	if got := hostGit(t, repo.Path, "log", "-1", "--format=%an <%ae>%n%P%n%s", "main"); got != "admin <admin@ci.invalid>\n"+head+"\nTune the build" {
		t.Errorf("commit %q", got)
	}
	e.call("PUT", base, body).want(http.StatusConflict) // main moved past head
	body["commit"] = sha
	e.call("PUT", base, body).want(http.StatusBadRequest) // unchanged
	for _, bad := range []map[string]any{{"commit": "abc", "yaml": "x"}, {"commit": sha, "yaml": "x", "branch": "a..b"}} {
		e.call("PUT", base, bad).want(http.StatusBadRequest)
	}
	if n := e.count("SELECT count(*) FROM audit_log WHERE action = 'pipeline.yaml.commit'"); n != 1 {
		t.Errorf("%d pipeline.yaml.commit audit rows, want 1", n)
	}
	if file := e.call("GET", base, nil).want(http.StatusOK).json(); file["commit"] != sha || file["yaml"] != edited {
		t.Errorf("read after the commit %v", file)
	}
}
