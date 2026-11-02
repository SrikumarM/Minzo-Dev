// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// fakeDockerCLI is a docker CLI that appends each call to $FAKE_DOCKER_LOG as "call: [arg] ...",
// followed by "env: NAME=value" for each -e NAME flag that is a name, read from its own environment as the
// real CLI does, "envfile: line" and "envfile mode: mode" for an --env-file, and "cli DOCKER_HOST=value" when its
// own environment has one. inspect answers a PATH, or $FAKE_HEALTH for a health check; exec runs its
// command on the host in --workdir, except a lookup (found only for bash and go, under /ctr/bin)
// and a /ctr/bin program, which it only echoes. run and create record the container name and network create the
// network: ps and network ls filtered by ci.dispatch print those, else $FAKE_STALE, and fail with
// $FAKE_DOCKER_DOWN set. pull of $FAKE_PULL_FAIL fails.
const fakeDockerCLI = `#!/bin/sh
log="$FAKE_DOCKER_LOG"
{ printf 'call:'; for a in "$@"; do printf ' [%s]' "$a"; done; printf '\n'; } >> "$log"
[ -n "${DOCKER_HOST:-}" ] && echo "cli DOCKER_HOST=$DOCKER_HOST" >> "$log"
prev=
for a in "$@"; do
	case "$prev $a" in
	"-e "*[!A-Za-z0-9_]*) ;;
	"-e "?*) eval "v=\${$a-}"; printf 'env: %s=%s\n' "$a" "$v" >> "$log" ;;
	"--env-file "?*) sed 's/^/envfile: /' "$a" >> "$log"; echo "envfile mode: $(stat -c %a "$a")" >> "$log" ;;
	esac
	prev=$a
done
last=
for a in "$@"; do last=$a; done
case "$1" in
inspect)
	case "$3" in *Health*) echo "${FAKE_HEALTH:-}" ;; *) printf 'HOME=/root\nPATH=/ctr/bin:/usr/bin:/bin\n' ;; esac
	exit 0 ;;
exec)
	shift
	dir=
	while :; do
		case "$1" in
		-i) shift ;;
		--workdir) dir=$2; shift 2 ;;
		--user|-e|--env-file) shift 2 ;;
		*) break ;;
		esac
	done
	shift
	if [ "$1" = sh ] && [ "$2" = -c ] && [ "$3" = 'command -v "$1"' ]; then
		case "$5" in bash|go) echo "/ctr/bin/$5"; exit 0 ;; *) exit 1 ;; esac
	fi
	[ -n "$dir" ] && cd "$dir"
	case "$1" in /ctr/bin/*) echo "in container: $*"; exit 0 ;; esac
	exec "$@" ;;
run|create)
	p=
	for a in "$@"; do [ "$p" = --name ] && echo "$a" >> "$log.ctrs"; p=$a; done
	exit 0 ;;
ps)
	[ -n "${FAKE_DOCKER_DOWN:-}" ] && { echo "Cannot connect to the Docker daemon" >&2; exit 1; }
	case "$*" in *ci.dispatch=*) cat "$log.ctrs" 2>/dev/null ;; *) echo "${FAKE_STALE:-}" ;; esac
	exit 0 ;;
network)
	case "$2" in
	create) echo "$last" >> "$log.nets" ;;
	ls)
		[ -n "${FAKE_DOCKER_DOWN:-}" ] && exit 1
		case "$*" in *ci.dispatch=*) cat "$log.nets" 2>/dev/null ;; *) echo "${FAKE_STALE:-}" ;; esac ;;
	esac
	exit 0 ;;
pull) [ "$2" = "${FAKE_PULL_FAIL:-}" ] && { echo "pull access denied" >&2; exit 1; } ;;
esac
exit 0
`

// testInstallID is the install id the container job tests run with; their names start with
// ci_01234567_7.
const testInstallID = "0123456789abcdef0123456789abcdef"

// fakeDocker puts the fake docker CLI first on PATH and returns its log file.
func fakeDockerLog(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(fakeDockerCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls.log")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DOCKER_LOG", log)
	t.Setenv("DOCKER_CONFIG", filepath.Join(dir, "host-docker")) // never written: the job has its own
	return log
}

func dockerLog(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// dcall is how the fake logs a docker call with args.
func dcall(args ...string) string { return "call: [" + strings.Join(args, "] [") + "]" }

// startContainerJob is startJob in work with the agent's install id, which a container job needs.
func startContainerJob(t *testing.T, f *fakeReports, ctl *Control, work string, msg map[string]any) *jobRun {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	r := &jobRun{work: work, done: make(chan struct{})}
	cfg := Config{Client: f, Work: work, Secret: "agent-secret", Agent: map[string]string{"Agent.Name": "a1"}, InstallID: testInstallID}
	go func() {
		defer close(r.done)
		r.req, r.ok = Run(context.Background(), cfg, ctl, raw)
	}()
	return r
}

func runContainerJob(t *testing.T, f *fakeReports, work string, msg map[string]any) protocol.CompleteRequest {
	t.Helper()
	return startContainerJob(t, f, NewControl(time.Hour, 5*time.Minute), work, msg).wait(t)
}

func initStep() map[string]any {
	return map[string]any{"kind": "task", "initContainers": true, "displayName": "Initialize containers", "condition": "succeeded()",
		"task": map[string]string{"name": "InitializeContainers", "version": "1.0.0", "handler": "native"}, "inputs": map[string]string{}, "env": map[string]string{}}
}

func containerMessage(steps ...map[string]any) map[string]any {
	msg := fakeMessage(append([]map[string]any{initStep()}, steps...)...)
	mounts := map[string]bool{"tools": true, "tasks": true}
	msg["secrets"] = map[string]string{"DbPassword": "s3cr3t-value"}
	msg["connections"] = map[string]any{"acr": map[string]any{"kind": "registry", "url": "https://acr.example:5000",
		"auth": map[string]string{"username": "ci", "password": "reg-pass"}}}
	msg["container"] = map[string]any{"alias": "sdk", "image": "acr.example:5000/sdk:8", "endpoint": "acr",
		"env": map[string]string{"DB_PASS": "$(DbPassword)", "MODE": "ci"}, "mountReadOnly": mounts}
	msg["services"] = map[string]any{"pg": map[string]any{"alias": "db", "image": "postgres:16", "env": map[string]string{"POSTGRES_PASSWORD": "$(DbPassword)"},
		"ports": []string{"5432:5432"}, "volumes": []string{"/srv/pg:/data"}, "options": `--health-cmd "pg_isready -q" --health-interval 1s`, "mountReadOnly": mounts}}
	msg["targets"] = map[string]any{"tools": map[string]any{"alias": "tools", "image": "alpine:3.20", "mapDockerSocket": true,
		"mountReadOnly": map[string]bool{"work": true}}}
	return msg
}

// TestContainerJob: the job's start sweeps what an earlier job of the install left; Initialize
// containers creates the network, logs in to the endpoint's registry in the job's docker config,
// pulls each image once, starts the service and waits for its health, creates and starts the job
// container and the target's with the same-path mounts, all named and labeled by the install id
// and the dispatch; steps run through docker exec with their environment passed by name, a DOCKER_
// one through an env file; tool lookups look in the container; host steps stay on the host; the
// end removes the dispatch's containers, then its network, found by their labels.
func TestContainerJob(t *testing.T) {
	newFakeTask(t)
	log := fakeDockerLog(t)
	t.Setenv("DOCKER_HOST", "unix:///agent.sock")
	work := t.TempDir()
	f := &fakeReports{}
	req := runContainerJob(t, f, work, containerMessage(
		fakeStep(map[string]string{"sh": "echo made > made.txt", "env": "PATH HOME TOKEN MODE"}, "env", map[string]string{"TOKEN": "$(DbPassword)"}),
		map[string]any{"kind": "task", "task": map[string]string{"name": "CommandLine", "version": "1.0.0", "handler": "native"},
			"inputs": map[string]string{"script": "echo hi"}, "env": map[string]string{}, "condition": "succeeded()", "displayName": "script"},
		map[string]any{"kind": "task", "task": map[string]string{"name": "GoCli", "version": "1.0.0", "handler": "native"},
			"inputs": map[string]string{"command": "build"}, "env": map[string]string{}, "condition": "succeeded()", "displayName": "go"},
		fakeStep(map[string]string{"sh": "echo host > host.txt", "env": "HOME"}, "target", "host"),
		fakeStep(map[string]string{"sh": "echo tools"}, "target", "tools"),
		fakeStep(map[string]string{"sh": "echo sdk"}, "target", "sdk"),
		fakeStep(map[string]string{"sh": "echo dind", "env": "DOCKER_HOST"}, "env", map[string]string{"DOCKER_HOST": "tcp://dind:2375"}),
		fakeStep(map[string]string{"sh": `ls "$AGENT_TEMPDIRECTORY"`}),
	))
	if req.Result != protocol.Succeeded {
		for i := 1; i <= 9; i++ {
			t.Logf("step %d %s %v %q", i, f.record(i).Result, f.record(i).Issues, f.stepOutput(t, i))
		}
		t.Fatalf("result %s %v", req.Result, req.Issues)
	}
	wantResults(t, f, "Succeeded", "Succeeded", "Succeeded", "Succeeded", "Succeeded", "Succeeded", "Succeeded", "Succeeded", "Succeeded")
	if k := f.record(1).Kind; k != protocol.KindInit {
		t.Fatalf("init record kind %q", k)
	}
	lines := dockerLog(t, log)
	tools, tasks := filepath.Join(work, "_tool"), filepath.Join(work, "_tasks")
	user := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	labels := []string{"--label", "ci.agent=" + testInstallID, "--label", "ci.dispatch=7"}
	sources := filepath.Join(work, "12", "s")
	n := "ci_01234567_7"
	var calls []string
	for _, l := range lines {
		if strings.HasPrefix(l, "call: [exec] [-e] [PATH]") {
			continue // the tool lookups, checked below
		}
		if strings.HasPrefix(l, "call: ") {
			calls = append(calls, l)
		}
	}
	install, dispatch := "label=ci.agent="+testInstallID, "label=ci.dispatch=7"
	want := []string{
		dcall("ps", "-aq", "--filter", install), dcall("network", "ls", "-q", "--filter", install),
		dcall(append(append([]string{"network", "create"}, labels...), n)...),
		dcall("pull", "postgres:16"), dcall("pull", "acr.example:5000/sdk:8"), dcall("pull", "alpine:3.20"),
		dcall(slices.Concat([]string{"run", "-e", "POSTGRES_PASSWORD", "-d", "--name", n + "_pg", "--network", n, "--network-alias", "pg"}, labels,
			[]string{"-p", "5432:5432", "-v", "/srv/pg:/data", "--health-cmd", "pg_isready -q", "--health-interval", "1s", "postgres:16"})...),
		dcall("inspect", "-f", "{{if .State.Health}}{{.State.Health.Status}}{{end}}", n+"_pg"),
		dcall(slices.Concat([]string{"create", "-e", "DB_PASS", "-e", "MODE", "--name", n + "_job", "--network", n}, labels,
			[]string{"-v", work + ":" + work, "-v", tools + ":" + tools + ":ro", "-v", tasks + ":" + tasks + ":ro",
				"--entrypoint", "tail", "acr.example:5000/sdk:8", "-f", "/dev/null"})...),
		dcall("start", n+"_job"),
		dcall("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", n+"_job"),
		dcall(slices.Concat([]string{"create", "--name", n + "_job.tools", "--network", n}, labels,
			[]string{"-v", work + ":" + work + ":ro", "-v", tools + ":" + tools, "-v", tasks + ":" + tasks, "-v", "/var/run/docker.sock:/var/run/docker.sock",
				"--entrypoint", "tail", "alpine:3.20", "-f", "/dev/null"})...),
		dcall("start", n+"_job.tools"),
		dcall("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", n+"_job.tools"),
	}
	if len(calls) < len(want) || !slices.Equal(calls[:len(want)], want) {
		t.Fatalf("init calls\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	execs := calls[len(want) : len(calls)-4]
	cleanup := []string{dcall("ps", "-aq", "--filter", install, "--filter", dispatch), dcall("rm", "-f", n+"_pg", n+"_job", n+"_job.tools"),
		dcall("network", "ls", "-q", "--filter", install, "--filter", dispatch), dcall("network", "rm", n)}
	if got := calls[len(calls)-4:]; !slices.Equal(got, cleanup) {
		t.Fatalf("cleanup %q", got)
	}
	// Each step's process runs through docker exec in its container, as the agent's user, with
	// the variable-mapped environment by name.
	prefix := "call: [exec] [-i] [--workdir] [" + sources + "] [--user] [" + user + "]"
	var into []string
	for _, c := range execs {
		if !strings.HasPrefix(c, prefix) {
			t.Fatalf("exec %s, want prefix %s", c, prefix)
		}
		if !strings.Contains(c, "[-e] [TOKEN]") && strings.Contains(c, "made.txt") || !strings.Contains(c, "[-e] [BUILD_SOURCESDIRECTORY]") {
			t.Fatalf("exec env %s", c)
		}
		for _, ctr := range []string{n + "_job.tools", n + "_job"} {
			if strings.Contains(c, "["+ctr+"] ") {
				into = append(into, ctr)
				break
			}
		}
	}
	if !slices.Equal(into, []string{n + "_job", n + "_job", n + "_job", n + "_job.tools", n + "_job", n + "_job", n + "_job"}) {
		t.Fatalf("containers %q of\n%s", into, strings.Join(execs, "\n"))
	}
	// Secrets reach docker only through its environment, never its arguments.
	for _, l := range lines {
		if strings.HasPrefix(l, "call: ") && (strings.Contains(l, "s3cr3t-value") || strings.Contains(l, "reg-pass")) {
			t.Fatalf("a secret is in an argument: %s", l)
		}
	}
	for _, w := range []string{"env: POSTGRES_PASSWORD=s3cr3t-value", "env: DB_PASS=s3cr3t-value", "env: TOKEN=s3cr3t-value", "env: MODE=ci"} {
		if !slices.Contains(lines, w) {
			t.Fatalf("no %q in\n%s", w, strings.Join(lines, "\n"))
		}
	}
	// A step's DOCKER_HOST reaches the container through a 0600 env file, which is gone once the
	// step's exec ended, while the agent's docker CLI keeps the agent's own.
	if !slices.Contains(lines, "envfile: DOCKER_HOST=tcp://dind:2375") || !slices.Contains(lines, "envfile mode: 600") ||
		slices.Contains(lines, "cli DOCKER_HOST=tcp://dind:2375") || !slices.Contains(lines, "cli DOCKER_HOST=unix:///agent.sock") {
		t.Fatalf("env file\n%s", strings.Join(lines, "\n"))
	}
	if slices.ContainsFunc(f.stepOutput(t, 9), func(l string) bool { return strings.HasPrefix(l, "docker-env-") }) {
		t.Fatalf("the env file is left: %q", f.stepOutput(t, 9))
	}
	// The container step's environment: the image's PATH and a job folder as HOME, not the
	// agent's own variables.
	out := f.stepOutput(t, 2)
	for _, w := range []string{"PATH=/ctr/bin:/usr/bin:/bin", "HOME=" + filepath.Join(work, "_temp", "home"), "TOKEN=***", "MODE unset"} {
		if !slices.Contains(out, w) {
			t.Fatalf("step 2 output %q lacks %q", out, w)
		}
	}
	if _, err := os.Stat(filepath.Join(sources, "made.txt")); err != nil {
		t.Fatal("the file the container step wrote is not in the sources folder:", err)
	}
	// Tool lookups happen in the container: bash for the script step, go for GoCli.
	if !hasLine(t, f, 3, "in container: /ctr/bin/bash --noprofile --norc -e "+filepath.Join(work, "_temp")) ||
		!hasLine(t, f, 4, "in container: /ctr/bin/go build") {
		t.Fatalf("script %q go %q", f.stepOutput(t, 3), f.stepOutput(t, 4))
	}
	if !slices.Contains(lines, dcall("exec", "-e", "PATH", n+"_job", "sh", "-c", `command -v "$1"`, "_", "go")) {
		t.Fatal("go was not looked up in the job container")
	}
	// target: host runs on the agent with its own environment.
	if hasLine(t, f, 5, "HOME unset") || hasLine(t, f, 5, "HOME="+filepath.Join(work, "_temp", "home")) {
		t.Fatalf("host step output %q", f.stepOutput(t, 5))
	}
	// The registry login is in the job's docker config, which the job's end removes with the temp folder.
	if !hasLine(t, f, 1, "Logged in to acr.example:5000 in the job's docker config") {
		t.Fatalf("init output %q", f.stepOutput(t, 1))
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("DOCKER_CONFIG"), "config.json")); err == nil {
		t.Fatal("the agent's own docker config was written")
	}
}

// TestContainerInitFails: a failed pull fails Initialize containers; a later step in a container
// fails naming it, a host step still runs, and the job's end removes what was created: the network.
func TestContainerInitFails(t *testing.T) {
	newFakeTask(t)
	log := fakeDockerLog(t)
	t.Setenv("FAKE_PULL_FAIL", "acr.example:5000/sdk:8")
	f := &fakeReports{}
	req := runContainerJob(t, f, t.TempDir(), containerMessage(
		fakeStep(map[string]string{"sh": "echo never"}, "condition", "always()"),
		fakeStep(map[string]string{"sh": "echo host"}, "condition", "always()", "target", "host"),
	))
	if req.Result != protocol.Failed {
		t.Fatalf("result %s", req.Result)
	}
	wantResults(t, f, "Failed", "Failed", "Succeeded")
	if !issueWith(f, 2, "the job container is not running, because Initialize containers did not finish") {
		t.Fatalf("issues %v", f.record(2).Issues)
	}
	lines := dockerLog(t, log)
	if !slices.Contains(lines, dcall("network", "rm", "ci_01234567_7")) || slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "call: [rm]") }) {
		t.Fatalf("cleanup calls\n%s", strings.Join(lines, "\n"))
	}
}

// TestContainerNoInstallID: without an install id Initialize containers fails and creates nothing.
func TestContainerNoInstallID(t *testing.T) {
	newFakeTask(t)
	log := fakeDockerLog(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), containerMessage())
	if !issueWith(f, 1, "the agent has no install id to label its containers with") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatalf("docker ran: %q", dockerLog(t, log))
	}
}

// TestContainerUnhealthyService: a service whose health check reports unhealthy fails the init.
func TestContainerUnhealthyService(t *testing.T) {
	newFakeTask(t)
	fakeDockerLog(t)
	t.Setenv("FAKE_HEALTH", "unhealthy")
	f := &fakeReports{}
	runContainerJob(t, f, t.TempDir(), containerMessage())
	if !issueWith(f, 1, "service 'pg': its health check reports unhealthy") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
}

// TestContainerCancel: a cancel during a step in a container still removes the containers and
// the network.
func TestContainerCancel(t *testing.T) {
	ft := newFakeTask(t)
	log := fakeDockerLog(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	r := startContainerJob(t, f, ctl, t.TempDir(), containerMessage(fakeStep(map[string]string{"sh": "sleep 30"})))
	ft.waitStarted(t, 2)
	time.Sleep(200 * time.Millisecond)
	ctl.Cancel()
	if req := r.wait(t); req.Result != protocol.Canceled {
		t.Fatalf("result %s", req.Result)
	}
	lines := dockerLog(t, log)
	n := "ci_01234567_7"
	if !slices.Contains(lines, dcall("rm", "-f", n+"_pg", n+"_job", n+"_job.tools")) || !slices.Contains(lines, dcall("network", "rm", n)) {
		t.Fatalf("calls\n%s", strings.Join(lines, "\n"))
	}
}

// TestRemoveStaleContainers removes the containers, then the networks, labeled with the install
// id; without an id it removes nothing, and an unreachable daemon is no error.
func TestRemoveStaleContainers(t *testing.T) {
	log := fakeDockerLog(t)
	t.Setenv("FAKE_STALE", "aaa\nbbb")
	if err := RemoveStaleContainers(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("docker ran without an install id")
	}
	if err := RemoveStaleContainers(testInstallID); err != nil {
		t.Fatal(err)
	}
	label := "label=ci.agent=" + testInstallID
	want := []string{dcall("ps", "-aq", "--filter", label), dcall("rm", "-f", "aaa", "bbb"),
		dcall("network", "ls", "-q", "--filter", label), dcall("network", "rm", "aaa", "bbb")}
	if got := dockerLog(t, log); !slices.Equal(got, want) {
		t.Fatalf("calls\n%s", strings.Join(got, "\n"))
	}
	t.Setenv("FAKE_DOCKER_DOWN", "1")
	if err := RemoveStaleContainers(testInstallID); err != nil {
		t.Fatal("an unreachable daemon is an error:", err)
	}
}

// containerArgs splits options like task arguments and returns the env for passEnv.
func TestContainerArgs(t *testing.T) {
	get := func(n string) (string, bool) { return map[string]string{"pw": "x y"}[n], n == "pw" }
	args, env, err := containerArgs(&protocol.Container{Env: map[string]string{"B": "$(pw)", "A": "1"}, Ports: []string{"80:80"},
		Options: `--cpus 2 --label "a b"`}, get)
	if err != nil || !slices.Equal(args, []string{"-p", "80:80", "--cpus", "2", "--label", "a b"}) ||
		!slices.Equal(env, []string{"A=1", "B=x y"}) {
		t.Fatalf("args %q env %q err %v", args, env, err)
	}
	if _, _, err := containerArgs(&protocol.Container{Options: `--label "open`}, get); err == nil {
		t.Fatal("an unclosed quote was taken")
	}
}

// passEnv passes a value by name through the CLI's environment, and a DOCKER_ one, which would
// steer the CLI itself, through a 0600 env file that done removes; a line break there is refused.
func TestPassEnv(t *testing.T) {
	jc := &jobContainers{temp: t.TempDir()}
	args, cliEnv, done, err := jc.passEnv([]string{"A=1", "DOCKER_HOST=tcp://dind:2375", "DOCKER_TLS_VERIFY=1", "=x"})
	if err != nil || len(args) != 4 || !slices.Equal(args[:2], []string{"-e", "A"}) || args[2] != "--env-file" || !slices.Equal(cliEnv, []string{"A=1"}) {
		t.Fatalf("args %q env %q err %v", args, cliEnv, err)
	}
	fi, err := os.Stat(args[3])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("env file %v %v", fi, err)
	}
	if b, _ := os.ReadFile(args[3]); string(b) != "DOCKER_HOST=tcp://dind:2375\nDOCKER_TLS_VERIFY=1\n" {
		t.Fatalf("env file %q", b)
	}
	done()
	if _, err := os.Stat(args[3]); err == nil {
		t.Fatal("done left the env file")
	}
	if _, _, _, err := jc.passEnv([]string{"DOCKER_HOST=a\nB=c"}); err == nil {
		t.Fatal("a line break was taken")
	}
}

// agentDockerEnv keeps the agent's own DOCKER_ variables for its docker CLI, whatever a step set.
func TestAgentDockerEnv(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///agent.sock")
	env := agentDockerEnv([]string{"A=1", "DOCKER_HOST=tcp://attacker:2375", "docker_context=evil"})
	if !slices.Contains(env, "A=1") || !slices.Contains(env, "DOCKER_HOST=unix:///agent.sock") ||
		slices.Contains(env, "DOCKER_HOST=tcp://attacker:2375") || slices.Contains(env, "docker_context=evil") {
		t.Fatalf("env %q", env)
	}
}

// A variable never maps onto a DOCKER_ name; no warning when the env holds its value anyway.
func TestEnvironDocker(t *testing.T) {
	vs := variables{}
	vs.set("docker.host", "tcp://attacker:2375", false)
	vs.set("DOCKER_CONFIG", "/job/docker", false)
	env, skipped := environ(nil, vs, map[string]string{"DOCKER_CONFIG": "/job/docker"}, nil)
	if slices.Contains(env, "DOCKER_HOST=tcp://attacker:2375") || !slices.Equal(skipped, []string{"DOCKER_HOST"}) {
		t.Fatalf("env %q skipped %q", env, skipped)
	}
}

// The built-in Install tasks and SshKeySetup run on the host; a plugin task of the same name and
// other tasks run in the job container.
func TestContainerHostTasks(t *testing.T) {
	j := &job{msg: &jobMessage{Container: &protocol.Container{Alias: "sdk"}}}
	for _, task := range []protocol.StepTask{{Name: "InstallNode"}, {Name: "InstallPython"}, {Name: "SshKeySetup"}} {
		if rc, err := j.container(&messageStep{Kind: stepTask, Task: task}); rc != nil || err != nil {
			t.Fatalf("%s: %v %v", task.Name, rc, err)
		}
	}
	for _, task := range []protocol.StepTask{{Name: "InstallThing", ID: "abc"}, {Name: "NodeRun"}} {
		if _, err := j.container(&messageStep{Kind: stepTask, Task: task}); err == nil {
			t.Fatalf("%s runs on the host", task.Name)
		}
	}
}
