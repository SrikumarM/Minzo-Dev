// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// Batch T3-2, part A: the docker, Helm, kubectl and Ruby installers, ImageBuild and
// ImageStructureTest.

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func linuxOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fakes are Linux archives and shell scripts")
	}
}

func TestSemverSpacedOperator(t *testing.T) {
	vs := []string{"2.3.8", "2.7.8", "3.3.5"}
	for spec, want := range map[string]string{">= 2.4": "3.3.5", ">= 2.4 < 3": "2.7.8", "< 2.4 || >= 3.4": "2.3.8", ">=": ""} {
		if got := newestMatch(spec, vs, false); got != want {
			t.Errorf("%q: %q, want %q", spec, got, want)
		}
	}
}

func TestInstallDocker(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	ts := newToolServer(t)
	saved := dockerDownloads
	dockerDownloads = ts.URL
	t.Cleanup(func() { dockerDownloads = saved })
	march := map[string]string{"x64": "x86_64", "arm64": "aarch64"}[toolArch()]
	path := "/linux/static/stable/" + march + "/docker-27.3.1.tgz"
	ts.put(path, tarGz(t, file("docker/docker", "cli"), file("docker/dockerd", "engine")))
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "docker", "27.3.1", toolArch())
	for range 2 {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallDocker", map[string]string{"dockerVersion": "v27.3.1"}),
			fakeStep(map[string]string{"env": "PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := firstOnPath(t, f, 2); got != dir {
			t.Fatalf("PATH starts with %s, want %s", got, dir)
		}
	}
	if ts.count(path) != 1 {
		t.Fatalf("%d downloads, want 1", ts.count(path))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "docker")); err != nil || string(b) != "cli" {
		t.Fatalf("docker %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dockerd")); !os.IsNotExist(err) {
		t.Fatal("the engine was cached with the client")
	}
	// A checksum a mirror publishes is checked; a wrong one fails.
	bad := "/linux/static/test/" + march + "/docker-28.0.0-rc.1.tgz"
	ts.put(bad, tarGz(t, file("docker/docker", "cli")))
	ts.put(bad+".sha256", []byte(strings.Repeat("0", 64)))
	for _, in := range []map[string]string{
		{"dockerVersion": "28.0.0-rc.1", "releaseType": "test"},
		{"dockerVersion": "26.0.0"},                          // not published
		{"dockerVersion": "../../x"},                         // not a release number
		{"dockerVersion": "27.3.1", "releaseType": "weekly"}, // no such channel
	} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallDocker", in)))
		wantResults(t, f, protocol.Failed)
	}

	// The default, latest, is the newest release the channel's folder lists: here 27.3.1, cached.
	ts.put("/linux/static/stable/"+march+"/", []byte(`<a href="docker-26.1.0.tgz">docker-26.1.0.tgz</a>
<a href="docker-27.3.1.tgz">docker-27.3.1.tgz</a> <a href="docker-28.0.0-rc.1.tgz">x</a> <a href="docker-rootless-extras-29.0.0.tgz">x</a>`))
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallDocker", nil), fakeStep(map[string]string{"env": "PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := firstOnPath(t, f, 2); got != dir || !hasLine(t, f, 1, "The latest release is 27.3.1") || len(f.record(1).Issues) != 0 {
		t.Errorf("latest: PATH %s, %q, issues %q", got, f.stepOutput(t, 1), issueTexts(f.record(1).Issues))
	}
	if ts.count(path) != 1 {
		t.Errorf("%d downloads of 27.3.1, want 1", ts.count(path))
	}

	// A 403 for the checksum, as S3-style hosts answer for a missing file, counts as not
	// published; a release older than 20.10 installs with a warning.
	forbid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sha256") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ts.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(forbid.Close)
	dockerDownloads = forbid.URL
	ts.put("/linux/static/stable/"+march+"/docker-19.03.15.tgz", tarGz(t, file("docker/docker", "old cli")))
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallDocker", map[string]string{"dockerVersion": "19.03.15"})))
	wantResults(t, f, protocol.Succeeded)
	if !issueWith(f, 1, "no checksum is published") || !issueWith(f, 1, "older than 20.10") {
		t.Errorf("19.03.15 issues %q", issueTexts(f.record(1).Issues))
	}
}

func TestInstallHelm(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	ts := newToolServer(t)
	saved := helmDownloads
	helmDownloads = ts.URL
	t.Cleanup(func() { helmDownloads = saved })
	ts.put("/helm-latest-version", []byte("v3.16.2\n"))
	platform := runtime.GOOS + "-" + runtime.GOARCH
	name := "helm-v3.16.2-" + platform + ".tar.gz"
	archive := tarGz(t, file(platform+"/helm", "helm"), file(platform+"/LICENSE", "l"))
	ts.put("/"+name, archive)
	ts.put("/"+name+".sha256sum", []byte(sha256Hex(archive)+"  "+name+"\n"))
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "helm", "3.16.2", toolArch())
	for _, in := range []map[string]string{{}, {"helmVersionToInstall": "3.16.2"}} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallHelm", in), fakeStep(map[string]string{"env": "PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := firstOnPath(t, f, 2); got != dir {
			t.Fatalf("PATH starts with %s, want %s", got, dir)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "helm")); err != nil || ts.count("/"+name) != 1 || ts.count("/helm-latest-version") != 1 {
		t.Fatalf("helm %v, %d downloads, latest read %d times", err, ts.count("/"+name), ts.count("/helm-latest-version"))
	}
	other := "helm-v3.15.0-" + platform + ".tar.gz"
	ts.put("/"+other, archive)
	ts.put("/"+other+".sha256sum", []byte(strings.Repeat("1", 64)+"  "+other+"\n"))
	for _, v := range []string{"3.15.0", "3.14.0", "3.16"} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallHelm", map[string]string{"helmVersionToInstall": v})))
		wantResults(t, f, protocol.Failed)
	}
}

func TestInstallKubectl(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	ts := newToolServer(t)
	saved := kubectlDownloads
	kubectlDownloads = ts.URL + "/release"
	t.Cleanup(func() { kubectlDownloads = saved })
	ts.put("/release/stable.txt", []byte("v1.31.2"))
	bin := []byte("#!/bin/sh\necho kubectl $*\n")
	path := "/release/v1.31.2/bin/" + runtime.GOOS + "/" + runtime.GOARCH + "/kubectl"
	ts.put(path, bin)
	ts.put(path+".sha256", []byte(sha256Hex(bin)))
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallKubectl", nil), fakeStep(map[string]string{"sh": "kubectl version --client"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, "kubectl version --client") || !hasLine(t, f, 1, "matches its published sha256") {
		t.Fatalf("lines %q / %q", f.stepOutput(t, 1), f.stepOutput(t, 2))
	}
	bad := "/release/v1.30.0/bin/" + runtime.GOOS + "/" + runtime.GOARCH + "/kubectl"
	ts.put(bad, bin)
	ts.put(bad+".sha256", []byte(strings.Repeat("2", 64)))
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallKubectl", map[string]string{"kubectlVersion": "1.30.0"})))
	wantResults(t, f, protocol.Failed)
	if _, err := os.Stat(filepath.Join(work, "_tool", "kubectl", "1.30.0", toolArch())); !os.IsNotExist(err) {
		t.Fatal("a failed install left its folder")
	}
}

// rubyTree is a source release whose configure records the prefix and whose make install puts a
// ruby script in it; configure fails for 3.1.6.
func rubyTree(t *testing.T, version string) []byte {
	top := "ruby-" + version + "/"
	return tarGz(t,
		file(top+"configure", "[ "+version+" = 3.1.6 ] && exit 4\necho \"${1#--prefix=}\" > prefix\n"),
		file(top+"Makefile", "all:\n\t@echo compiled\ninstall:\n\tmkdir -p \"$$(cat prefix)/bin\"\n\tprintf '#!/bin/sh\\necho ruby "+version+"\\n' > \"$$(cat prefix)/bin/ruby\"\n\tchmod +x \"$$(cat prefix)/bin/ruby\"\n"))
}

func TestInstallRuby(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	ts := newToolServer(t)
	saved := rubyIndex
	rubyIndex = ts.URL + "/index.txt"
	t.Cleanup(func() { rubyIndex = saved })
	good := rubyTree(t, "3.3.5")
	ts.put("/ruby-3.3.5.tar.gz", good)
	ts.put("/ruby-3.2.6.tar.gz", rubyTree(t, "3.2.6"))
	row := func(v, ext, sum string) string {
		return "ruby-" + v + "\t" + ts.URL + "/ruby-" + v + ext + "\tsha1\t" + sum + "\tsha512\n"
	}
	ts.put("/index.txt", []byte("name\turl\tsha1\tsha256\tsha512\n"+row("3.3.5", ".tar.gz", sha256Hex(good))+row("3.3.5", ".zip", "x")+
		row("3.4.0-preview1", ".tar.gz", "x")+row("3.3.4", ".tar.gz", "x")+row("3.2.6", ".tar.gz", strings.Repeat("3", 64))))
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "Ruby", "3.3.5", toolArch())
	for range 2 {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallRuby", map[string]string{"versionSpec": "3.3"}, "name", "rb"),
			fakeStep(map[string]string{"env": "RB_RUBYLOCATION", "sh": "ruby"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if envLine(t, f, 2, "RB_RUBYLOCATION") != dir || !hasLine(t, f, 2, "ruby 3.3.5") {
			t.Fatalf("lines %q", f.stepOutput(t, 2))
		}
	}
	if ts.count("/index.txt") != 1 || ts.count("/ruby-3.3.5.tar.gz") != 1 {
		t.Fatalf("index read %d times, source %d times", ts.count("/index.txt"), ts.count("/ruby-3.3.5.tar.gz"))
	}
	// The default range takes the newest cached Ruby without reading the index; addToPath false
	// leaves PATH alone.
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("InstallRuby", map[string]string{"addToPath": "false"}),
		fakeStep(map[string]string{"env": "PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if ts.count("/index.txt") != 1 || strings.Contains(envLine(t, f, 2, "PATH"), "Ruby") {
		t.Fatalf("index read %d times, PATH %s", ts.count("/index.txt"), envLine(t, f, 2, "PATH"))
	}
	for _, in := range []map[string]string{
		{"versionSpec": "3.2"},   // wrong checksum
		{"versionSpec": "3.4"},   // only a preview
		{"versionSpec": "3.x y"}, // not a range
	} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("InstallRuby", in)))
		wantResults(t, f, protocol.Failed)
	}
	// A failed build says what a build needs and leaves no folder behind.
	failing := rubyTree(t, "3.1.6")
	ts.put("/ruby-3.1.6.tar.gz", failing)
	ts.put("/index.txt", []byte(row("3.1.6", ".tar.gz", sha256Hex(failing))))
	fails := t.TempDir()
	f = &fakeReports{}
	runInWork(t, f, fails, fakeMessage(installStep("InstallRuby", map[string]string{"versionSpec": "3.1"})))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "needs a C compiler") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
	if _, err := os.Stat(filepath.Join(fails, "_tool", "Ruby", "3.1.6", toolArch())); !os.IsNotExist(err) {
		t.Fatal("a failed build left its folder")
	}
}

func TestImageBuildArgv(t *testing.T) {
	ims := []string{"reg.example/acme/api:1", "reg.example/acme/api:latest"}
	got := imageBuildArgv("/w/s/app/Dockerfile.prod", "/w/s", ims, true, true)
	want := [][]string{{"buildctl", "build", "--frontend", "dockerfile.v0", "--local", "context=/w/s", "--local", "dockerfile=/w/s/app",
		"--opt", "filename=Dockerfile.prod", "--output", `type=image,"name=reg.example/acme/api:1,reg.example/acme/api:latest",push=true`}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("argv %q\nwant %q", got, want)
	}
	if got := imageBuildArgv("/d/Dockerfile", "/d", nil, false, true); len(got[0]) != 10 {
		t.Fatalf("an untagged buildctl build has an output: %q", got)
	}
	got = imageBuildArgv("/d/Dockerfile", "/c", []string{"acme/api:7"}, false, false)
	if want := [][]string{{"docker", "build", "-f", "/d/Dockerfile", "-t", "acme/api:7", "/c"}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("argv %q, want %q", got, want)
	}
}

func TestImageBuild(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	rec := fakeDocker(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"app/Dockerfile": "FROM alpine:3.20\n"})
	f := &fakeReports{}
	runInWork(t, f, work, registryMessage(
		dockerStep("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "reg", "repository": "acme/api", "tags": "1\n\nlatest",
			"Dockerfile": "app/Dockerfile", "buildContext": "app"}),
		dockerStep("ImageBuild", map[string]string{"repository": "acme/api", "tags": "7", "Dockerfile": "app/Dockerfile"}),
		dockerStep("ImageBuild", map[string]string{"Dockerfile": "app/Dockerfile"}),
		always("ImageBuild", map[string]string{"Dockerfile": "missing/Dockerfile"}),
		always("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "reg", "Dockerfile": "app/Dockerfile"}),
		always("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "other", "repository": "a", "Dockerfile": "app/Dockerfile"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed)
	calls := dockerCalls(t, rec)
	var args []string
	for _, c := range calls {
		args = append(args, c[0])
	}
	df, app := filepath.Join(src, "app", "Dockerfile"), filepath.Join(src, "app")
	want := []string{
		"build -f " + df + " -t reg.example/acme/api:1 -t reg.example/acme/api:latest " + app,
		"push reg.example/acme/api:1", "push reg.example/acme/api:latest",
		"build -f " + df + " -t acme/api:7 " + src,
		"build -f " + df + " " + src,
	}
	if !slices.Equal(args, want) {
		t.Fatalf("docker calls %q\nwant %q", args, want)
	}
	if !strings.Contains(calls[1][1], `"reg.example":{"auth":"cHVsbGVyOnJlZ2lzdHJ5LXBhc3M="}`) {
		t.Fatalf("the push saw the config %s", calls[1][1])
	}
	for seq := 1; seq <= 3; seq++ {
		if strings.Contains(strings.Join(f.stepLines(t, seq), "\n"), "registry-pass") {
			t.Fatalf("step %d logged the password", seq)
		}
	}
	if !issueWith(f, 4, "Dockerfile cannot be read") || !issueWith(f, 5, "repository is required") || !issueWith(f, 6, "connection 'other'") {
		t.Fatalf("issues %v / %v / %v", f.record(4).Issues, f.record(5).Issues, f.record(6).Issues)
	}
}

// fakeCST is a container-structure-test that writes a JUnit report with one failed test when
// the image's tag is bad, none when it is empty, and exits 1 on a failure.
const fakeCST = `report=""; image=""
while [ $# -gt 0 ]; do case "$1" in --test-report) report="$2"; shift;; --image) image="$2"; shift;; esac; shift; done
case "$image" in
*:empty) exit 1;;
*:bad) printf '<testsuites><testsuite name="cst"><testcase name="ls" time="0.1"/><testcase name="user"><failure>uid 0</failure></testcase></testsuite></testsuites>' > "$report"; exit 1;;
*) printf '<testsuites><testsuite name="cst"><testcase name="ls" time="0.1"/></testsuite></testsuites>' > "$report";;
esac`

func TestImageStructureTest(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	rec := fakeDocker(t)
	fakeTools(t, map[string]string{"container-structure-test": fakeCST})
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"test/structure.yaml": "schemaVersion: 2.0.0\n"})
	ist := func(tag string, kv ...string) map[string]any {
		in := map[string]string{"dockerRegistryServiceConnection": "reg", "repository": "acme/api", "tag": tag, "configFile": "test/structure.yaml",
			"testRunTitle": "api image"}
		for i := 0; i+1 < len(kv); i += 2 {
			in[kv[i]] = kv[i+1]
		}
		return always("ImageStructureTest", in)
	}
	f := &fakeReports{}
	runInWork(t, f, work, registryMessage(ist("1"), ist("bad", "testRunTitle", ""), ist("bad", "failTaskOnFailedTests", "true"), ist("empty"),
		ist("1", "configFile", "missing.yaml"), ist("1", "repository", "")))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed)
	calls := dockerCalls(t, rec)
	if len(calls) != 4 || calls[0][0] != "pull reg.example/acme/api:1" || !strings.Contains(calls[0][1], `"reg.example":{"auth":`) {
		t.Fatalf("docker calls %q", calls)
	}
	runs := f.testReports()
	if len(runs) != 3 || runs[0].Run.Title != "api image" || runs[0].Run.Passed != 1 || runs[1].Run.Failed != 1 || runs[1].Run.Title != "reg.example/acme/api:bad" {
		t.Fatalf("test runs %+v", runs)
	}
	if !issueWith(f, 3, "1 of 2 structure tests failed") || !issueWith(f, 4, "ran no test") || !issueWith(f, 5, "cannot be read") ||
		!issueWith(f, 6, "are required") {
		t.Fatalf("issues %v / %v / %v / %v", f.record(3).Issues, f.record(4).Issues, f.record(5).Issues, f.record(6).Issues)
	}
}

// Extraction keeps each file's time from the archive, so make does not see a source release's
// generated configure as older than configure.ac (InstallRuby's build).
func TestExtractKeepsTimes(t *testing.T) {
	newFakeTask(t)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, name := range []string{"configure", "configure.ac"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: 1, ModTime: old}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte("x"))
	}
	tw.Close()
	work, out := t.TempDir(), t.TempDir()
	archive := filepath.Join(work, "src.tar")
	if err := os.WriteFile(archive, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("FileExtract", map[string]string{"archiveFilePatterns": archive, "destinationFolder": out})))
	wantResults(t, f, protocol.Succeeded)
	for _, name := range []string{"configure", "configure.ac"} {
		if fi, err := os.Stat(filepath.Join(out, name)); err != nil || !fi.ModTime().Equal(old) {
			t.Fatalf("%s: %v, %v", name, fi.ModTime(), err)
		}
	}

	// A file system that refuses the times still gets the files, with one warning.
	saved := rootChtimes
	rootChtimes = func(*os.Root, string, time.Time, time.Time) error { return errors.New("operation not permitted") }
	t.Cleanup(func() { rootChtimes = saved })
	out = t.TempDir()
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("FileExtract", map[string]string{"archiveFilePatterns": archive, "destinationFolder": out})))
	wantResults(t, f, protocol.Succeeded)
	if n := len(f.record(1).Issues); n != 1 || !issueWith(f, 1, "file times could not be kept") {
		t.Errorf("issues %q", issueTexts(f.record(1).Issues))
	}
	if _, err := os.Stat(filepath.Join(out, "configure.ac")); err != nil {
		t.Error(err)
	}
}
