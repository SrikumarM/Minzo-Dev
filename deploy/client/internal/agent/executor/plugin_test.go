// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

const helloID = "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"

// bundleReports is fakeReports with a task bundle server: every download answers zip.
type bundleReports struct {
	*fakeReports
	bmu  sync.Mutex
	zip  []byte
	gets int
}

func (b *bundleReports) TaskBundle(_ context.Context, id, version string, w io.Writer) error {
	b.bmu.Lock()
	b.gets++
	b.bmu.Unlock()
	_, err := w.Write(b.zip)
	return err
}

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func pluginZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(cmpMode(e.mode))
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body))
	}
	zw.Close()
	return b.Bytes()
}

func cmpMode(m fs.FileMode) fs.FileMode {
	if m == 0 {
		return 0o644 // no execute bit: the agent adds it to a process target
	}
	return m
}

// pluginStep is a step of plugin task Hello 1.0.0 whose bundle is data, with handlers execution.
func pluginStep(data []byte, execution map[string]protocol.TaskHandler, inputs map[string]string, kv ...any) map[string]any {
	sum := sha256.Sum256(data)
	s := fakeStep(inputs, kv...)
	s["task"] = protocol.StepTask{Name: "Hello", Version: "1.0.0", Handler: "process", ID: helloID, SHA256: hex.EncodeToString(sum[:]),
		Execution: execution, MinimumAgentVersion: "1.0.0", InputTypes: map[string]string{"hook": "connection:generic", "cert": "secureFile"}}
	s["displayName"] = "Hello"
	return s
}

func process(target string) map[string]protocol.TaskHandler {
	return map[string]protocol.TaskHandler{"process": {Target: target, Platforms: []string{"linux-x64", "linux-arm64", "darwin-arm64", "darwin-x64"}}}
}

// runWith runs msg to its end with client c in the work folder work.
func runWith(t *testing.T, c ReportClient, work string, msg map[string]any) protocol.CompleteRequest {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Client: c, Work: work, Secret: "agent-secret", Agent: map[string]string{"Agent.Name": "a1"}}
	req, ok := Run(context.Background(), cfg, NewControl(time.Hour, 5*time.Minute), raw)
	if !ok {
		t.Fatal("the job is not to be completed")
	}
	return req
}

func hasLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("no line %q in %q", w, got)
		}
	}
}

// TestPluginProcessHandler: a process handler gets the environment contract, its logging commands
// act as any step's, a plugin input named failOnStderr changes nothing, and the bundle is
// downloaded once per version and checked on every use.
func TestPluginProcessHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script target")
	}
	script := `#!/bin/sh
echo "input=$INPUT_GREETING"
echo "var=$MZ_VAR_BUILD_BUILDNUMBER"
echo "secret=$MZ_SECRET_MYSECRET"
echo "unmapped=${MZ_SECRET_OTHER:-none}"
echo "secretvar=${MZ_VAR_MYSECRET:-none}"
echo "conn=$MZ_CONNECTION_HOOK_URL $MZ_CONNECTION_HOOK_SCHEME $MZ_CONNECTION_HOOK_AUTH_TOKEN"
echo "cert=$(cat "$INPUT_CERT")"
echo "server=$MZ_SERVER_URI"
echo "dir=$MZ_TASK_DIR"
echo "vars=$MZ_VAR_A_B"
echo "oops" >&2
echo "node_path=$NODE_PATH"
echo "groups=${INPUT_GROUPS:-none}"
echo "##mz[task.setvariable variable=out;isOutput=true]42"
echo "##mz[task.complete result=SucceededWithIssues]done"
`
	data := pluginZip(t, zipEntry{name: "task.yaml", body: "id: x"}, zipEntry{name: "bin/run.sh", body: script})
	c := &bundleReports{fakeReports: &fakeReports{}, zip: data}
	c.secureFiles = map[string][]byte{"cert.pfx": []byte("pfx-bytes")}
	msg := fakeMessage(pluginStep(data, process("bin/run.sh"), map[string]string{"greeting": "hi", "hook": "h1", "cert": "cert.pfx", "failOnStderr": "true"},
		"name", "hello", "env", map[string]string{"MY": "$(mySecret)"}))
	msg["variables"] = map[string]string{"System.DefinitionId": "12", "Build.BuildNumber": "20261029.1", "System.ServerUri": "https://ci.example/",
		"a.b": "dotted", "a_b": "underscored", "input.groups": "sudo", "mz.secret.other": "leaked"}
	msg["secrets"] = map[string]string{"mySecret": "s3cr3t-value", "other": "other-secret"}
	msg["connections"] = map[string]protocol.Connection{"h1": {Kind: "generic", URL: "https://hook.example", Auth: protocol.ConnectionAuth{Token: "tok-value-123"}}}
	work := t.TempDir()
	req := runWith(t, c, work, msg)
	rec := c.record(1)
	if rec.Result != protocol.SucceededWithIssues {
		t.Fatalf("result %s, issues %q, lines %q", rec.Result, issueTexts(rec.Issues), c.stepOutput(t, 1))
	}
	cached := filepath.Join(work, "_tasks", "Hello_"+helloID, "1.0.0.zip")
	out := c.stepOutput(t, 1)
	hasLines(t, out, "input=hi", "var=20261029.1", "secret=***", "unmapped=none", "secretvar=none",
		"conn=https://hook.example token ***", "cert=pfx-bytes", "server=https://ci.example/", "vars=underscored", "groups=none",
		"node_path="+filepath.Join(work, "_tasks", "_sdk", "1.0.0", "node_modules"))
	// The bundle is extracted for the step under the job's temp folder, which the job empties.
	i := slices.IndexFunc(out, func(l string) bool { return strings.HasPrefix(l, "dir=") })
	if i < 0 || !strings.HasPrefix(out[i], "dir="+filepath.Join(work, "_temp", "task-Hello-")) {
		t.Fatalf("MZ_TASK_DIR line %d in %q", i, out)
	} else if _, err := os.Stat(strings.TrimPrefix(out[i], "dir=")); err == nil {
		t.Errorf("the extracted bundle outlived its job")
	}
	if !strings.Contains(string(req.Outputs), `"hello.out":"42"`) {
		t.Errorf("outputs %s", req.Outputs)
	}
	for _, f := range []string{"node_modules/@ci/task-sdk/index.js", "node_modules/@ci/task-sdk/package.json", "TaskSdk/TaskSdk.psm1", "TaskSdk/TaskSdk.psd1"} {
		if _, err := os.Stat(filepath.Join(work, "_tasks", "_sdk", "1.0.0", f)); err != nil {
			t.Errorf("SDK file %s: %v", f, err)
		}
	}
	if b, err := os.ReadFile(cached); err != nil || !bytes.Equal(b, data) {
		t.Errorf("cached zip: %v", err)
	}

	// The next job reuses the zip; a cached zip that an earlier job changed is downloaded again.
	runWith(t, c, work, msg)
	os.WriteFile(cached, append(slices.Clone(data), 'x'), 0o644)
	c2 := &bundleReports{fakeReports: &fakeReports{}, zip: data}
	c2.secureFiles = c.secureFiles
	runWith(t, c2, work, msg)
	if c.gets != 1 || c2.gets != 1 || c2.record(1).Result != protocol.SucceededWithIssues {
		t.Errorf("%d then %d downloads, result %s: want one, then one after the cached zip changed", c.gets, c2.gets, c2.record(1).Result)
	}
	if !slices.ContainsFunc(issueTexts(c2.record(1).Issues), func(s string) bool { return strings.Contains(s, "no longer matches its sha256") }) {
		t.Errorf("issues %q", issueTexts(c2.record(1).Issues))
	}
}

// TestPluginResults: a non-zero exit fails the step whatever task.complete said, and
// task.complete Failed fails a step that exits 0 (ADR 0029).
func TestPluginResults(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script targets")
	}
	data := pluginZip(t,
		zipEntry{name: "exit3.sh", body: "#!/bin/sh\necho '##mz[task.complete result=Succeeded]ok'\nexit 3\n"},
		zipEntry{name: "failed.sh", body: "#!/bin/sh\necho '##mz[task.complete result=Failed]bad'\n"},
		zipEntry{name: "ok.sh", body: "#!/bin/sh\necho fine\n"})
	c := &bundleReports{fakeReports: &fakeReports{}, zip: data}
	runWith(t, c, t.TempDir(), fakeMessage(
		pluginStep(data, process("exit3.sh"), nil, "condition", "always()"),
		pluginStep(data, process("failed.sh"), nil, "condition", "always()"),
		pluginStep(data, process("ok.sh"), nil, "condition", "always()")))
	wantResults(t, c.fakeReports, protocol.Failed, protocol.Failed, protocol.Succeeded)
	if is := issueTexts(c.record(1).Issues); !slices.Contains(is, "error: the process exited with code 3") {
		t.Errorf("step 1 issues %q", is)
	}
	if c.gets != 1 {
		t.Errorf("%d downloads of one version", c.gets)
	}
}

// TestPluginBundleSafety: a bundle that does not match the pinned sha256, or that would write
// outside its folder, fails the step and leaves no cache entry.
func TestPluginBundleSafety(t *testing.T) {
	good := pluginZip(t, zipEntry{name: "run.sh", body: "#!/bin/sh\n"})
	evil := pluginZip(t, zipEntry{name: "run.sh", body: "#!/bin/sh\n"}, zipEntry{name: "../escape.txt", body: "x"})
	link := pluginZip(t, zipEntry{name: "run.sh", body: "#!/bin/sh\n"}, zipEntry{name: "l", body: "../../outside", mode: fs.ModeSymlink | 0o777})
	for _, tc := range []struct {
		name         string
		served, sent []byte
		want         string
	}{
		{"sha256", evil, good, "does not match the sha256 the server pinned"},
		{"zip slip", evil, evil, "outside the target folder"},
		{"link", link, link, "outside the target folder"},
	} {
		c := &bundleReports{fakeReports: &fakeReports{}, zip: tc.served}
		work := t.TempDir()
		runWith(t, c, work, fakeMessage(pluginStep(tc.sent, process("run.sh"), nil)))
		rec := c.record(1)
		if rec.Result != protocol.Failed || !strings.Contains(strings.Join(issueTexts(rec.Issues), "\n"), tc.want) {
			t.Errorf("%s: %s %q, want Failed with %q", tc.name, rec.Result, issueTexts(rec.Issues), tc.want)
		}
		if _, err := os.Stat(filepath.Join(work, "_tasks", "Hello_"+helloID, "1.0.0.zip")); (err == nil) != (tc.name != "sha256") {
			t.Errorf("%s: cached zip %v; only a zip that matches is kept", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(work, "_temp", "escape.txt")); err == nil {
			t.Errorf("%s: an entry landed outside the bundle folder", tc.name)
		}
	}
}

func TestPickHandler(t *testing.T) {
	all := protocol.StepTask{Name: "T", Execution: map[string]protocol.TaskHandler{
		"process": {Target: "bin/t", Platforms: []string{"linux-x64", "windows-x64"}}, "node": {Target: "index.js"},
		"pwsh": {Target: "main.ps1"}, "powershell": {Target: "main.ps1"}}}
	ps := protocol.StepTask{Name: "P", Execution: map[string]protocol.TaskHandler{"pwsh": {Target: "a.ps1"}, "powershell": {Target: "b.ps1"}}}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }
	for _, tc := range []struct {
		task       protocol.StepTask
		goos, arch string
		has        func(string) bool
		want       string
	}{
		{all, "linux", "amd64", yes, "process"},
		{all, "windows", "amd64", yes, "process"},
		{all, "linux", "arm64", yes, "node"}, // linux-arm64 is not among the process platforms
		{all, "darwin", "arm64", no, "node"},
		{ps, "linux", "amd64", yes, "pwsh"},
		{ps, "windows", "amd64", no, "powershell"},
		{ps, "linux", "amd64", no, ""},
	} {
		got, _, err := pickHandler(tc.task, tc.goos, tc.arch, tc.has)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%s on %s/%s: %q, %v; want %q", tc.task.Name, tc.goos, tc.arch, got, err, tc.want)
		}
	}
	if _, _, err := pickHandler(ps, "linux", "amd64", no); err == nil || !strings.Contains(err.Error(), "task P has no handler this agent can run: it lists powershell, pwsh, and this agent is linux-x64") {
		t.Errorf("error %v", err)
	}
}

func TestCheckAgentVersion(t *testing.T) {
	task := protocol.StepTask{Name: "WebhookNotify", MinimumAgentVersion: "1.2.0"}
	for agent, ok := range map[string]bool{"dev": true, "1.2.0": true, "1.10.0": true, "2.0.0": true, "1.1.9": false, "0.9.0": false} {
		err := checkAgentVersion(task, agent)
		if (err == nil) != ok {
			t.Errorf("agent %s: %v", agent, err)
		}
		if !ok && err.Error() != "task WebhookNotify needs agent 1.2.0 or later; this agent is "+agent {
			t.Errorf("message %q", err)
		}
	}
	if err := checkAgentVersion(protocol.StepTask{Name: "X"}, "0.1.0"); err != nil {
		t.Errorf("no minimum: %v", err)
	}
}

func TestConnectionEnv(t *testing.T) {
	for _, tc := range []struct {
		auth protocol.ConnectionAuth
		want string
	}{
		{protocol.ConnectionAuth{Token: "t"}, "AUTH_TOKEN=t SCHEME=token URL=u"},
		{protocol.ConnectionAuth{Username: "me", Password: "pw"}, "AUTH_PASSWORD=pw DATA_USERNAME=me SCHEME=basic URL=u"},
		{protocol.ConnectionAuth{Kubeconfig: "k"}, "AUTH_KUBECONFIG=k SCHEME=kubeconfig URL=u"},
		{protocol.ConnectionAuth{Token: "t", CACert: "c", Insecure: true}, "AUTH_TOKEN=t DATA_CACERT=c DATA_INSECURE=true SCHEME=token URL=u"},
		{protocol.ConnectionAuth{}, "SCHEME=none URL=u"},
		{protocol.ConnectionAuth{Username: "me", PrivateKey: "k", Passphrase: "p", KnownHosts: "h"}, "DATA_USERNAME=me SCHEME=basic URL=u"},
	} {
		env := connectionEnv(protocol.Connection{Kind: "generic", URL: "u", Auth: tc.auth})
		var got []string
		for _, k := range slices.Sorted(maps.Keys(env)) {
			got = append(got, k+"="+env[k])
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%+v: %q, want %q", tc.auth, strings.Join(got, " "), tc.want)
		}
	}
}

func TestCloudConnectionEnv(t *testing.T) {
	for _, tc := range []struct {
		conn protocol.Connection
		want string
	}{
		{protocol.Connection{Kind: "cloud", Provider: "aws", Region: "ap-southeast-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIA", SecretAccessKey: "S", SessionToken: "ST"}}},
			"AUTH_SECRETACCESSKEY=S AUTH_SESSIONTOKEN=ST DATA_ACCESSKEYID=AKIA DATA_PROVIDER=aws DATA_REGION=ap-southeast-1 SCHEME=cloud URL="},
		{protocol.Connection{Kind: "cloud", Provider: "azure",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{Ambient: true}}},
			"DATA_AMBIENT=true DATA_PROVIDER=azure SCHEME=cloud URL="},
		{protocol.Connection{Kind: "cloud", Provider: "oci", Region: "us-ashburn-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{UserOCID: "u", TenancyOCID: "tn", Fingerprint: "fp", PrivateKey: "KEY"}}},
			"AUTH_PRIVATEKEY=KEY DATA_FINGERPRINT=fp DATA_PROVIDER=oci DATA_REGION=us-ashburn-1 DATA_TENANCYOCID=tn DATA_USEROCID=u SCHEME=cloud URL="},
	} {
		env := connectionEnv(tc.conn)
		var got []string
		for _, k := range slices.Sorted(maps.Keys(env)) {
			got = append(got, k+"="+env[k])
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s: %q, want %q", tc.conn.Provider, strings.Join(got, " "), tc.want)
		}
	}
}

// TestCloudConnectionMasking: a cloud connection's credential values are masked, its identifiers
// are not.
func TestCloudConnectionMasking(t *testing.T) {
	a := protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIAID", SecretAccessKey: "sekret", SessionToken: "sess",
		ClientSecret: "csec", PrivateKey: "pem", TenantID: "tid"}}
	secrets := a.Secrets()
	for _, want := range []string{"sekret", "sess", "csec", "pem"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() missing %q: %v", want, secrets)
		}
	}
	for _, notSecret := range []string{"AKIAID", "tid"} {
		if slices.Contains(secrets, notSecret) {
			t.Errorf("Secrets() masks identifier %q: %v", notSecret, secrets)
		}
	}
}

// TestPluginNodeHandler runs a node handler with the agent's SDK, when node is on PATH: the tool
// cache gets that node as 24.0.0, so nothing is downloaded.
func TestPluginNodeHandler(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("node is not on PATH")
	}
	work := t.TempDir()
	bin := filepath.Join(work, "_tool", "node", "24.0.0", toolArch(), "node-v24.0.0", "bin")
	os.MkdirAll(bin, 0o755)
	os.Symlink(node, filepath.Join(bin, "node"))
	os.WriteFile(filepath.Join(work, "_tool", "node", "24.0.0", toolArch()+".complete"), nodeVerified(nodeMirror), 0o644)
	index := `const sdk = require('@ci/task-sdk');
sdk.setVariable('greeting', 'hello ' + sdk.getInput('greeting', true), { output: true });
sdk.logIssue('warning', 'careful; ]now', { code: 'W1' });
sdk.setResult('SucceededWithIssues', 'done');
`
	data := pluginZip(t, zipEntry{name: "index.js", body: index})
	c := &bundleReports{fakeReports: &fakeReports{}, zip: data}
	req := runWith(t, c, work, fakeMessage(pluginStep(data, map[string]protocol.TaskHandler{"node": {Target: "index.js"}},
		map[string]string{"greeting": "world"}, "name", "n")))
	rec := c.record(1)
	if rec.Result != protocol.SucceededWithIssues || !slices.Contains(issueTexts(rec.Issues), "warning: careful; ]now") {
		t.Fatalf("%s %q %q", rec.Result, issueTexts(rec.Issues), c.stepOutput(t, 1))
	}
	if !strings.Contains(string(req.Outputs), `"n.greeting":"hello world"`) {
		t.Errorf("outputs %s", req.Outputs)
	}
}

// TestPluginGitConnection: a connection:git input takes only a git host with an API, though the
// job received another connection under that name for another step.
func TestPluginGitConnection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script target")
	}
	data := pluginZip(t, zipEntry{name: "run.sh", body: "#!/bin/sh\necho url=$MZ_CONNECTION_REPO_URL\n"})
	step := func(conn string) map[string]any {
		st := pluginStep(data, process("run.sh"), map[string]string{"repo": conn}, "condition", "always()")
		task := st["task"].(protocol.StepTask)
		task.InputTypes = map[string]string{"repo": "connection:git"}
		st["task"] = task
		return st
	}
	c := &bundleReports{fakeReports: &fakeReports{}, zip: data}
	msg := fakeMessage(step("cluster"), step("host"))
	msg["connections"] = map[string]protocol.Connection{
		"cluster": {Kind: "kubernetes", URL: "https://k8s.example", Auth: protocol.ConnectionAuth{Token: "kube-token-123"}},
		"host":    {Kind: "gitlab", URL: "https://git.example", Auth: protocol.ConnectionAuth{Token: "git-token-456"}},
	}
	runWith(t, c, t.TempDir(), msg)
	wantResults(t, c.fakeReports, protocol.Failed, protocol.Succeeded)
	if is := strings.Join(issueTexts(c.record(1).Issues), "\n"); !strings.Contains(is, "did not receive git connection 'cluster'") {
		t.Errorf("issues %q", is)
	}
	hasLines(t, c.stepOutput(t, 2), "url=https://git.example")
}

// TestPluginNodeVerified: the node handler runs only a Node.js from the default mirror whose sha256
// was verified: an unverified copy in the tool cache is not used, and a download without a
// published sha256 fails.
func TestPluginNodeVerified(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a shell script stands in for node")
	}
	ts := newToolServer(t)
	saved := nodeMirror
	nodeMirror = ts.URL + "/dist"
	t.Cleanup(func() { nodeMirror = saved })
	key, osName, _ := nodeKey()
	ts.putJSON(t, "/dist/index.json", []nodeRelease{{Version: "v24.2.0", Files: []string{key}}})
	top := "node-v24.2.0-" + osName + "-" + toolArch()
	archive := tarGz(t, tarEntry{name: top + "/bin/node", typ: tar.TypeReg, mode: 0o755, body: "#!/bin/sh\necho verified-node \"$(basename \"$1\")\"\n"})
	ts.put("/dist/v24.2.0/"+top+".tar.gz", archive)
	work := t.TempDir()
	// A newer 24.x that InstallNode cached without a checksum.
	stale := filepath.Join(work, "_tool", "node", "24.9.0", toolArch())
	writeTree(t, filepath.Join(stale, "node-v24.9.0", "bin"), map[string]string{"node": "#!/bin/sh\necho unverified-node\n"})
	os.Chmod(filepath.Join(stale, "node-v24.9.0", "bin", "node"), 0o755)
	os.WriteFile(stale+".complete", nil, 0o644)
	data := pluginZip(t, zipEntry{name: "index.js", body: "1"})
	run := func() *bundleReports {
		c := &bundleReports{fakeReports: &fakeReports{}, zip: data}
		runWith(t, c, work, fakeMessage(pluginStep(data, map[string]protocol.TaskHandler{"node": {Target: "index.js"}}, nil)))
		return c
	}
	c := run()
	if rec := c.record(1); rec.Result != protocol.Failed || !strings.Contains(strings.Join(issueTexts(rec.Issues), "\n"), "no sha256 is published") {
		t.Fatalf("without a checksum: %s %q %q", rec.Result, issueTexts(rec.Issues), c.stepOutput(t, 1))
	}
	sum := sha256.Sum256(archive)
	ts.put("/dist/v24.2.0/SHASUMS256.txt", []byte(hex.EncodeToString(sum[:])+"  "+top+".tar.gz\n"))
	for range 2 {
		c = run()
		if c.record(1).Result != protocol.Succeeded {
			t.Fatalf("%s %q %q", c.record(1).Result, issueTexts(c.record(1).Issues), c.stepOutput(t, 1))
		}
		hasLines(t, c.stepOutput(t, 1), "verified-node index.js")
	}
	if n := ts.count("/dist/v24.2.0/" + top + ".tar.gz"); n != 2 {
		t.Errorf("%d downloads, want 2: the refused one, then one the next job reuses", n)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "_tool", "node", "24.2.0", toolArch()+".complete")); !bytes.Equal(b, nodeVerified(nodeMirror)) {
		t.Errorf("marker %q", b)
	}
}
