// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// toolServer serves files by path and counts the requests for each.
type toolServer struct {
	*httptest.Server
	files map[string][]byte
	hits  map[string]*atomic.Int32
	auth  string // when set, every request must carry this Authorization header
}

func newToolServer(t *testing.T) *toolServer {
	t.Helper()
	ts := &toolServer{files: map[string][]byte{}, hits: map[string]*atomic.Int32{}}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ts.auth != "" && r.Header.Get("Authorization") != ts.auth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, ok := ts.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		ts.hits[r.URL.Path].Add(1)
		w.Write(b)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *toolServer) put(path string, b []byte) {
	ts.files[path] = b
	ts.hits[path] = &atomic.Int32{}
}

func (ts *toolServer) putJSON(t *testing.T, path string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	ts.put(path, b)
}

func (ts *toolServer) count(path string) int32 { return ts.hits[path].Load() }

func installStep(name string, inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": name, "version": "1.0.0"}}, kv...)...)
}

// envLine is the value the Fake@1 step seq printed for name.
func envLine(t *testing.T, f *fakeReports, seq int, name string) string {
	t.Helper()
	for _, l := range f.stepOutput(t, seq) {
		if v, ok := strings.CutPrefix(l, name+"="); ok {
			return v
		}
	}
	t.Fatalf("step %d printed no %s: %q", seq, name, f.stepOutput(t, seq))
	return ""
}

// firstOnPath is the first folder of the PATH step seq printed.
func firstOnPath(t *testing.T, f *fakeReports, seq int) string {
	return strings.Split(envLine(t, f, seq, "PATH"), string(os.PathListSeparator))[0]
}

func toolArchive(t *testing.T, kv ...string) ([]byte, string) {
	if runtime.GOOS == "windows" {
		return zipOf(t, kv...), ".zip"
	}
	var es []tarEntry
	for i := 0; i+1 < len(kv); i += 2 {
		es = append(es, file(kv[i], kv[i+1]))
	}
	return tarGz(t, es...), ".tar.gz"
}

func TestInstallGo(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	archive, ext := toolArchive(t, "go/bin/go", "go", "go/VERSION", "go1.23.4")
	path := "/go1.23.4." + runtime.GOOS + "-" + runtime.GOARCH + ext
	ts.put(path, archive)
	sum := sha256.Sum256(archive)
	ts.put(path+".sha256", []byte(hex.EncodeToString(sum[:])+"\n"))
	work := t.TempDir()
	root := filepath.Join(work, "_tool", "go", "1.23.4", toolArch(), "go")
	for range 2 {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(
			installStep("InstallGo", map[string]string{"version": "1.23.4", "goDownloadUrl": ts.URL + "/", "goPath": "/gp"}),
			fakeStep(map[string]string{"env": "GOROOT GOPATH GOBIN PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := envLine(t, f, 2, "GOROOT"); got != root {
			t.Fatalf("GOROOT %s, want %s", got, root)
		}
		if envLine(t, f, 2, "GOPATH") != "/gp" || firstOnPath(t, f, 2) != filepath.Join(root, "bin") {
			t.Fatalf("lines %q", f.stepOutput(t, 2))
		}
	}
	if n := ts.count(path); n != 1 {
		t.Fatalf("%d downloads, want 1: the second job reads the cache", n)
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallGo", map[string]string{"version": "1.99.0", "goDownloadUrl": ts.URL})))
	wantResults(t, f, protocol.Failed)
	if _, err := os.Stat(filepath.Join(work, "_tool", "go", "1.99.0", toolArch())); !os.IsNotExist(err) {
		t.Fatalf("a failed install left its folder: %v", err)
	}
	if n := ts.count(path); n != 1 {
		t.Fatalf("%d downloads: a 404 is not tried again", n)
	}
	// A published checksum that does not match fails the install; none published is a warning.
	bad := "/go1.21.0." + runtime.GOOS + "-" + runtime.GOARCH + ext
	ts.put(bad, archive)
	ts.put(bad+".sha256", []byte(strings.Repeat("0", 64)))
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallGo", map[string]string{"version": "1.21.0", "goDownloadUrl": ts.URL})))
	wantResults(t, f, protocol.Failed)
	// A site that answers a web page for the checksum path, as go.dev/dl does, publishes no checksum
	// there: the install fails and says so.
	html := "/go1.22.0." + runtime.GOOS + "-" + runtime.GOARCH + ext
	ts.put(html, archive)
	ts.put(html+".sha256", []byte("<!DOCTYPE html>\n<html><body>Downloads</body></html>\n"))
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallGo", map[string]string{"version": "1.22.0", "goDownloadUrl": ts.URL})))
	wantResults(t, f, protocol.Failed)
	if is := issueTexts(f.record(1).Issues); len(is) != 1 || !strings.Contains(is[0], ".sha256 holds no sha256 checksum") {
		t.Fatalf("issues %q", is)
	}
	unsummed := "/go1.20.0." + runtime.GOOS + "-" + runtime.GOARCH + ext
	ts.put(unsummed, archive)
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallGo", map[string]string{"version": "1.20.0", "goDownloadUrl": ts.URL})))
	wantResults(t, f, protocol.Succeeded)
	if is := issueTexts(f.record(1).Issues); len(is) != 1 || !strings.Contains(is[0], "not verified") {
		t.Fatalf("issues %q", is)
	}
}

// A server error is tried again with a growing wait, a body shorter than its Content-Length
// fails the attempt, and the logged URL keeps no query string.
func TestToolDownloadRetries(t *testing.T) {
	newFakeTask(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.RawQuery, ".sha256") {
			http.NotFound(w, r)
			return
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusBadGateway)
		case 2:
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("short"))
		default:
			b, _ := toolArchive(t, "go/bin/go", "go")
			w.Write(b)
		}
	}))
	t.Cleanup(srv.Close)
	saved := toolClient
	toolClient = srv.Client()
	t.Cleanup(func() { toolClient = saved })
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("InstallGo", map[string]string{"version": "1.19.0", "goDownloadUrl": srv.URL + "/dl?sig=secretsig"})))
	wantResults(t, f, protocol.Succeeded)
	log := strings.Join(f.stepLines(t, 1), "\n")
	if calls.Load() < 3 || strings.Contains(log, "secretsig") || !strings.Contains(log, "stopped after 5 bytes") {
		t.Fatalf("%d calls, log:\n%s", calls.Load(), log)
	}
}

func TestToolCacheRefetchesIncompleteFolder(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	archive, ext := toolArchive(t, "go/bin/go", "go")
	path := "/go1.22.9." + runtime.GOOS + "-" + runtime.GOARCH + ext
	ts.put(path, archive)
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "go", "1.22.9", toolArch())
	writeTree(t, dir, map[string]string{"half/written": "x"}) // no marker
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallGo", map[string]string{"version": "1.22.9", "goDownloadUrl": ts.URL})))
	wantResults(t, f, protocol.Succeeded)
	if _, err := os.Stat(filepath.Join(dir, "half")); !os.IsNotExist(err) || ts.count(path) != 1 {
		t.Fatalf("the incomplete folder was not replaced: %v", err)
	}
	if _, err := os.Stat(dir + ".complete"); err != nil {
		t.Fatal(err)
	}
}

func nodeKey() (string, string, string) {
	if runtime.GOOS == "windows" {
		return "win-" + toolArch() + "-zip", "win", ".zip"
	}
	return "linux-" + toolArch(), "linux", ".tar.gz"
}

func TestInstallNode(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	key, osName, _ := nodeKey()
	ts.putJSON(t, "/dist/index.json", []nodeRelease{
		{Version: "v23.1.0", Files: []string{key}},
		{Version: "v22.12.0", Files: []string{"other"}},
		{Version: "v22.11.0", Files: []string{key}},
		{Version: "v20.18.1", Files: []string{key}},
	})
	top := "node-v22.11.0-" + osName + "-" + toolArch()
	archive, ext := toolArchive(t, top+"/bin/node", "node", top+"/node.exe", "node")
	path := "/dist/v22.11.0/" + top + ext
	ts.put(path, archive)
	sum := sha256.Sum256(archive)
	ts.put("/dist/v22.11.0/SHASUMS256.txt", []byte("abc  other.tar.gz\n"+hex.EncodeToString(sum[:])+"  "+top+ext+"\n"))
	work := t.TempDir()
	home := filepath.Join(work, "_tool", "node", "22.11.0", toolArch(), top)
	bin := home
	if runtime.GOOS != "windows" {
		bin = filepath.Join(home, "bin")
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallNode", map[string]string{"version": "22.x", "nodejsMirror": ts.URL + "/dist"}),
		fakeStep(map[string]string{"env": "PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := firstOnPath(t, f, 2); got != bin {
		t.Fatalf("PATH starts with %s, want %s", got, bin)
	}
	// From .nvmrc, served by the cache without reading the index again.
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{".nvmrc": "v22\n"})
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallNode", map[string]string{"versionSource": "fromFile", "versionFilePath": ".nvmrc", "nodejsMirror": ts.URL + "/dist"}),
		fakeStep(map[string]string{"env": "PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if ts.count("/dist/index.json") != 1 || ts.count(path) != 1 || firstOnPath(t, f, 2) != bin {
		t.Fatalf("index %d, archive %d, PATH %s", ts.count("/dist/index.json"), ts.count(path), firstOnPath(t, f, 2))
	}
	for _, in := range []map[string]string{
		{"version": "lts/*"},
		{"version": "21.x", "nodejsMirror": ts.URL + "/dist", "retryCountOnDownloadFails": "0"},
		{"versionSource": "fromFile", "versionFilePath": "missing"},
	} {
		f = &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallNode", in)))
		wantResults(t, f, protocol.Failed)
	}
}

func TestInstallNuGet(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	saved := nugetToolsList
	nugetToolsList = ts.URL + "/tools.json"
	t.Cleanup(func() { nugetToolsList = saved })
	ts.putJSON(t, "/tools.json", map[string]any{"nuget.exe": []map[string]string{
		{"version": "6.13.0-preview.1", "url": ts.URL + "/p/nuget.exe"},
		{"version": "6.12.1", "url": ts.URL + "/v6.12.1/nuget.exe"},
		{"version": "5.11.0", "url": ts.URL + "/v5.11.0/nuget.exe"},
	}})
	ts.put("/v6.12.1/nuget.exe", []byte("MZ6"))
	ts.put("/v5.11.0/nuget.exe", []byte("MZ5"))
	work := t.TempDir()
	for _, c := range []struct{ spec, want string }{{"", "6.12.1"}, {"5.x", "5.11.0"}} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallNuGet", map[string]string{"versionSpec": c.spec}),
			fakeStep(map[string]string{"env": "PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		dir := filepath.Join(work, "_tool", "NuGet", c.want, toolArch())
		if got := firstOnPath(t, f, 2); got != dir {
			t.Fatalf("%q: PATH starts with %s, want %s", c.spec, got, dir)
		}
		if _, err := os.Stat(filepath.Join(dir, "nuget.exe")); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			if b, err := os.ReadFile(filepath.Join(dir, "nuget")); err != nil || !strings.Contains(string(b), "exec mono") {
				t.Fatalf("wrapper %q, %v", b, err)
			}
		}
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallNuGet", map[string]string{"versionSpec": "7.x"})))
	wantResults(t, f, protocol.Failed)
}

func TestInstallJava(t *testing.T) {
	newFakeTask(t)
	work := t.TempDir()
	archive, ext := toolArchive(t, "jdk-21.0.2/bin/java", "java", "jdk-21.0.2/release", "21")
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"tools/jdk" + ext: string(archive)})
	dest := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallJava", map[string]string{"versionSpec": "21", "jdkArchitectureOption": "x64",
			"jdkSourceOption": "LocalDirectory", "jdkFile": "tools/jdk" + ext, "jdkDestinationDirectory": dest}),
		fakeStep(map[string]string{"env": "JAVA_HOME JAVA_HOME_21_X64 PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	home := filepath.Join(dest, "JAVA_HOME_21_X64", "jdk-21.0.2")
	if envLine(t, f, 2, "JAVA_HOME") != home || envLine(t, f, 2, "JAVA_HOME_21_X64") != home || firstOnPath(t, f, 2) != filepath.Join(home, "bin") {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}

	msg := fakeMessage(
		installStep("InstallJava", map[string]string{"versionSpec": "17", "jdkArchitectureOption": "x64", "jdkSourceOption": "PreInstalled"}),
		fakeStep(map[string]string{"env": "JAVA_HOME"}))
	msg["variables"].(map[string]string)["JAVA_HOME_17_X64"] = "/opt/jdk17"
	f = &fakeReports{}
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := envLine(t, f, 2, "JAVA_HOME"); got != "/opt/jdk17" {
		t.Fatalf("JAVA_HOME %s", got)
	}

	for _, in := range []map[string]string{
		{"versionSpec": "11", "jdkArchitectureOption": "x64", "jdkSourceOption": "PreInstalled"},
		{"versionSpec": "21", "jdkArchitectureOption": "x64", "jdkSourceOption": "LocalDirectory", "jdkFile": "missing.zip", "jdkDestinationDirectory": dest},
	} {
		f = &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallJava", in)))
		wantResults(t, f, protocol.Failed)
	}
}

func TestInstallPython(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake setup script is a shell script")
	}
	newFakeTask(t)
	ts := newToolServer(t)
	saved := pythonRegistry
	pythonRegistry = ts.URL + "/manifest.json"
	t.Cleanup(func() { pythonRegistry = saved })
	setup := `set -e
d="$AGENT_TOOLSDIRECTORY/Python/3.12.4/x64"
mkdir -p "$d/bin"
cp python "$d/bin/python"
echo "$LD_LIBRARY_PATH" > "$d/setup-ld-path"
touch "$AGENT_TOOLSDIRECTORY/Python/3.12.4/x64.complete"
`
	ts.put("/py-3.12.4.tar.gz", tarGz(t, file("setup.sh", setup), file("python", "py")))
	type pf = map[string]string
	ts.putJSON(t, "/manifest.json", []map[string]any{
		{"version": "3.13.0-rc.2", "stable": false, "files": []pf{{"arch": "x64", "platform": "linux", "platform_version": "22.04", "download_url": ts.URL + "/rc.tar.gz"}}},
		{"version": "3.12.4", "stable": true, "files": []pf{
			{"arch": "x64", "platform": "linux", "platform_version": "20.04", "download_url": ts.URL + "/old.tar.gz"},
			{"arch": "x64", "platform": "linux", "platform_version": "24.04", "download_url": ts.URL + "/py-3.12.4.tar.gz"},
			{"arch": "x64", "platform": "win32", "download_url": ts.URL + "/win.zip"}}},
	})
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "Python", "3.12.4", "x64")
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallPython", map[string]string{"versionSpec": "3.12"}, "name", "py"),
		fakeStep(map[string]string{"env": "PY_PYTHONLOCATION PATH LD_LIBRARY_PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if envLine(t, f, 2, "PY_PYTHONLOCATION") != dir || firstOnPath(t, f, 2) != filepath.Join(dir, "bin") {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}
	// The registry builds find libpython only through LD_LIBRARY_PATH outside /opt/hostedtoolcache:
	// the setup script and the later steps get the install's lib folder.
	lib := filepath.Join(dir, "lib")
	if got := strings.Split(envLine(t, f, 2, "LD_LIBRARY_PATH"), ":")[0]; got != lib {
		t.Fatalf("LD_LIBRARY_PATH starts with %s, want %s", got, lib)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "setup-ld-path")); !strings.HasPrefix(string(b), lib) {
		t.Fatalf("the setup script ran with LD_LIBRARY_PATH %q", b)
	}
	if osVersion := linuxVersionID(); osVersion != "24.04" && len(f.record(1).Issues) == 0 {
		t.Fatal("no warning that the build is for another OS release")
	}
	// The cache serves the next job, even with downloads off.
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallPython", map[string]string{"versionSpec": "3.x", "disableDownloadFromRegistry": "true", "addToPath": "false"})))
	wantResults(t, f, protocol.Succeeded)
	if ts.count("/manifest.json") != 1 {
		t.Fatal("the registry was read again")
	}
	writeTree(t, filepath.Join(work, "_tool", "PyPy", "3.10.14", "x64"), map[string]string{"bin/pypy3": "pypy"})
	writeTree(t, filepath.Join(work, "_tool", "PyPy", "3.10.14"), map[string]string{"x64.complete": ""})
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallPython", map[string]string{"versionSpec": "pypy3.10", "disableDownloadFromRegistry": "true"}, "name", "py"),
		fakeStep(map[string]string{"env": "PY_PYTHONLOCATION"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := envLine(t, f, 2, "PY_PYTHONLOCATION"); got != filepath.Join(work, "_tool", "PyPy", "3.10.14", "x64") {
		t.Fatalf("pythonLocation %s", got)
	}
	for _, in := range []map[string]string{
		{"versionSpec": "3.11", "disableDownloadFromRegistry": "true"},
		{"versionSpec": "3.13"}, // only a release candidate, and allowUnstable is off
	} {
		f = &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallPython", in)))
		wantResults(t, f, protocol.Failed)
	}
	// macOS: CPython comes only from the tool cache, the registry is not read; PyPy still works.
	pythonOS = "darwin"
	t.Cleanup(func() { pythonOS = runtime.GOOS })
	reads := ts.count("/manifest.json")
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		installStep("InstallPython", map[string]string{"versionSpec": "3.12", "addToPath": "false"}),
		installStep("InstallPython", map[string]string{"versionSpec": "pypy3.10"}),
		installStep("InstallPython", map[string]string{"versionSpec": "3.11"}, "condition", "always()")))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 3, "InstallPython@1 does not download CPython on macOS agents") || ts.count("/manifest.json") != reads {
		t.Errorf("step 3 issues %v, registry reads %d, want %d", f.record(3).Issues, ts.count("/manifest.json"), reads)
	}
}

func dotnetFile(ts *toolServer, name string, body []byte, hash string) map[string]string {
	rid := dotnetRID()
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	if hash == "" {
		sum := sha512.Sum512(body)
		hash = hex.EncodeToString(sum[:])
	}
	path := "/files/" + name + ext
	ts.put(path, body)
	return map[string]string{"name": "dotnet-" + rid + ext, "rid": rid, "url": ts.URL + path, "hash": hash}
}

func TestInstallDotNet(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	saved := dotnetIndex
	dotnetIndex = ts.URL + "/index.json"
	t.Cleanup(func() { dotnetIndex = saved })
	pkg := func(name string) []byte { b, _ := toolArchive(t, name+"/marker", name); return b }
	type m = map[string]any
	sdk := func(v, vs string, hash string) m {
		return m{"version": v, "vs-version": vs, "files": []any{dotnetFile(ts, "sdk-"+v, pkg("sdk/"+v), hash)}}
	}
	ts.putJSON(t, "/index.json", m{"releases-index": []m{
		{"channel-version": "9.0", "releases.json": ts.URL + "/9.0.json"},
		{"channel-version": "8.0", "releases.json": ts.URL + "/8.0.json"},
	}})
	ts.putJSON(t, "/8.0.json", m{"releases": []m{
		{"runtime": m{"version": "8.0.11", "files": []any{dotnetFile(ts, "rt-8.0.11", pkg("shared/8.0.11"), "")}},
			"sdks": []m{sdk("8.0.404", "17.12.0", ""), sdk("8.0.307", "17.10.9", "")}},
		{"runtime": m{"version": "8.0.10"}, "sdks": []m{sdk("8.0.403", "", ""), sdk("8.0.306", "", "")}},
	}})
	ts.putJSON(t, "/9.0.json", m{"releases": []m{
		{"runtime": m{"version": "9.0.0", "files": []any{dotnetFile(ts, "rt-9.0.0", pkg("shared/9.0.0"), "")}},
			"sdks": []m{sdk("9.0.100", "17.12.0", "00"), sdk("9.0.200-preview.1", "", "")}},
	}})
	work := t.TempDir()
	root := filepath.Join(work, "_tool", "dotnet")
	run := func(in map[string]string) *fakeReports {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallDotNet", in), fakeStep(map[string]string{"env": "DOTNET_ROOT DOTNET_MULTILEVEL_LOOKUP PATH"})))
		return f
	}
	f := run(map[string]string{"version": "8.0.x"})
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if envLine(t, f, 2, "DOTNET_ROOT") != root || firstOnPath(t, f, 2) != root || envLine(t, f, 2, "DOTNET_MULTILEVEL_LOOKUP") != "0" {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}
	for _, p := range []string{"sdk/8.0.404/marker", "sdk-8.0.404.complete"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	wantResults(t, run(map[string]string{"version": "8.0.404", "checkForExistingVersion": "true"}), protocol.Succeeded, protocol.Succeeded)
	archive := "/files/sdk-8.0.404.tar.gz"
	if runtime.GOOS == "windows" {
		archive = "/files/sdk-8.0.404.zip"
	}
	if n := ts.count(archive); n != 1 {
		t.Fatalf("%d downloads of 8.0.404, want 1: checkForExistingVersion skips an installed release", n)
	}

	// global.json rolls 8.0.300 forward within its feature band; a runtime comes beside it.
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"global.json": `{"sdk":{"version":"8.0.300"}}`})
	wantResults(t, run(map[string]string{"useGlobalJson": "true"}), protocol.Succeeded, protocol.Succeeded)
	wantResults(t, run(map[string]string{"packageType": "runtime", "version": "9.x"}), protocol.Succeeded, protocol.Succeeded)
	for _, p := range []string{"sdk/8.0.307/marker", "shared/9.0.0/marker", "sdk/8.0.404/marker"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	// vsVersion picks the newest SDK that lists it: 9.0.100, whose published hash is wrong.
	f = run(map[string]string{"vsVersion": "17.12.0"})
	wantResults(t, f, protocol.Failed)
	if is := issueTexts(f.record(1).Issues); len(is) == 0 || !strings.Contains(is[len(is)-1], "checksum") {
		t.Fatalf("issues %q", is)
	}
	if _, err := os.Stat(filepath.Join(root, "sdk-9.0.100.complete")); !os.IsNotExist(err) {
		t.Fatal("a failed install was marked complete")
	}
	for _, in := range []map[string]string{{}, {"version": "7.0.x"}, {"version": "8.0.x", "requestTimeout": "900000"}, {"packageType": "both", "version": "8.0.x"}} {
		wantResults(t, run(in), protocol.Failed)
	}
}

func TestInstallTestPlatform(t *testing.T) {
	newFakeTask(t)
	ts := newToolServer(t)
	saved := nugetOrgFlat
	nugetOrgFlat = ts.URL + "/flat/"
	t.Cleanup(func() { nugetOrgFlat = saved })
	runner := filepath.ToSlash(filepath.Join(testPlatformLocation, "vstest.console.exe"))
	nupkg := zipOf(t, runner, "MZ", "Microsoft.TestPlatform.nuspec", "<package/>")
	ts.putJSON(t, "/flat/microsoft.testplatform/index.json", map[string]any{"versions": []string{"17.10.0", "17.11.1", "17.12.0-preview-1"}})
	ts.put("/flat/microsoft.testplatform/17.11.1/microsoft.testplatform.17.11.1.nupkg", nupkg)
	ts.put("/flat/microsoft.testplatform/17.12.0-preview-1/microsoft.testplatform.17.12.0-preview-1.nupkg", nupkg)
	work := t.TempDir()
	loc := func(v string) string {
		return filepath.Join(work, "_tool", "TestPlatform", v, toolArch(), testPlatformLocation)
	}
	for _, c := range []struct{ sel, want string }{{"latestStable", "17.11.1"}, {"latestPreRelease", "17.12.0-preview-1"}} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallTestPlatform", map[string]string{"versionSelector": c.sel}),
			fakeStep(map[string]string{"env": "TESTPLATFORM_LOCATION"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := envLine(t, f, 2, "TESTPLATFORM_LOCATION"); got != loc(c.want) {
			t.Fatalf("%s: location %s, want %s", c.sel, got, loc(c.want))
		}
	}

	// A private feed, through its service index, with Basic auth; the password stays out of the log.
	feed := newToolServer(t)
	feed.auth = "Basic YnVpbGQ6czNjcmV0" // build:s3cret
	feed.putJSON(t, "/v3/index.json", map[string]any{"resources": []map[string]string{
		{"@id": feed.URL + "/pkgs", "@type": "PackageBaseAddress/3.0.0"}}})
	feed.put("/pkgs/microsoft.testplatform/17.9.0/microsoft.testplatform.17.9.0.nupkg", nupkg)
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallTestPlatform", map[string]string{"packageFeedSelector": "customFeed",
		"customFeed": feed.URL + "/v3/index.json", "versionSelector": "specificVersion", "testPlatformVersion": "17.9.0",
		"username": "build", "password": "s3cret"})))
	wantResults(t, f, protocol.Succeeded)
	if _, err := os.Stat(loc("17.9.0")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.stepLines(t, 1), "\n"), "s3cret") {
		t.Fatal("the feed password reached the log")
	}
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallTestPlatform", map[string]string{"packageFeedSelector": "customFeed",
		"customFeed": feed.URL + "/v3/index.json", "versionSelector": "latestStable", "username": "build", "password": "wrong"})))
	wantResults(t, f, protocol.Failed)

	// A package on a share, its version read from the file name.
	share := filepath.Join(t.TempDir(), "Microsoft.TestPlatform.17.8.0.nupkg")
	if err := os.WriteFile(share, nupkg, 0o644); err != nil {
		t.Fatal(err)
	}
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallTestPlatform", map[string]string{"packageFeedSelector": "netShare", "netShare": share})))
	wantResults(t, f, protocol.Succeeded)
	if _, err := os.Stat(loc("17.8.0")); err != nil {
		t.Fatal(err)
	}
}
