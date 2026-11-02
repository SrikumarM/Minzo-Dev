// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// fakeSonar is a SonarQube web API: credential checks, server tasks that go through statuses
// (the last one repeats), and quality gates by analysis id.
type fakeSonar struct {
	*httptest.Server
	auth    string
	invalid bool // api/authentication/validate answers valid: false
	mu      sync.Mutex
	tasks   map[string][]string
	polls   map[string]int
	gates   map[string]string
	badAuth int
}

func newFakeSonar(t *testing.T, auth string) *fakeSonar {
	fs := &fakeSonar{auth: auth, tasks: map[string][]string{}, polls: map[string]int{}, gates: map[string]string{}}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if r.Header.Get("Authorization") != fs.auth {
			fs.badAuth++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/authentication/validate":
			fmt.Fprintf(w, `{"valid":%t}`, !fs.invalid)
		case "/api/ce/task":
			id := r.URL.Query().Get("id")
			seq, ok := fs.tasks[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			st := seq[min(fs.polls[id], len(seq)-1)]
			fs.polls[id]++
			fmt.Fprintf(w, `{"task":{"id":%q,"status":%q,"analysisId":"A-%s","errorMessage":"boom"}}`, id, st, id)
		case "/api/qualitygates/project_status":
			g, ok := fs.gates[r.URL.Query().Get("analysisId")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(g))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fs.Close)
	return fs
}

func basic(cred string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(cred)) }

func sonarMessage(url string, vars map[string]string, steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"sq":  {Kind: "generic", URL: url + "/", Auth: protocol.ConnectionAuth{Token: "sq-tok"}},
		"sqp": {Kind: "generic", URL: url, Auth: protocol.ConnectionAuth{Username: "ci", Password: "sq-pass"}},
		"reg": {Kind: "registry", URL: url, Auth: protocol.ConnectionAuth{Token: "reg-tok"}},
	}
	for k, v := range vars {
		m["variables"].(map[string]string)[k] = v
	}
	return m
}

func shortPoll(t *testing.T) {
	saved := codeQualityPoll
	codeQualityPoll = 10 * time.Millisecond
	t.Cleanup(func() { codeQualityPoll = saved })
}

// metaFile is sh that sets f to the sonar.scanner.metadataFilePath of SONARQUBE_SCANNER_PARAMS.
const metaFile = `f=$(printf '%s' "$SONARQUBE_SCANNER_PARAMS" | sed -n 's/.*"sonar.scanner.metadataFilePath":"\([^"]*\)".*/\1/p')`

func lineWith(t *testing.T, f *fakeReports, seq int, prefix string) string {
	t.Helper()
	for _, l := range f.stepOutput(t, seq) {
		if v, ok := strings.CutPrefix(l, prefix); ok {
			return v
		}
	}
	t.Fatalf("step %d printed no %s: %q", seq, prefix, f.stepOutput(t, seq))
	return ""
}

// TestCodeQualityCLI: Prepare checks the token and installs the bundled standalone scanner from
// the tool cache with its sha256; Analyze runs it on the Java of jdkversion with the settings and
// the token in the environment only; Publish waits out a pending task and logs an OK gate.
func TestCodeQualityCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	newFakeTask(t)
	shortPoll(t)
	sq := newFakeSonar(t, basic("sq-tok:"))
	sq.tasks["T1"] = []string{"PENDING", "IN_PROGRESS", "SUCCESS"}
	sq.gates["A-T1"] = `{"projectStatus":{"status":"OK","conditions":[{"status":"OK","metricKey":"new_coverage","comparator":"LT","errorThreshold":"80","actualValue":"91.5"}]}}`
	ts := newToolServer(t)
	saved := sonarCLIDownloads
	sonarCLIDownloads = ts.URL
	t.Cleanup(func() { sonarCLIDownloads = saved })
	v := sonarCLIVersion
	zip := zipOf(t, "sonar-scanner-"+v+"/lib/sonar-scanner-cli-"+v+".jar", "jar", "sonar-scanner-"+v+"/conf/sonar-scanner.properties", "")
	sum := sha256.Sum256(zip)
	ts.put("/sonar-scanner-cli-"+v+".zip", zip)
	ts.put("/sonar-scanner-cli-"+v+".zip.sha256", []byte(hex.EncodeToString(sum[:])))
	java17 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(java17, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTool(t, filepath.Join(java17, "bin"), "java", `echo "params=$SONARQUBE_SCANNER_PARAMS"; echo "token=$SONAR_TOKEN"; echo "javahome=$JAVA_HOME"
[ -n "$FAIL" ] && exit 3
`+metaFile+`
printf 'projectKey=acme_web\nserverUrl=http://elsewhere\ndashboardUrl=http://dash/acme_web\nceTaskId=T1\n' > "$f"`, 0o755)
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, sonarMessage(sq.URL, map[string]string{"JAVA_HOME_17_X64": java17},
		workStep("mkdir -p src"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sq", "scannerMode": "cli", "configMode": "manual",
			"cliProjectKey": "acme_web", "cliSources": "src", "extraProperties": "# a comment\n\nsonar.exclusions = **/*.bin\n"}),
		installStep("CodeQualityAnalyze", map[string]string{}),
		installStep("CodeQualityPublish", map[string]string{"pollingTimeoutSec": "30"}),
		fakeStep(map[string]string{"env": "CODEQUALITY_QUALITYGATESTATUS"}),
		installStep("CodeQualityAnalyze", map[string]string{"jdkversion": "JAVA_HOME_21_X64"}, "env", map[string]string{"FAIL": "1", "JAVA_HOME": java17}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	home := filepath.Join(work, "_tool", "sonar-scanner", v, "any", "sonar-scanner-"+v)
	calls := toolCalls(t, f, 3)
	if len(calls) != 1 {
		t.Fatalf("java calls %q", calls)
	}
	wantCall(t, calls[0], wd, "-Djava.awt.headless=true", "-classpath", filepath.Join(home, "lib", "sonar-scanner-cli-"+v+".jar"),
		"-Dscanner.home="+home, "-Dproject.home="+wd, "org.sonarsource.scanner.cli.Main")
	params := lineWith(t, f, 3, "params=")
	for _, want := range []string{`"sonar.host.url":"` + sq.URL + `"`, `"sonar.projectKey":"acme_web"`, `"sonar.projectVersion":"1.0"`,
		`"sonar.sources":"src"`, `"sonar.exclusions":"**/*.bin"`, `"sonar.token":"***"`, `"sonar.scanner.metadataFilePath":"` + filepath.Join(work, "_temp")} {
		if !strings.Contains(params, want) {
			t.Errorf("params %s lack %s", params, want)
		}
	}
	if strings.Contains(params, "sonar.projectName") || lineWith(t, f, 3, "token=") != "***" || lineWith(t, f, 3, "javahome=") != java17 {
		t.Errorf("lines %q", f.stepOutput(t, 3))
	}
	if !hasLine(t, f, 2, "accepted the credentials") || !hasLine(t, f, 4, "is PENDING on the server") ||
		!hasLine(t, f, 4, "Quality gate of acme_web: OK http://dash/acme_web") || !hasLine(t, f, 4, "OK new_coverage: 91.5, error when LT 80") {
		t.Errorf("publish lines %q", f.stepOutput(t, 4))
	}
	if envLine(t, f, 5, "CODEQUALITY_QUALITYGATESTATUS") != "OK" || sq.polls["T1"] != 3 || sq.badAuth != 0 {
		t.Errorf("status %q, polls %d, bad auth %d", f.stepOutput(t, 5), sq.polls["T1"], sq.badAuth)
	}
	// JAVA_HOME_21_X64 is not set, so jdkversion falls back to JAVA_HOME; the scanner's exit fails the step.
	if !issueWith(f, 6, "exited with code 3") || lineWith(t, f, 6, "javahome=") != java17 {
		t.Errorf("issues %v", f.record(6).Issues)
	}
	for seq := 1; seq <= 6; seq++ {
		if hasLine(t, f, seq, "sq-tok") {
			t.Errorf("step %d logs the token: %q", seq, f.stepOutput(t, seq))
		}
	}
	// A configMode file step names the properties file to the scanner; a second job reads the cache.
	f = &fakeReports{}
	runInWork(t, f, work, sonarMessage(sq.URL, map[string]string{"JAVA_HOME_17_X64": java17},
		workStep("true"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sq", "scannerMode": "cli", "configFile": "conf/sq.properties"}),
		installStep("CodeQualityAnalyze", map[string]string{})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wd = envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	if args := toolCalls(t, f, 3)[0].args; args[len(args)-1] != "-Dproject.settings="+filepath.Join(wd, "conf", "sq.properties") {
		t.Errorf("args %q", args)
	}
	if n := ts.count("/sonar-scanner-cli-" + v + ".zip"); n != 1 {
		t.Errorf("%d downloads, want 1", n)
	}
}

// TestCodeQualityDotnet: the .NET scanner's begin runs in Prepare and end in Analyze, with user
// and password credentials in the environment; Publish finds the report in the scanner's own
// folder and a failed gate is a warning, not a failure.
func TestCodeQualityDotnet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	newFakeTask(t)
	shortPoll(t)
	fakeTools(t, map[string]string{"dotnet": `echo "params=$SONARQUBE_SCANNER_PARAMS"; echo "token=$SONAR_TOKEN"
if [ "$2" = end ]; then mkdir -p .sonarqube/out/.sonar && printf 'projectKey=acme_orders\nceTaskId=T2\n' > .sonarqube/out/.sonar/report-task.txt; fi`})
	sq := newFakeSonar(t, basic("ci:sq-pass"))
	sq.tasks["T2"] = []string{"SUCCESS"}
	sq.gates["A-T2"] = `{"projectStatus":{"status":"ERROR","conditions":[{"status":"ERROR","metricKey":"bugs","comparator":"GT","errorThreshold":"0","actualValue":"4"}]}}`
	ts := newToolServer(t)
	saved, savedSums := sonarDotnetDownloads, sonarDotnetSHA256
	sonarDotnetDownloads = ts.URL
	zip := zipOf(t, "SonarScanner.MSBuild.dll", "dll")
	sum := sha256.Sum256(zip)
	sonarDotnetSHA256 = map[string]string{"9.9.9.2": hex.EncodeToString(sum[:]), "9.9.9.3": strings.Repeat("0", 64)}
	t.Cleanup(func() { sonarDotnetDownloads, sonarDotnetSHA256 = saved, savedSums })
	for _, v := range []string{"9.9.9.1", "9.9.9.2", "9.9.9.3"} {
		ts.put("/"+v+"/sonar-scanner-"+v+"-net.zip", zip)
	}
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, sonarMessage(sq.URL, nil,
		workStep("true"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sqp", "projectKey": "acme_orders", "projectName": "Orders",
			"msBuildVersion": "9.9.9.1"}),
		installStep("CodeQualityAnalyze", map[string]string{"jdkversion": "JAVA_HOME"}),
		installStep("CodeQualityPublish", map[string]string{}),
		fakeStep(map[string]string{"env": "CODEQUALITY_QUALITYGATESTATUS"}),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sqp", "projectKey": "k", "msBuildVersion": "9.9.9.2"}),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sqp", "projectKey": "k", "msBuildVersion": "9.9.9.3"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.SucceededWithIssues, protocol.Succeeded,
		protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	dll := func(v string) string {
		return filepath.Join(work, "_tool", "sonar-scanner-dotnet", v, "any", "SonarScanner.MSBuild.dll")
	}
	wantCall(t, toolCalls(t, f, 2)[0], wd, dll("9.9.9.1"), "begin", "/k:acme_orders", "/n:Orders", "/v:1.0")
	wantCall(t, toolCalls(t, f, 3)[0], wd, dll("9.9.9.1"), "end")
	wantCall(t, toolCalls(t, f, 6)[0], wd, dll("9.9.9.2"), "begin", "/k:k", "/v:1.0")
	for _, seq := range []int{2, 3} {
		params := lineWith(t, f, seq, "params=")
		if !strings.Contains(params, `"sonar.login":"ci"`) || !strings.Contains(params, `"sonar.password":"***"`) ||
			strings.Contains(params, "sonar.projectKey") || lineWith(t, f, seq, "token=") != "" {
			t.Errorf("step %d lines %q", seq, f.stepOutput(t, seq))
		}
	}
	if !issueWith(f, 2, "9.9.9.1 is not the bundled") || issueWith(f, 6, "not the bundled") || !issueWith(f, 7, "checksum") {
		t.Errorf("issues %v / %v / %v", f.record(2).Issues, f.record(6).Issues, f.record(7).Issues)
	}
	if !issueWith(f, 4, "the quality gate of acme_orders failed") || !hasLine(t, f, 4, "ERROR bugs: 4, error when GT 0") ||
		envLine(t, f, 5, "CODEQUALITY_QUALITYGATESTATUS") != "ERROR" || sq.badAuth != 0 {
		t.Errorf("publish %q %v, bad auth %d", f.stepOutput(t, 4), f.record(4).Issues, sq.badAuth)
	}
}

// TestCodeQualityErrors: the later steps need a Prepare step; a refused or wrong credential and a
// wrong connection kind fail Prepare; scannerMode other gives the later steps the settings, leaves
// Analyze nothing to run, and Publish fails when processing outlasts pollingTimeoutSec.
func TestCodeQualityErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake step runs sh")
	}
	newFakeTask(t)
	shortPoll(t)
	sq := newFakeSonar(t, basic("sq-tok:"))
	sq.tasks["T3"] = []string{"PENDING"}
	sq.tasks["T4"] = []string{"FAILED"}
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), sonarMessage(sq.URL, nil,
		installStep("CodeQualityAnalyze", map[string]string{}),
		installStep("CodeQualityPublish", map[string]string{}, "condition", "always()"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sqp", "scannerMode": "other"}, "condition", "always()"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "reg", "scannerMode": "other"}, "condition", "always()"),
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sq", "scannerMode": "other"}, "condition", "always()"),
		fakeStep(map[string]string{"env": "SONARQUBE_SCANNER_PARAMS SONAR_TOKEN"}, "condition", "always()"),
		installStep("CodeQualityAnalyze", map[string]string{}, "condition", "always()"),
		installStep("CodeQualityPublish", map[string]string{}, "condition", "always()"),
		fakeStep(map[string]string{"sh": metaFile + `; printf 'projectKey=p\nceTaskId=T3\n' > "$f"`}, "condition", "always()"),
		installStep("CodeQualityPublish", map[string]string{"pollingTimeoutSec": "1"}, "condition", "always()"),
		fakeStep(map[string]string{"sh": metaFile + `; printf 'projectKey=p\nceTaskId=T4\n' > "$f"`}, "condition", "always()"),
		installStep("CodeQualityPublish", map[string]string{"pollingTimeoutSec": "x"}, "condition", "always()"),
		installStep("CodeQualityPublish", map[string]string{}, "condition", "always()"),
	))
	F, S := protocol.Failed, protocol.Succeeded
	wantResults(t, f, F, F, F, F, S, S, F, F, S, F, S, F, F)
	for seq, want := range map[int]string{1: "needs a CodeQualityPrepare@1 step", 2: "needs a CodeQualityPrepare@1 step",
		3: "refused the credentials of connection 'sqp'", 4: "generic connection 'reg'", 7: "scannerMode other", 8: "no analysis of this job wrote a report-task.txt",
		10: "within pollingTimeoutSec 1 seconds", 12: "pollingTimeoutSec is \"x\"", 13: "ended FAILED: boom"} {
		if !issueWith(f, seq, want) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, want)
		}
	}
	if p := lineWith(t, f, 6, "SONARQUBE_SCANNER_PARAMS="); !strings.Contains(p, `"sonar.host.url":"`+sq.URL+`"`) ||
		!strings.Contains(p, `"sonar.token":"***"`) || lineWith(t, f, 6, "SONAR_TOKEN=") != "***" {
		t.Errorf("job env %q", f.stepOutput(t, 6))
	}
	if sq.badAuth != 1 {
		t.Errorf("%d requests with other credentials, want the refused one", sq.badAuth)
	}
	sq.invalid = true
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), sonarMessage(sq.URL, nil, installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sq", "scannerMode": "other"})))
	wantResults(t, f, F)
	if !issueWith(f, 1, "refused the credentials of connection 'sq'") {
		t.Errorf("issues %v", f.record(1).Issues)
	}
}

// TestCodeQualityRedirectAndMasks: a redirect of the web API from https to http, on another
// host, drops the credentials; the Basic auth value and the JSON-escaped token in
// SONARQUBE_SCANNER_PARAMS are masked.
func TestCodeQualityRedirectAndMasks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake step runs sh")
	}
	newFakeTask(t)
	const tok = `sq<tok>"9`
	var mu sync.Mutex
	var plainAuth []string
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		plainAuth = append(plainAuth, r.Header.Get("Authorization"))
		mu.Unlock()
		io.WriteString(w, `{"valid":true}`)
	}))
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != basic(tok+":") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(secure.Close)
	old := gitHostClient.Transport
	gitHostClient.Transport = secure.Client().Transport
	t.Cleanup(func() { gitHostClient.Transport = old })
	header := base64.StdEncoding.EncodeToString([]byte(tok + ":"))
	m := sonarMessage(secure.URL, nil,
		installStep("CodeQualityPrepare", map[string]string{"SonarQube": "sqx", "scannerMode": "other"}),
		fakeStep(map[string]string{"env": "SONARQUBE_SCANNER_PARAMS"}),
		fakeStep(map[string]string{"sh": "echo header " + header}),
	)
	m["connections"].(map[string]protocol.Connection)["sqx"] = protocol.Connection{Kind: "generic", URL: secure.URL, Auth: protocol.ConnectionAuth{Token: tok}}
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), m)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	mu.Lock()
	if len(plainAuth) != 1 || plainAuth[0] != "" {
		t.Errorf("the http host got Authorization %q, want none", plainAuth)
	}
	mu.Unlock()
	if p := lineWith(t, f, 2, "SONARQUBE_SCANNER_PARAMS="); strings.Contains(p, `\u003ctok`) || !strings.Contains(p, `"sonar.token":"***"`) {
		t.Errorf("job env %q shows the JSON-escaped token", p)
	}
	if !hasLine(t, f, 3, "header ***") || hasLine(t, f, 3, header) {
		t.Errorf("Basic auth value not masked: %q", f.stepOutput(t, 3))
	}
}
