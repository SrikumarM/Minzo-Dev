// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// always runs a step after a failed one, so one job checks several failures.
func always(name string, inputs map[string]string) map[string]any {
	return installStep(name, inputs, "condition", "always()")
}

func TestCmdScript(t *testing.T) {
	got := cmdScriptLine(`C:\w\tools\pack.cmd`, `42 "a b"`, `C:\t\script-1.env`)
	if want := `cmd.exe /D /E:ON /V:OFF /S /C "CALL "C:\w\tools\pack.cmd" 42 "a b" && SET > "C:\t\script-1.env""`; got != want {
		t.Fatalf("line %s\nwant %s", got, want)
	}
	if got, want := cmdScriptLine(`C:\a.bat`, "", ""), `cmd.exe /D /E:ON /V:OFF /S /C "CALL "C:\a.bat""`; got != want {
		t.Fatalf("line %s, want %s", got, want)
	}
	start := []string{"PATH=/a", "KEEP=1", "ACCENT=caf\u00e9"}
	set, skipped := envChanges(start, "PATH=/b;/a\r\nKEEP=1\r\nACCENT=caf\u00e9\r\nNEW=x=y\r\nODD=\xe9t\r\n\r\n")
	if !slices.Equal(set, []string{"PATH=/b;/a", "NEW=x=y"}) || !slices.Equal(skipped, []string{"ODD"}) {
		t.Fatalf("set %q, skipped %q", set, skipped)
	}

	if runtime.GOOS == "windows" {
		return
	}
	newFakeTask(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep("touch a.cmd"), installStep("CmdScript", map[string]string{"filename": "a.cmd"})))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "Windows agents only") {
		t.Fatalf("issues %v", f.record(2).Issues)
	}
}

func TestCMakeBuild(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"cmake": `case "$*" in *fail*) exit 2;; esac`})
	f := &fakeReports{}
	msg := fakeMessage(workStep("true"),
		installStep("CMakeBuild", map[string]string{"cmakeArgs": `.. -DNAME='a b'`}),
		installStep("CMakeBuild", map[string]string{"workingDirectory": "out/rel", "cmakeArgs": `--build . -DV="$MY_VAR"`, "runInsideShell": "true"}),
		installStep("CMakeBuild", map[string]string{"cmakeArgs": "-Dfail=1"}))
	msg["variables"].(map[string]string)["MY_VAR"] = "x y"
	runInWork(t, f, t.TempDir(), msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	wantCall(t, toolCalls(t, f, 2)[0], filepath.Join(wd, "build"), "..", "-DNAME=a b")
	wantCall(t, toolCalls(t, f, 3)[0], filepath.Join(wd, "out", "rel"), "--build", ".", "-DV=x y")
	if !issueWith(f, 4, "exited with code 2") {
		t.Fatalf("issues %v", f.record(4).Issues)
	}

	t.Setenv("PATH", t.TempDir())
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("CMakeBuild", nil)))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "cmake is not on the agent's PATH") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
}

func TestAntBuild(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"ant": `echo "JAVA_HOME=$JAVA_HOME"; echo "ANT_HOME=$ANT_HOME"
mkdir -p reports && touch reports/TEST-a.xml
case "$*" in *fail*) exit 1;; esac`})
	jdk, jdk2 := t.TempDir(), t.TempDir()
	f := &fakeReports{}
	msg := fakeMessage(workStep("mkdir -p app && touch app/build.xml build.xml"),
		installStep("AntBuild", map[string]string{"buildFile": "app/build.xml", "options": "-Dx=1 -v", "targets": "clean  test",
			"antHomeDirectory": "/opt/ant", "jdkVersionOption": "1.17"}),
		installStep("AntBuild", map[string]string{"javaHomeOption": "Path", "jdkUserInputDirectory": jdk2, "testResultsFiles": "none/*.xml"}),
		installStep("AntBuild", map[string]string{"targets": "fail"}),
		always("AntBuild", map[string]string{"jdkVersionOption": "1.11"}),
		always("AntBuild", map[string]string{"buildFile": "missing.xml"}))
	msg["variables"].(map[string]string)["JAVA_HOME_17_X64"] = jdk
	runInWork(t, f, t.TempDir(), msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	wantCall(t, toolCalls(t, f, 2)[0], wd, "-buildfile", filepath.Join(wd, "app", "build.xml"), "-Dx=1", "-v", "clean", "test")
	if envLine(t, f, 2, "JAVA_HOME") != jdk || envLine(t, f, 2, "ANT_HOME") != "/opt/ant" || issueWith(f, 2, "no test result files match") {
		t.Fatalf("lines %q, issues %v", f.stepOutput(t, 2), f.record(2).Issues)
	}
	wantCall(t, toolCalls(t, f, 3)[0], wd, "-buildfile", filepath.Join(wd, "build.xml"))
	if envLine(t, f, 3, "JAVA_HOME") != jdk2 || envLine(t, f, 3, "ANT_HOME") != "" || !issueWith(f, 3, "no test result files match none/*.xml") {
		t.Fatalf("lines %q, issues %v", f.stepOutput(t, 3), f.record(3).Issues)
	}
	if !issueWith(f, 4, "exited with code 1") || !issueWith(f, 5, "JAVA_HOME_11_X64") || !issueWith(f, 6, "build file cannot be read") {
		t.Fatalf("issues %v / %v / %v", f.record(4).Issues, f.record(5).Issues, f.record(6).Issues)
	}
}

func TestGruntRun(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"node": `case "$*" in *fail*) exit 1;; esac`})
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("mkdir -p web/node_modules/grunt-cli/bin tools && touch web/Gruntfile.js web/node_modules/grunt-cli/bin/grunt tools/grunt"),
		installStep("GruntRun", map[string]string{"gruntFile": "web/Gruntfile.js", "targets": "build test", "arguments": "--verbose"}),
		installStep("GruntRun", map[string]string{"gruntFile": "web/Gruntfile.js", "workingDirectory": "tools", "gruntCli": "grunt",
			"publishJUnitResults": "true"}),
		installStep("GruntRun", map[string]string{"gruntFile": "web/Gruntfile.js", "targets": "fail"}),
		always("GruntRun", map[string]string{"gruntFile": "Gruntfile.js"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	web, file := filepath.Join(wd, "web"), filepath.Join(wd, "web", "Gruntfile.js")
	wantCall(t, toolCalls(t, f, 2)[0], web, filepath.Join(web, "node_modules", "grunt-cli", "bin", "grunt"), "--gruntfile", file,
		"build", "test", "--verbose")
	if issueWith(f, 2, "no test result files match") {
		t.Fatalf("published without publishJUnitResults: %v", f.record(2).Issues)
	}
	wantCall(t, toolCalls(t, f, 3)[0], filepath.Join(wd, "tools"), filepath.Join(wd, "tools", "grunt"), "--gruntfile", file)
	if !issueWith(f, 3, "no test result files match **/TEST-*.xml") {
		t.Fatalf("issues %v", f.record(3).Issues)
	}
	if !issueWith(f, 4, "exited with code 1") || !issueWith(f, 5, "grunt-cli is not installed") {
		t.Fatalf("issues %v / %v", f.record(4).Issues, f.record(5).Issues)
	}
}

func TestGulpRun(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"node": "", "gulp": ""})
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("mkdir -p web/node_modules/gulp/bin api && touch web/node_modules/gulp/bin/gulp.js web/my-gulp.js"),
		installStep("GulpRun", map[string]string{"gulpFile": "web/gulpfile.js", "targets": "build", "arguments": "--production"}),
		installStep("GulpRun", map[string]string{"gulpFile": "web/gulpfile.js", "gulpjs": "my-gulp.js"}),
		installStep("GulpRun", map[string]string{"workingDirectory": "api"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	web := filepath.Join(wd, "web")
	wantCall(t, toolCalls(t, f, 2)[0], web, filepath.Join(web, "node_modules", "gulp", "bin", "gulp.js"), "--gulpfile",
		filepath.Join(web, "gulpfile.js"), "build", "--production")
	wantCall(t, toolCalls(t, f, 3)[0], web, filepath.Join(web, "my-gulp.js"), "--gulpfile", filepath.Join(web, "gulpfile.js"))
	// No gulp.js under api, so gulp from the PATH.
	wantCall(t, toolCalls(t, f, 4)[0], filepath.Join(wd, "api"), "--gulpfile", filepath.Join(wd, "gulpfile.js"))
	if !hasLine(t, f, 4, string(filepath.Separator)+"gulp --gulpfile ") {
		t.Fatalf("lines %q", f.stepOutput(t, 4))
	}

	t.Setenv("PATH", t.TempDir())
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("GulpRun", nil)))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "gulp is not installed") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
}
