// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// TestXcodeBuild: xcodebuild gets the workspace (or a project by its extension), scheme,
// configuration, sdk, actions, simulator destinations, signing settings and args, with
// DEVELOPER_DIR from xcodeDeveloperDir or XCODE_<n>_DEVELOPER_DIR; xcpretty formats its output
// and writes the JUnit report that is published as a test run; a failing xcodebuild fails the
// step through the pipe. packageApp archives the scheme and exports it with options read from
// the archived profile (auto) or written from the inputs (specify). No match and an Xcode that
// is not set up fail.
func TestXcodeBuild(t *testing.T) {
	newFakeTask(t)
	onMac(t)
	tmp := t.TempDir()
	junit, profile := filepath.Join(tmp, "junit.xml"), filepath.Join(tmp, "embedded.mobileprovision")
	devDir, dev16 := filepath.Join(tmp, "Xcode.app"), filepath.Join(tmp, "Xcode_16.app")
	os.Mkdir(devDir, 0o755)
	os.Mkdir(dev16, 0o755)
	os.WriteFile(junit, []byte(junitSample), 0o644)
	os.WriteFile(profile, []byte(profileText("Acme App Store", "1b2c3d4e-0000-4000-8000-123456789abc")), 0o644)
	t.Setenv("XCODE_16_DEVELOPER_DIR", dev16)
	t.Setenv("XCODE_9_DEVELOPER_DIR", "")
	xcb := recTool(t, "xcodebuild", `echo "dev=$DEVELOPER_DIR"; p=; for a; do [ "$p" = -exportOptionsPlist ] && cat "$a"; p=$a; done`,
		`echo "xcodebuild line one"
case "$*" in *FailScheme*) echo "** TEST FAILED **"; exit 65;; esac
case " $* " in *" archive "*) a=; p=; for x; do [ "$p" = -archivePath ] && a=$x; p=$x; done
	mkdir -p "$a/Products/Applications/App.app" && cp '`+profile+`' "$a/Products/Applications/App.app/";; esac`)
	pretty := recTool(t, "xcpretty", ":", `o=; p=; for a; do [ "$p" = --output ] && o=$a; p=$a; done
[ -n "$o" ] && cp '`+junit+`' "$o"
while read -r l; do echo "pretty: $l"; done`)
	recTool(t, "security", ":", `[ "$1" = cms ] && cat "$4"`)
	f := newArtifactReports(t)
	work := t.TempDir()
	xc := func(in map[string]string, kv ...any) map[string]any { return installStep("XcodeBuild", in, kv...) }
	runInWork(t, f, work, fakeMessage(
		workStep("mkdir -p App.xcodeproj/project.xcworkspace Other/Lib.xcodeproj"),
		xc(map[string]string{"actions": "clean test", "scheme": "App", "sdk": "iphonesimulator", "configuration": "Debug",
			"destinationPlatformOption": "iOS", "destinationSimulators": "iPhone 16, iPad Air", "publishJUnitResults": "true",
			"testRunTitle": "UI tests", "xcodeVersion": "specifyPath", "xcodeDeveloperDir": devDir, "args": "-quiet"}),
		xc(map[string]string{"actions": "test", "scheme": "FailScheme", "sdk": "$(SDK)"}, "condition", "always()"),
		xc(map[string]string{"xcWorkspacePath": "Other/*.xcodeproj", "scheme": "App", "useXcpretty": "false", "xcodeVersion": "16",
			"signingOption": "manual", "signingIdentity": "Apple Distribution: Acme", "provisioningProfileUuid": "1b2c3d4e",
			"packageApp": "true", "archivePath": "build", "exportPath": "out/ipa"}, "condition", "always()"),
		xc(map[string]string{"scheme": "App", "signingOption": "auto", "teamId": "T1", "packageApp": "true", "exportOptions": "specify",
			"exportMethod": "ad-hoc", "exportTeamId": "T1", "sdk": "iphoneos", "configuration": "Release",
			"destinationPlatformOption": "iOS", "destinationTypeOption": "devices", "destinationDevices": "00008110-000A1C2E3F40001E,Dev Phone"}, "condition", "always()"),
		xc(map[string]string{"xcWorkspacePath": "nothing/*.xcworkspace"}, "condition", "always()"),
		xc(map[string]string{"xcodeVersion": "9"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	ws, proj := filepath.Join(wd, "App.xcodeproj", "project.xcworkspace"), filepath.Join(wd, "Other", "Lib.xcodeproj")

	calls := feedCalls(t, xcb)
	if len(calls) != 8 {
		t.Fatalf("xcodebuild calls %q", calls)
	}
	signManual := " CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY=Apple Distribution: Acme PROVISIONING_PROFILE=1b2c3d4e PROVISIONING_PROFILE_SPECIFIER=1b2c3d4e"
	want := map[int]string{
		0: "-workspace " + ws + " -scheme App -configuration Debug -sdk iphonesimulator clean test -destination platform=iOS Simulator,name=iPhone 16 -destination platform=iOS Simulator,name=iPad Air CODE_SIGNING_ALLOWED=NO -quiet",
		1: "-workspace " + ws + " -scheme FailScheme test CODE_SIGNING_ALLOWED=NO",
		2: "-project " + proj + " -scheme App build" + signManual,
		3: "-project " + proj + " -scheme App archive -archivePath " + filepath.Join(wd, "build", "App.xcarchive") + signManual,
		5: "-workspace " + ws + " -scheme App -configuration Release -sdk iphoneos build -destination platform=iOS,id=00008110-000A1C2E3F40001E -destination platform=iOS,name=Dev Phone CODE_SIGN_STYLE=Automatic DEVELOPMENT_TEAM=T1",
		6: "-workspace " + ws + " -scheme App -configuration Release -sdk iphoneos archive -archivePath " + filepath.Join(wd, "App.xcarchive") + " CODE_SIGN_STYLE=Automatic DEVELOPMENT_TEAM=T1",
	}
	for i, w := range want {
		if calls[i][0] != w {
			t.Errorf("xcodebuild call %d\n%s\nwant\n%s", i, calls[i][0], w)
		}
	}
	wantLines(t, "first build env", calls[0], "dev="+devDir)
	wantLines(t, "default Xcode", calls[1], "dev=")
	auto, specify := calls[4], calls[7]
	if !strings.HasPrefix(auto[0], "-exportArchive -archivePath "+filepath.Join(wd, "build", "App.xcarchive")+" -exportPath "+filepath.Join(wd, "out", "ipa")+" -exportOptionsPlist ") {
		t.Errorf("export of step 4 %q", auto[0])
	}
	wantLines(t, "auto export options", auto, "dev="+dev16, "\t<string>app-store</string>", "\t<string>ABCDE12345</string>",
		"\t<string>manual</string>", "\t\t<key>com.acme.app</key>", "\t\t<string>Acme App Store</string>")
	if !strings.HasPrefix(specify[0], "-exportArchive -archivePath "+filepath.Join(wd, "App.xcarchive")+" -exportPath "+filepath.Join(wd, "output", "iphoneos", "Release")+" -exportOptionsPlist ") {
		t.Errorf("export of step 5 %q", specify[0])
	}
	wantLines(t, "specify export options", specify, "\t<string>ad-hoc</string>", "\t<key>teamID</key>", "\t<string>T1</string>")
	for _, l := range specify {
		if strings.Contains(l, "signingStyle") || strings.Contains(l, "provisioningProfiles") {
			t.Errorf("specify export options without manual signing hold %q", l)
		}
	}

	prettyCalls := feedCalls(t, pretty)
	if len(prettyCalls) != 5 || prettyCalls[0][0] != "--report junit --output "+filepath.Join(work, "_temp", "xcpretty-junit-2.xml") || prettyCalls[1][0] != "" {
		t.Errorf("xcpretty calls %q", prettyCalls)
	}
	if !hasLine(t, f, 2, "pretty: xcodebuild line one") || !hasLine(t, f, 2, " clean test ") {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	if !hasLine(t, f, 4, "xcodebuild line one") || hasLine(t, f, 4, "pretty:") {
		t.Errorf("step 4 output without xcpretty %q", f.stepOutput(t, 4))
	}
	reps := f.testReports()
	if len(reps) != 1 || reps[0].StepSeq != 2 || reps[0].Run == nil || reps[0].Run.Title != "UI tests" || reps[0].Run.Format != "JUnit" ||
		reps[0].Run.Passed+reps[0].Run.Failed+reps[0].Run.Skipped != 4 {
		t.Errorf("test reports %+v", reps)
	}
	for seq, text := range map[int]string{3: "the process exited with code 65", 6: `no workspace or project matches the input xcWorkspacePath "nothing/*.xcworkspace"`,
		7: "Xcode 9 is not set up on this agent: set XCODE_9_DEVELOPER_DIR"} {
		if !issueWith(f, seq, text) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, text)
		}
	}
}

// TestProfileMethod: the export method auto reads from a profile.
func TestProfileMethod(t *testing.T) {
	devices := []any{"a"}
	debug := map[string]any{"get-task-allow": true}
	for _, c := range []struct {
		v    map[string]any
		mac  bool
		want string
	}{
		{map[string]any{}, false, "app-store"},
		{map[string]any{"ProvisionsAllDevices": true}, false, "enterprise"},
		{map[string]any{"ProvisionedDevices": devices}, false, "ad-hoc"},
		{map[string]any{"ProvisionedDevices": devices, "Entitlements": debug}, false, "development"},
		{map[string]any{"ProvisionsAllDevices": true}, true, "developer-id"},
		{map[string]any{"ProvisionedDevices": devices}, true, "development"},
		{map[string]any{}, true, "app-store"},
	} {
		if got := profileMethod(c.v, c.mac); got != c.want {
			t.Errorf("profileMethod(%v, %v) = %s, want %s", c.v, c.mac, got, c.want)
		}
	}
}
