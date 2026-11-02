// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// Batch T3-5: ImageSign@1.

func exeFile(name, body string) tarEntry {
	return tarEntry{name: name, typ: tar.TypeReg, mode: 0o755, body: body}
}

func notationServer(t *testing.T) *toolServer {
	ts := newToolServer(t)
	savedRel, savedDl := notationReleases, notationDownloads
	notationReleases, notationDownloads = ts.URL+"/releases", ts.URL+"/download"
	t.Cleanup(func() { notationReleases, notationDownloads = savedRel, savedDl })
	return ts
}

// putNotation publishes release version with its checksums file; sum replaces the archive's
// checksum when it is set.
func putNotation(t *testing.T, ts *toolServer, version, sum string) string {
	name := "notation_" + version + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	archive := tarGz(t, exeFile("notation", "#!/bin/sh\necho notation "+version+"\n"), file("LICENSE", "l"))
	path := "/download/v" + version + "/" + name
	ts.put(path, archive)
	if sum == "" {
		sum = sha256Hex(archive)
	}
	ts.put("/download/v"+version+"/notation_"+version+"_checksums.txt",
		[]byte(strings.Repeat("0", 64)+"  notation_"+version+"_windows_amd64.zip\n"+sum+"  "+name+"\n"))
	return path
}

func TestImageSignInstall(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	ts := notationServer(t)
	ts.putJSON(t, "/releases", []map[string]any{
		{"tag_name": "v1.4.0-rc.1", "prerelease": true},
		{"tag_name": "v1.3.2"}, {"tag_name": "v1.3.1"}, {"tag_name": "v1.2.0"}, {"tag_name": "v2.0.0", "draft": true},
	})
	p132 := putNotation(t, ts, "1.3.2", "")
	putNotation(t, ts, "1.2.0", "")
	work := t.TempDir()
	dir := filepath.Join(work, "_tool", "notation", "1.3.2", toolArch())
	// The default 1.3.2 is used as it is; 1.3 and 1 fit the cached 1.3.2 without reading the
	// release list.
	for _, in := range []map[string]string{{}, {"command": "install", "version": "1.3"}, {"version": "v1"}} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("ImageSign", in), fakeStep(map[string]string{"sh": "notation", "env": "PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := firstOnPath(t, f, 2); got != dir || !hasLine(t, f, 2, "notation 1.3.2") {
			t.Fatalf("%v: PATH starts with %s, lines %q", in, got, f.stepOutput(t, 2))
		}
	}
	if ts.count(p132) != 1 || ts.count("/releases") != 0 {
		t.Fatalf("%d downloads, %d release list reads", ts.count(p132), ts.count("/releases"))
	}
	// No cached release fits 1.2, so the release list is read.
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("ImageSign", map[string]string{"version": "1.2"}), fakeStep(map[string]string{"env": "PATH"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if ts.count("/releases") != 1 {
		t.Fatalf("%d release list reads for 1.2, want 1", ts.count("/releases"))
	}
	if got := firstOnPath(t, f, 2); got != filepath.Join(work, "_tool", "notation", "1.2.0", toolArch()) || !hasLine(t, f, 1, "matches its published sha256") {
		t.Fatalf("1.2: PATH %s, lines %q", got, f.stepOutput(t, 1))
	}

	// A checksum that does not match, a version no release fits, and a version that is not one fail.
	putNotation(t, ts, "1.3.1", strings.Repeat("1", 64))
	for _, in := range []map[string]string{{"version": "1.3.1"}, {"version": "1.9"}, {"version": "../x"}} {
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(installStep("ImageSign", in)))
		wantResults(t, f, protocol.Failed)
	}
	if _, err := os.Stat(filepath.Join(work, "_tool", "notation", "1.3.1", toolArch())); !os.IsNotExist(err) {
		t.Fatal("a failed install left its folder")
	}
}

func TestImageSignInstallCustom(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	archive := tarGz(t, exeFile("build/notation", "#!/bin/sh\necho custom notation\n"))
	inner := newToolServer(t)
	inner.put("/b/notation.tar.gz", archive)
	srv := httptest.NewTLSServer(inner.Config.Handler)
	t.Cleanup(srv.Close)
	saved := toolClient
	toolClient = srv.Client()
	t.Cleanup(func() { toolClient = saved })
	work := t.TempDir()
	sum := sha256Hex(archive)
	in := map[string]string{"isCustomVersion": "true", "url": srv.URL + "/b/notation.tar.gz", "checksum": strings.ToUpper(sum)}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("ImageSign", in), fakeStep(map[string]string{"sh": "notation"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, "custom notation") || !hasLine(t, f, 1, "matches the input checksum") {
		t.Fatalf("lines %q / %q", f.stepOutput(t, 1), f.stepOutput(t, 2))
	}
	if _, err := os.Stat(filepath.Join(work, "_tool", "notation", "custom-"+sum, toolArch()+".complete")); err != nil {
		t.Fatal(err)
	}
	// A checksum that does not match, one that is not a sha256, and a URL that is not https fail.
	for _, bad := range []map[string]string{
		{"isCustomVersion": "true", "url": in["url"], "checksum": strings.Repeat("2", 64)},
		{"isCustomVersion": "true", "url": in["url"], "checksum": "abc"},
		{"isCustomVersion": "true", "url": strings.Replace(in["url"], "https", "http", 1), "checksum": sum},
	} {
		f := &fakeReports{}
		runInWork(t, f, t.TempDir(), fakeMessage(installStep("ImageSign", bad)))
		wantResults(t, f, protocol.Failed)
	}
}

// fakeNotation prints its arguments, the variables it reads and the configuration folder it
// sees, and fails for a reference holding "bad".
const fakeNotation = `echo "XDG_CONFIG_HOME=$XDG_CONFIG_HOME"; echo "DOCKER_CONFIG=$DOCKER_CONFIG"; echo "NOTATION_EXPERIMENTAL=$NOTATION_EXPERIMENTAL"
c="$XDG_CONFIG_HOME/notation"
echo "oci: $(cat "$c/trustpolicy.oci.json")"; echo "old: $(cat "$c/trustpolicy.json")"
echo "store: $(cd "$c/truststore" && find . -type f | sort | tr '\n' ' ')"
case "$*" in *bad*) exit 3;; esac`

func TestImageSignVerify(t *testing.T) {
	linuxOnly(t)
	newFakeTask(t)
	fakeTools(t, map[string]string{"notation": fakeNotation})
	repo := workStep(`mkdir -p signing/ts/x509/ca/acme signing/ts/x509/tsa/stamp && echo c > signing/ts/x509/ca/acme/root.crt &&
echo t > signing/ts/x509/tsa/stamp/tsa.crt && echo '{"version":"1.0","trustPolicies":[]}' > signing/policy.json && mkdir -p flat`)
	in := map[string]string{"command": "verify", "artifactRefs": " reg.internal/a@sha256:1 , reg.internal/b@sha256:2,",
		"trustPolicy": "signing/policy.json", "trustStore": "signing/ts", "signatureFormat": "jws"}
	// As ContainerImage@1 login sets it in the job's env; a variable never maps onto a DOCKER_ name.
	msg := fakeMessage(repo, installStep("ImageSign", in, "env", map[string]string{"DOCKER_CONFIG": "/job/docker"}))
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	calls := toolCalls(t, f, 2)
	src := envLine(t, f, 1, "BUILD_SOURCESDIRECTORY")
	if len(calls) != 2 {
		t.Fatalf("calls %+v", calls)
	}
	wantCall(t, calls[0], src, "verify", "reg.internal/a@sha256:1")
	wantCall(t, calls[1], src, "verify", "reg.internal/b@sha256:2")
	policy := `{"version":"1.0","trustPolicies":[]}`
	if hasLine(t, f, 2, "NOTATION_EXPERIMENTAL=1") {
		t.Fatal("the experimental flag is on without allowReferrersAPI")
	}
	for _, want := range []string{"DOCKER_CONFIG=/job/docker", "oci: " + policy, "old: " + policy,
		"store: ./x509/ca/acme/root.crt ./x509/tsa/stamp/tsa.crt "} {
		if !hasLine(t, f, 2, want) {
			t.Fatalf("no line %q in %q", want, f.stepOutput(t, 2))
		}
	}
	// The configuration folder is the step's own and is gone when the step ends.
	home := envLine(t, f, 2, "XDG_CONFIG_HOME")
	if home == "" || home == os.Getenv("XDG_CONFIG_HOME") {
		t.Fatalf("XDG_CONFIG_HOME %q", home)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("the notation configuration %s is left: %v", home, err)
	}

	// allowReferrersAPI turns on the experimental flag; a failed reference fails the step after
	// the others ran.
	in2 := map[string]string{"command": "verify", "artifactRefs": "r/bad@sha256:1,r/ok@sha256:2", "allowReferrersAPI": "true",
		"trustPolicy": "signing/policy.json", "trustStore": "signing/ts"}
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(repo, installStep("ImageSign", in2)))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	calls = toolCalls(t, f, 2)
	if len(calls) != 2 || !hasLine(t, f, 2, "NOTATION_EXPERIMENTAL=1") {
		t.Fatalf("calls %+v, lines %q", calls, f.stepOutput(t, 2))
	}
	wantCall(t, calls[0], calls[0].cwd, "verify", "--allow-referrers-api", "r/bad@sha256:1")

	for _, tc := range []struct {
		in   map[string]string
		want string
	}{
		{map[string]string{"command": "verify", "trustPolicy": "signing/policy.json", "trustStore": "signing/ts"}, "artifactRefs is required: the agent does not track image pushes"},
		{map[string]string{"command": "verify", "artifactRefs": "-x", "trustPolicy": "signing/policy.json", "trustStore": "signing/ts"}, "not an image reference"},
		{map[string]string{"command": "verify", "artifactRefs": "r@sha256:1", "trustPolicy": "signing/policy.json", "trustStore": "flat"}, "holds no x509 folder"},
		{map[string]string{"command": "verify", "artifactRefs": "r@sha256:1", "trustPolicy": "signing/ts", "trustStore": "signing/ts"}, "trust policy cannot be read"},
		{map[string]string{"command": "sign", "artifactRefs": "r@sha256:1", "keyid": "k"}, "command sign is not supported"},
	} {
		f := &fakeReports{}
		runInWork(t, f, t.TempDir(), fakeMessage(repo, installStep("ImageSign", tc.in)))
		wantResults(t, f, protocol.Succeeded, protocol.Failed)
		if !issueWith(f, 2, tc.want) {
			t.Errorf("%v: issues %q", tc.in, issueTexts(f.record(2).Issues))
		}
	}

	t.Setenv("PATH", "/usr/bin:/bin")
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(repo, installStep("ImageSign", in)))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "notation is not on the agent's PATH: run ImageSign@1 with command: install") {
		t.Fatalf("issues %q", issueTexts(f.record(2).Issues))
	}
}

// TestNotationOSError: macOS is refused, as notation ignores XDG_CONFIG_HOME there; Linux and
// Windows pass. On a macOS agent the step fails with that message.
func TestNotationOSError(t *testing.T) {
	if err := notationOSError("darwin"); err == nil || !strings.Contains(err.Error(), "Linux and Windows agents only") {
		t.Errorf("darwin: %v", err)
	}
	for _, goos := range []string{"linux", "windows"} {
		if err := notationOSError(goos); err != nil {
			t.Errorf("%s: %v", goos, err)
		}
	}
	if runtime.GOOS != "darwin" {
		t.Skip("the step run needs a macOS agent")
	}
	newFakeTask(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("ImageSign", map[string]string{"command": "verify"})))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "Linux and Windows agents only") {
		t.Errorf("issues %v", f.record(1).Issues)
	}
}
