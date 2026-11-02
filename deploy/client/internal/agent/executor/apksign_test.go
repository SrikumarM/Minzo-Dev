// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func apkStep(inputs map[string]string, kv ...any) map[string]any {
	return installStep("ApkSign", inputs, kv...)
}

// keystoreArg is the path after --ks on a recorded command line.
func keystoreArg(t *testing.T, line string) string {
	t.Helper()
	argv := strings.Fields(line)
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "--ks" {
			return argv[i+1]
		}
	}
	t.Fatalf("no --ks in %q", line)
	return ""
}

// TestApkSign: each matched APK is aligned by zipalign into <apk>.aligned, which replaces it, and
// then signed by apksigner with the keystore from the secure file library; the passwords reach
// apksigner only as environment variables named by env:, are masked in the log, and the keystore
// file is gone after the step, also after a failed one. No match, a failing apksigner and a
// missing secure file fail the step.
func TestApkSign(t *testing.T) {
	newFakeTask(t)
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	aligns := recTool(t, "zipalign", ":", `cp "$4" "$5" && echo aligned >> "$5"`)
	signs := recTool(t, "apksigner", `echo "ks=$APKSIGN_KS_PASS"; echo "key=$APKSIGN_KEY_PASS"; p=; for a; do [ "$p" = --ks ] && cat "$a"; p=$a; done`,
		`echo "signer saw $APKSIGN_KS_PASS"; case "$*" in *bad.apk) exit 3;; esac`)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"release.keystore": []byte("keystore-bytes")}
	work := t.TempDir()
	runInWork(t, f, work, fakeMessage(
		workStep("mkdir -p app/build && echo one > app/build/a.apk && echo two > app/b.apk && echo bad > app/bad.apk"),
		apkStep(map[string]string{"apkFiles": "app/b*/*.apk\napp/b.apk", "apksignerKeystoreFile": "release.keystore",
			"apksignerKeystorePassword": "ks-Secret1", "apksignerKeystoreAlias": "rel", "apksignerKeyPassword": "key-Secret2"}),
		fakeStep(map[string]string{"sh": "cat app/b.apk"}),
		apkStep(map[string]string{"apkFiles": "app/b.apk", "zipalign": "false", "apksignerKeystoreFile": "release.keystore",
			"apksignerArguments": "--v4-signing-enabled false"}),
		apkStep(map[string]string{"apkFiles": "nothing/*.apk", "apksignerKeystoreFile": "release.keystore"}, "condition", "always()"),
		apkStep(map[string]string{"apkFiles": "app/bad.apk", "zipalign": "false", "apksignerKeystoreFile": "release.keystore",
			"apksignerKeystorePassword": "ks-Secret1"}, "condition", "always()"),
		apkStep(map[string]string{"apkFiles": "app/b.apk", "apksignerKeystoreFile": "missing.keystore"}, "condition", "always()"),
		apkStep(map[string]string{"apkFiles": "app/b.apk", "apksign": "false"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed,
		protocol.Failed, protocol.Succeeded)
	src := envLine(t, f, 1, "BUILD_SOURCESDIRECTORY")
	b, ba := filepath.Join(src, "app", "b.apk"), filepath.Join(src, "app", "build", "a.apk")

	alignCalls := feedCalls(t, aligns)
	// A zipalign from the PATH has no known release, so it gets -p, which every release takes.
	if len(alignCalls) != 3 || alignCalls[0][0] != "-p -f 4 "+b+" "+b+".aligned" || alignCalls[1][0] != "-p -f 4 "+ba+" "+ba+".aligned" ||
		alignCalls[2][0] != "-p -f 4 "+b+" "+b+".aligned" {
		t.Fatalf("zipalign calls %q", alignCalls)
	}
	wantLines(t, "aligned b.apk", f.stepOutput(t, 3), "two", "aligned")
	gone(t, b+".aligned")

	signCalls := feedCalls(t, signs)
	if len(signCalls) != 4 {
		t.Fatalf("apksigner calls %q", signCalls)
	}
	ks := keystoreArg(t, signCalls[0][0])
	if !strings.HasPrefix(ks, filepath.Join(work, "_temp", "keystore-")) {
		t.Errorf("keystore %s, want a file of its own in Agent.TempDirectory", ks)
	}
	if want := "sign --ks " + ks + " --ks-pass env:APKSIGN_KS_PASS --ks-key-alias rel --key-pass env:APKSIGN_KEY_PASS --verbose " + b; signCalls[0][0] != want {
		t.Errorf("apksigner %q, want %q", signCalls[0][0], want)
	}
	if !strings.HasSuffix(signCalls[1][0], " --verbose "+ba) {
		t.Errorf("second apksigner %q", signCalls[1][0])
	}
	wantLines(t, "apksigner env", signCalls[0], "ks=ks-Secret1", "key=key-Secret2", "keystore-bytes")
	ks2 := keystoreArg(t, signCalls[2][0])
	if want := "sign --ks " + ks2 + " --ks-pass env:APKSIGN_KS_PASS --v4-signing-enabled false " + b; signCalls[2][0] != want {
		t.Errorf("apksigner without alias and key password %q, want %q", signCalls[2][0], want)
	}
	wantLines(t, "apksigner env without passwords", signCalls[2], "ks=", "key=")
	noSecretArgs(t, signCalls, "ks-Secret1", "key-Secret2")
	if hasLine(t, f, 2, "ks-Secret1") || !hasLine(t, f, 2, "signer saw ***") {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	gone(t, ks)
	gone(t, ks2)
	gone(t, keystoreArg(t, signCalls[3][0])) // the failed signing deletes it too
	for seq, text := range map[int]string{5: "no file matches the input apkFiles", 6: "the process exited with code 3", 7: "missing.keystore"} {
		if !issueWith(f, seq, text) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, text)
		}
	}
}

// TestApkSignSdk: without the file inputs, the tools come from the build-tools folder of the SDK
// in ANDROID_HOME, latest being the newest release, not a preview; a version input picks its own
// folder and one that is not there fails the step; a file input wins over the SDK.
func TestApkSignSdk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	newFakeTask(t)
	sdk := t.TempDir()
	for _, v := range []string{"30.0.3", "34.0.0", "35.0.0-rc1"} {
		dir := filepath.Join(sdk, "build-tools", v)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTool(t, dir, "zipalign", `echo "zipalign from `+v+`: $*"; for a; do from=$to; to=$a; done; cp "$from" "$to"`, 0o755)
		writeTool(t, dir, "apksigner", `echo "apksigner from `+v+`"`, 0o755)
	}
	own := writeTool(t, t.TempDir(), "my-apksigner", `echo "my apksigner"`, 0o755)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("ANDROID_HOME", sdk)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"release.keystore": []byte("keystore-bytes")}
	sign := func(in map[string]string, kv ...any) map[string]any {
		in["apkFiles"], in["apksignerKeystoreFile"] = "a.apk", "release.keystore"
		return apkStep(in, kv...)
	}
	runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("echo one > a.apk"),
		sign(map[string]string{}),
		sign(map[string]string{"zipalign": "false", "apksignerVersion": "30.0.3"}),
		sign(map[string]string{"zipalign": "false", "apksignerVersion": "99.0.0"}),
		sign(map[string]string{"zipalign": "false", "apksignerFile": own}, "condition", "always()"),
		sign(map[string]string{"apksign": "false", "zipalignVersion": "35.0.0-rc1"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, "zipalign from 34.0.0: -p -f 4 ") || !hasLine(t, f, 2, "apksigner from 34.0.0") {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	if !hasLine(t, f, 6, "zipalign from 35.0.0-rc1: -P 16 -f 4 ") {
		t.Errorf("step 6 output %q, want 16 KB page alignment from build-tools 35", f.stepOutput(t, 6))
	}
	if !hasLine(t, f, 3, "apksigner from 30.0.3") || !hasLine(t, f, 5, "my apksigner") {
		t.Errorf("step 3 output %q, step 5 output %q", f.stepOutput(t, 3), f.stepOutput(t, 5))
	}
	if !issueWith(f, 4, "apksigner of build-tools 99.0.0 is not in "+filepath.Join(sdk, "build-tools")) {
		t.Errorf("issues %v", f.record(4).Issues)
	}
}

// TestPageAlign: build-tools 35 and later align native libraries to 16 KB pages with -P 16;
// older or unknown releases get -p.
func TestPageAlign(t *testing.T) {
	for release, want := range map[string]string{"35.0.0": "-P 16", "36.1.0": "-P 16", "35.0.0-rc1": "-P 16",
		"34.0.0": "-p", "30.0.3": "-p", "": "-p", "x": "-p"} {
		if got := strings.Join(pageAlign(release), " "); got != want {
			t.Errorf("pageAlign(%q) = %q, want %q", release, got, want)
		}
	}
}
