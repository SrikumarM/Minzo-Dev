// SPDX-License-Identifier: Apache-2.0

//go:build realtools && !windows

package executor

// A real container job on the host's Docker daemon (ADR 0030). It needs the docker CLI, the
// daemon's socket and:
//   CI_CONTAINER_WORK  a folder at the same path here and on the Docker host, for the work folder
//   CI_CONTAINER_JOB   the job image, with bash, tail and node (default node:24.21.0-trixie-slim)
//   CI_CONTAINER_WEB   the service image, an HTTP server on port 80 (default httpd:2)
// Pass images by digest when they are present, so the job's pulls download nothing.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestRealContainerJob(t *testing.T) {
	base := os.Getenv("CI_CONTAINER_WORK")
	if base == "" {
		t.Skip("CI_CONTAINER_WORK is not set")
	}
	img := func(name, def string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return def
	}
	newFakeTask(t)
	work, err := os.MkdirTemp(base, "work-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	msg := fakeMessage(initStep(),
		map[string]any{"kind": "task", "task": map[string]string{"name": "BashScript", "version": "1.0.0", "handler": "native"},
			"inputs": map[string]string{"targetType": "inline", "script": `id -u > from-container.txt
echo "workspace $PIPELINE_WORKSPACE token $TOKEN"
node -e "fetch('http://web/').then(r => r.text()).then(t => console.log('web says ' + t.replace(/<[^>]+>/g, '').trim()))"
cat /etc/os-release | head -1
echo hi > "$HOME/probe" && echo "home ok $HOME"
echo "probe $DOCKER_PROBE"`},
			"env": map[string]string{"TOKEN": "$(Secret)", "DOCKER_PROBE": "via-env-file"}, "condition": "succeeded()", "displayName": "bash in the job container"},
		fakeStep(map[string]string{"sh": "cat from-container.txt; id -u > from-host.txt"}, "target", "host"),
	)
	msg["secrets"] = map[string]string{"Secret": "real-s3cret"}
	msg["container"] = map[string]any{"alias": "node", "image": img("CI_CONTAINER_JOB", "node:24.21.0-trixie-slim"),
		"mountReadOnly": map[string]bool{"tools": true, "tasks": true}}
	msg["services"] = map[string]any{"web": map[string]any{"alias": "web", "image": img("CI_CONTAINER_WEB", "httpd:2"),
		"options": "--health-cmd true --health-interval 1s"}}
	f := &fakeReports{}
	req := runContainerJob(t, f, work, msg)
	for i := 1; i <= 3; i++ {
		t.Logf("step %d %s %v\n  %s", i, f.record(i).Result, f.record(i).Issues, strings.Join(f.stepLines(t, i), "\n  "))
	}
	if req.Result != protocol.Succeeded {
		t.Fatalf("result %s %v", req.Result, req.Issues)
	}
	sources := filepath.Join(work, "12", "s")
	if !hasLine(t, f, 2, "workspace "+filepath.Join(work, "12")+" token ***") || !hasLine(t, f, 2, "web says It works!") ||
		!hasLine(t, f, 2, "Debian") || !hasLine(t, f, 2, "home ok "+filepath.Join(work, "_temp", "home")) ||
		!hasLine(t, f, 2, "probe via-env-file") {
		t.Fatalf("container step output %q", f.stepOutput(t, 2))
	}
	// The container wrote into the same-path work folder as the agent's user.
	fi, err := os.Stat(filepath.Join(sources, "from-container.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if uid := fi.Sys().(*syscall.Stat_t).Uid; int(uid) != os.Getuid() {
		t.Fatalf("from-container.txt is owned by %d, not the agent's %d", uid, os.Getuid())
	}
	if b, _ := os.ReadFile(filepath.Join(sources, "from-container.txt")); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getuid()) {
		t.Fatalf("the container step ran as %q", b)
	}
	if !hasLine(t, f, 3, strconv.Itoa(os.Getuid())) {
		t.Fatalf("host step output %q", f.stepOutput(t, 3))
	}
	// Nothing is left: no container or network of the dispatch.
	jc := &jobContainers{docker: "docker", env: os.Environ()}
	if out, err := jc.output(t.Context(), "ps", "-aq", "--filter", "label=ci.agent="+testInstallID); err != nil || out != "" {
		t.Fatalf("containers left: %q %v", out, err)
	}
	if out, err := jc.output(t.Context(), "network", "ls", "-q", "--filter", "name=ci_01234567_7"); err != nil || out != "" {
		t.Fatalf("networks left: %q %v", out, err)
	}
}
