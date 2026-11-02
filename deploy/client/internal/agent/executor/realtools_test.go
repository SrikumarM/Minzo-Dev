// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool runs of the Tier 2 task runners: real dotnet, npm, MSBuild and test platform, and real
// downloads for the installers. Behind the realtools tag, so the normal suite never needs the
// network or the tools. Every tool cache and package cache goes to a test temp folder.

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// isolate points the caches dotnet, NuGet, MSBuild and npm write to into a temp folder, so the
// user profile is not touched, and turns off the build servers that outlive a step.
func isolate(t *testing.T) {
	home := t.TempDir()
	for k, v := range map[string]string{
		"DOTNET_CLI_HOME": home, "NUGET_PACKAGES": filepath.Join(home, "packages"),
		"NUGET_HTTP_CACHE_PATH": filepath.Join(home, "http"), "NUGET_PLUGINS_CACHE_PATH": filepath.Join(home, "plugins"),
		"DOTNET_CLI_TELEMETRY_OPTOUT": "1", "DOTNET_NOLOGO": "1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE": "1",
		"DOTNET_GENERATE_ASPNET_CERTIFICATE": "false", "DOTNET_ADD_GLOBAL_TOOLS_TO_PATH": "false",
		"DOTNET_CLI_USE_MSBUILD_SERVER": "0", "MSBUILDDISABLENODEREUSE": "1", "UseSharedCompilation": "false",
		"npm_config_cache": filepath.Join(home, "npm"), "npm_config_update_notifier": "false",
	} {
		t.Setenv(k, v)
	}
}

func need(t *testing.T, tool string) string {
	p, err := exec.LookPath(tool)
	if err != nil {
		t.Skipf("%s is not on PATH", tool)
	}
	return p
}

func runTool(t *testing.T, dir string, argv ...string) string {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%q: %v\n%s", argv, err, out)
	}
	return string(out)
}

func step(name string, inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": name, "version": "1.0.0"}, "displayName", name}, kv...)...)
}

// commandLine is the ##[command] line step seq logged that contains want.
func commandLine(t *testing.T, f *fakeReports, seq int, want string) {
	t.Helper()
	for _, l := range f.stepOutput(t, seq) {
		if strings.HasPrefix(l, "##[command]") && strings.Contains(l, want) {
			return
		}
	}
	t.Errorf("step %d logged no command with %q", seq, want)
}

func dumpOnFail(t *testing.T, f *fakeReports, n int) {
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for seq := 1; seq <= n; seq++ {
			rec := f.record(seq)
			t.Logf("---- step %d: %s %q", seq, rec.Result, issueTexts(rec.Issues))
			ls := f.stepLines(t, seq)
			if len(ls) > 80 {
				ls = append(ls[:20], append([]string{"..."}, ls[len(ls)-60:]...)...)
			}
			for _, l := range ls {
				t.Log(l)
			}
		}
	})
}

const calcTests = `using Xunit;

namespace Lib.Tests;

public class CalcTests
{
    [Fact]
    public void Adds() => Assert.Equal(2, Lib.Calc.Add(1, 1));

    [Fact]
    public void Fails() => Assert.Equal(3, Lib.Calc.Add(1, 1));
}
`

// dotnetSolution makes App.sln (or App.slnx) with a class library, an xunit project with one
// passing and one failing test, and a web project, in src. It returns the solution's file name.
func dotnetSolution(t *testing.T, src string) string {
	t.Helper()
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	dotnet := "dotnet"
	cmd := exec.Command(dotnet, "new", "sln", "-n", "App", "--format", "sln")
	cmd.Dir = src
	if cmd.Run() != nil {
		runTool(t, src, dotnet, "new", "sln", "-n", "App")
	}
	sln := "App.sln"
	if _, err := os.Stat(filepath.Join(src, sln)); err != nil {
		sln = "App.slnx"
	}
	runTool(t, src, dotnet, "new", "classlib", "-n", "Lib", "-o", "src/Lib", "--no-restore")
	writeFile(t, src, "src/Lib/Class1.cs", "namespace Lib;\n\npublic static class Calc\n{\n    public static int Add(int a, int b) => a + b;\n}\n")
	runTool(t, src, dotnet, "new", "xunit", "-n", "Lib.Tests", "-o", "tests/Lib.Tests", "--no-restore")
	os.Remove(filepath.Join(src, "tests", "Lib.Tests", "UnitTest1.cs"))
	writeFile(t, src, "tests/Lib.Tests/CalcTests.cs", calcTests)
	runTool(t, src, dotnet, "add", "tests/Lib.Tests/Lib.Tests.csproj", "reference", "src/Lib/Lib.csproj")
	runTool(t, src, dotnet, "new", "web", "-n", "Web", "-o", "src/Web", "--no-restore")
	runTool(t, src, dotnet, "sln", sln, "add", "src/Lib/Lib.csproj", "tests/Lib.Tests/Lib.Tests.csproj", "src/Web/Web.csproj")
	return sln
}

// TestRealDotNetCli runs restore, build, publish, pack and test with the real dotnet on a fresh
// solution: the failing test fails the step and its TRX becomes a test run.
func TestRealDotNetCli(t *testing.T) {
	need(t, "dotnet")
	isolate(t)
	t.Log(runTool(t, ".", "dotnet", "--version"))
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	sln := dotnetSolution(t, src)
	f := &fakeReports{}
	msg := fakeMessage(
		step("DotNetCli", map[string]string{"command": "restore", "projects": sln}),
		step("DotNetCli", map[string]string{"command": "build", "projects": sln, "arguments": "-c Release --no-restore"}),
		step("DotNetCli", map[string]string{"command": "publish", "arguments": "-c Release --no-restore --output out"}),
		step("DotNetCli", map[string]string{"command": "pack", "packagesToPack": "src/Lib/Lib.csproj", "packDirectory": "pkgs",
			"configuration": "Release", "nobuild": "true", "versioningScheme": "byEnvVar", "versionEnvVar": "PKG_VERSION"}),
		step("DotNetCli", map[string]string{"command": "test", "projects": "tests/**/*.csproj", "arguments": "-c Release --no-build", "testRunTitle": "Unit"}),
		step("DotNetCli", map[string]string{"command": "custom", "custom": "build-server", "arguments": "shutdown"}, "condition", "always()"),
	)
	msg["variables"].(map[string]string)["PKG_VERSION"] = "1.2.3"
	dumpOnFail(t, f, 6)
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded)

	commandLine(t, f, 1, " restore "+filepath.Join(src, sln)+" --configfile ")
	commandLine(t, f, 2, " build "+filepath.Join(src, sln)+" -c Release --no-restore")
	commandLine(t, f, 3, " publish "+filepath.Join(src, "src", "Web", "Web.csproj")+" -c Release --no-restore --output "+filepath.Join("out", "Web"))
	commandLine(t, f, 4, " pack "+filepath.Join(src, "src", "Lib", "Lib.csproj")+" --output "+filepath.Join(src, "pkgs")+" --configuration Release --no-build -p:PackageVersion=1.2.3")
	commandLine(t, f, 5, " test "+filepath.Join(src, "tests", "Lib.Tests", "Lib.Tests.csproj")+" -c Release --no-build --logger trx --results-directory ")

	if fi, err := os.Stat(filepath.Join(src, "out", "Web.zip")); err != nil || fi.Size() == 0 {
		t.Errorf("publish zip: %v", err)
	}
	gone(t, filepath.Join(src, "out", "Web"))
	if _, err := os.Stat(filepath.Join(src, "pkgs", "Lib.1.2.3.nupkg")); err != nil {
		t.Errorf("pack: %v", err)
	}
	if is := issueTexts(f.record(5).Issues); !slices.ContainsFunc(is, func(s string) bool { return strings.Contains(s, "exited with code") }) {
		t.Errorf("test issues %q", is)
	}
	reps := f.testReports()
	if len(reps) != 1 {
		t.Fatalf("test reports %+v", reps)
	}
	r := reps[0].Run
	if reps[0].StepSeq != 5 || r.Format != "TRX" || r.Title != "Unit" || r.Passed != 1 || r.Failed != 1 || len(r.Failures) != 1 ||
		!strings.Contains(r.Failures[0].Name, "Fails") || r.Failures[0].Message == "" || r.Failures[0].Stack == "" {
		t.Fatalf("test run %+v", r)
	}
	t.Logf("test run: %s %d passed %d failed, failure %q in %q: %q", r.Title, r.Passed, r.Failed, r.Failures[0].Name, r.Failures[0].Class, r.Failures[0].Message)
}

// TestRealNpmCli runs install, ci and a custom command with the real npm against the public
// registry.
func TestRealNpmCli(t *testing.T) {
	need(t, "npm")
	isolate(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeFile(t, src, "app/package.json", `{"name":"rt","version":"1.0.0","private":true,`+
		`"scripts":{"hello":"node -e \"console.log('hello-' + require('is-number')(5))\""},"dependencies":{"is-number":"7.0.0"}}`)
	f := &fakeReports{}
	dumpOnFail(t, f, 3)
	runInWork(t, f, work, fakeMessage(
		step("NpmCli", map[string]string{"command": "install", "workingDir": "app"}),
		step("NpmCli", map[string]string{"command": "ci", "workingDir": "app", "verbose": "false"}),
		step("NpmCli", map[string]string{"command": "custom", "workingDir": "app", "customCommand": "run hello"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	commandLine(t, f, 1, "npm install")
	commandLine(t, f, 2, "npm ci")
	commandLine(t, f, 3, "npm run hello")
	if !hasLine(t, f, 3, "hello-true") {
		t.Errorf("custom output %q", f.stepOutput(t, 3))
	}
	for _, p := range []string{"app/package-lock.json", "app/node_modules/is-number/package.json"} {
		if _, err := os.Stat(filepath.Join(src, p)); err != nil {
			t.Error(err)
		}
	}
	// The temporary user config is gone after each step.
	if left, _ := filepath.Glob(filepath.Join(work, "_temp", "npmrc-*")); len(left) > 0 {
		t.Errorf("npm user configs left: %q", left)
	}
}

// installTwice runs the installer step and then a Fake@1 sh step twice in one work folder. The
// first run must download and cache, the second must not download.
func installTwice(t *testing.T, install map[string]string, name, check string) (*fakeReports, *fakeReports, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the check step runs sh")
	}
	newFakeTask(t)
	work := t.TempDir()
	var runs []*fakeReports
	for i := range 2 {
		f := &fakeReports{}
		dumpOnFail(t, f, 2)
		runInWork(t, f, work, fakeMessage(installStep(name, install), fakeStep(map[string]string{"sh": check})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		downloaded := hasLine(t, f, 1, "Downloading ")
		if i == 0 && !downloaded {
			t.Fatalf("the first run did not download: %q", f.stepOutput(t, 1))
		}
		if i == 1 && downloaded {
			t.Fatalf("the second run downloaded again: %q", f.stepOutput(t, 1))
		}
		runs = append(runs, f)
	}
	return runs[0], runs[1], work
}

func markers(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "*.complete"))
	if len(m) == 0 {
		t.Errorf("no .complete marker in %s", dir)
	}
	return m
}

func TestRealInstallGo(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"version": "1.24.0"}, "InstallGo", "go version")
	if !hasLine(t, first, 1, "The download matches its published sha256") {
		t.Errorf("no checksum line: %q", first.stepOutput(t, 1))
	}
	if !hasLine(t, second, 2, "go version go1.24.0 linux/") {
		t.Errorf("go version %q", second.stepOutput(t, 2))
	}
	t.Log(markers(t, filepath.Join(work, "_tool", "go", "1.24.0")))
}

func TestRealInstallNode(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"version": "22.x"}, "InstallNode", "node --version")
	if !hasLine(t, first, 1, "The download matches its published sha256") {
		t.Errorf("no checksum line: %q", first.stepOutput(t, 1))
	}
	if !hasLine(t, second, 2, "v22.") {
		t.Errorf("node --version %q", second.stepOutput(t, 2))
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "node", "*", "*.complete"))
	t.Log(m)
	if len(m) != 1 {
		t.Errorf("node markers %q", m)
	}
}

func TestRealInstallDotNetRuntime(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"packageType": "runtime", "version": "8.0.x", "checkForExistingVersion": "true"},
		"InstallDotNet", "dotnet --list-runtimes")
	if !hasLine(t, second, 1, "is already in") {
		t.Errorf("second run %q", second.stepOutput(t, 1))
	}
	if !hasLine(t, first, 2, "Microsoft.NETCore.App 8.0.") {
		t.Errorf("runtimes %q", first.stepOutput(t, 2))
	}
	t.Log(markers(t, filepath.Join(work, "_tool", "dotnet")))
}

func TestRealInstallPython(t *testing.T) {
	_, second, work := installTwice(t, map[string]string{"versionSpec": "3.12"}, "InstallPython", "python --version && python3 -c 'import ssl; print(ssl.OPENSSL_VERSION)'")
	if !hasLine(t, second, 2, "Python 3.12.") {
		t.Errorf("python --version %q", second.stepOutput(t, 2))
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "Python", "*", "*.complete"))
	t.Log(m)
	if len(m) != 1 {
		t.Errorf("python markers %q", m)
	}
}

func TestRealInstallNuGet(t *testing.T) {
	newFakeTask(t)
	work := t.TempDir()
	for i := range 2 {
		f := &fakeReports{}
		dumpOnFail(t, f, 1)
		runInWork(t, f, work, fakeMessage(installStep("InstallNuGet", map[string]string{"versionSpec": "6.x"}),
			fakeStep(map[string]string{"env": "PATH"})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := hasLine(t, f, 1, "Downloading "); got != (i == 0) {
			t.Fatalf("run %d downloaded: %v: %q", i+1, got, f.stepOutput(t, 1))
		}
		dir := firstOnPath(t, f, 2)
		if fi, err := os.Stat(filepath.Join(dir, "nuget.exe")); err != nil || fi.Size() < 1<<20 {
			t.Fatalf("nuget.exe: %v", err)
		}
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "NuGet", "*", "*.complete"))
	t.Log(m)
	if len(m) != 1 {
		t.Errorf("nuget markers %q", m)
	}
}

// TestRealInstallJava extracts a real JRE archive with jdkSourceOption LocalDirectory.
func TestRealInstallJava(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check step runs sh")
	}
	newFakeTask(t)
	work := t.TempDir()
	arch := map[string]string{"amd64": "x64", "arm64": "aarch64"}[runtime.GOARCH]
	resp, err := http.Get("https://api.adoptium.net/v3/binary/latest/21/ga/linux/" + arch + "/jre/hotspot/normal/eclipse")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("JRE download: %s", resp.Status)
	}
	jdk := filepath.Join(t.TempDir(), "jre.tar.gz")
	out, err := os.Create(jdk)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		t.Fatal(err)
	}
	out.Close()
	f := &fakeReports{}
	dumpOnFail(t, f, 2)
	runInWork(t, f, work, fakeMessage(
		installStep("InstallJava", map[string]string{"versionSpec": "21", "jdkArchitectureOption": "x64", "jdkSourceOption": "LocalDirectory",
			"jdkFile": jdk, "jdkDestinationDirectory": filepath.Join(work, "jdk")}),
		fakeStep(map[string]string{"sh": `echo "home=$JAVA_HOME"; java -version 2>&1`})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, `version "21.`) || !hasLine(t, f, 2, "home="+filepath.Join(work, "jdk", "JAVA_HOME_21_X64")) {
		t.Errorf("java %q", f.stepOutput(t, 2))
	}
}

// msbuildProject makes a class library in src/msb, the folder MsBuildRun builds.
func msbuildProject(t *testing.T, src string) {
	t.Helper()
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	runTool(t, src, "dotnet", "new", "classlib", "-n", "Hello", "-o", "msb", "--no-restore")
}

// TestRealMsBuild builds with the Visual Studio MSBuild that vswhere finds: a good project, then a
// compile error that must fail the step with an issue at its file and line, then SolutionBuild@1.
func TestRealMsBuild(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("MSBuild of Visual Studio runs on Windows")
	}
	need(t, "dotnet")
	if MSBuildPath() == "" {
		t.Skip("vswhere finds no MSBuild")
	}
	isolate(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	msbuildProject(t, src)
	f := &fakeReports{}
	dumpOnFail(t, f, 1)
	runInWork(t, f, work, fakeMessage(step("MsBuildRun", map[string]string{"solution": "msb/*.csproj", "msbuildArguments": "/restore", "configuration": "Release"})))
	wantResults(t, f, protocol.Succeeded)
	if !hasLine(t, f, 1, `MSBuild is `) {
		t.Errorf("no MSBuild line")
	}
	commandLine(t, f, 1, `MSBuild.exe `+filepath.Join(src, "msb", "Hello.csproj")+" /nologo /nr:false /p:Configuration=Release /restore")
	if m, _ := filepath.Glob(filepath.Join(src, "msb", "bin", "Release", "*", "Hello.dll")); len(m) != 1 {
		t.Errorf("Hello.dll: %q", m)
	}

	writeFile(t, src, "msb/Broken.cs", "namespace Hello;\n\npublic class Broken\n{\n    int x = 1\n}\n")
	f = &fakeReports{}
	dumpOnFail(t, f, 1)
	runInWork(t, f, work, fakeMessage(step("MsBuildRun", map[string]string{"solution": "msb/*.csproj", "msbuildArguments": "/restore"})))
	wantResults(t, f, protocol.Failed)
	var cs protocol.Issue
	for _, is := range f.record(1).Issues {
		if is.Code == "CS1002" {
			cs = is
		}
	}
	t.Logf("issues %+v", f.record(1).Issues)
	if cs.Type != protocol.IssueError || !strings.HasSuffix(cs.SourcePath, "Broken.cs") || cs.LineNumber != 5 {
		t.Errorf("CS1002 issue %+v", cs)
	}
	os.Remove(filepath.Join(src, "msb", "Broken.cs"))

	f = &fakeReports{}
	dumpOnFail(t, f, 1)
	runInWork(t, f, work, fakeMessage(step("SolutionBuild", map[string]string{"solution": "msb/*.csproj", "msbuildArgs": "/restore", "configuration": "Debug"})))
	wantResults(t, f, protocol.Succeeded)
	commandLine(t, f, 1, " /nologo /nr:false /p:VisualStudioVersion=")
	commandLine(t, f, 1, "/p:Configuration=Debug /clp:PerformanceSummary /restore")
}

// TestRealTestPlatformRun builds the xunit project with dotnet, then runs it with the console
// runner vswhere finds, rerunning the failed test once.
func TestRealTestPlatformRun(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the console test runner of Visual Studio runs on Windows")
	}
	need(t, "dotnet")
	isolate(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	sln := dotnetSolution(t, src)
	f := newArtifactReports(t)
	dumpOnFail(t, f, 3)
	runInWork(t, f, work, fakeMessage(
		step("DotNetCli", map[string]string{"command": "build", "projects": sln}),
		step("TestPlatformRun", map[string]string{"testAssemblyVer2": "**\\bin\\**\\*tests.dll", "testRunTitle": "VS",
			"rerunFailedTests": "true", "rerunMaxAttempts": "2", "rerunFailedThreshold": "60", "configuration": "Debug"}),
		step("DotNetCli", map[string]string{"command": "custom", "custom": "build-server", "arguments": "shutdown"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Failed, protocol.Succeeded)
	if !hasLine(t, f, 2, "Test platform runner: ") || !hasLine(t, f, 2, "Running 1 failed tests again, attempt 2 of 2") {
		t.Errorf("output %q", f.stepOutput(t, 2))
	}
	reps := f.testReports()
	if len(reps) != 2 {
		t.Fatalf("reports %+v", reps)
	}
	a, b := reps[0].Run, reps[1].Run
	t.Logf("attempt 1 %+v\nattempt 2 %+v", a, b)
	if a.Title != "VS" || a.Passed != 1 || a.Failed != 1 || a.Configuration != "Debug" || a.Artifact == "" ||
		b.Title != "VS (attempt 2)" || b.Failed != 1 || b.Passed != 0 {
		t.Errorf("runs %+v / %+v", a, b)
	}
	if is := issueTexts(f.record(2).Issues); !slices.Contains(is, "error: 1 tests failed") {
		t.Errorf("issues %q", is)
	}
}

// TestRealNuGetCli installs nuget.exe and restores a packages.config from nuget.org.
func TestRealNuGetCli(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := exec.LookPath("mono"); err != nil {
			t.Skip("nuget.exe needs Mono outside Windows, and this agent has none")
		}
	}
	isolate(t)
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeFile(t, src, "nu/packages.config", `<?xml version="1.0" encoding="utf-8"?>
<packages>
  <package id="System.ValueTuple" version="4.5.0" targetFramework="net48" />
</packages>
`)
	f := &fakeReports{}
	dumpOnFail(t, f, 2)
	runInWork(t, f, work, fakeMessage(
		installStep("InstallNuGet", map[string]string{"versionSpec": "6.x"}),
		step("NuGetCli", map[string]string{"command": "restore", "restoreSolution": "nu/packages.config", "restoreDirectory": "nu/packages", "verbosityRestore": "Normal"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	commandLine(t, f, 2, " restore "+filepath.Join(src, "nu", "packages.config")+" -NonInteractive -ConfigFile ")
	if _, err := os.Stat(filepath.Join(src, "nu", "packages", "System.ValueTuple.4.5.0")); err != nil {
		t.Error(err)
	}
}

// TestRealGoCli builds, vets and tests a module with the real go: the failing test fails the step.
func TestRealGoCli(t *testing.T) {
	need(t, "go")
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeFile(t, src, "mod/go.mod", "module example.com/rt\n\ngo 1.22\n")
	writeFile(t, src, "mod/calc.go", "package rt\n\nfunc Add(a, b int) int { return a + b }\n")
	writeFile(t, src, "mod/calc_test.go", "package rt\n\nimport \"testing\"\n\nfunc TestAdds(t *testing.T) {\n\tif Add(1, 1) != 2 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n\nfunc TestFails(t *testing.T) { t.Fatalf(\"want 3, got %d\", Add(1, 1)) }\n")
	f := &fakeReports{}
	dumpOnFail(t, f, 3)
	runInWork(t, f, work, fakeMessage(
		step("GoCli", map[string]string{"command": "build", "arguments": "./...", "workingDirectory": "mod"}),
		step("GoCli", map[string]string{"command": "custom", "customCommand": "vet", "arguments": "./...", "workingDirectory": "mod"}),
		step("GoCli", map[string]string{"command": "test", "arguments": "-count=1 ./...", "workingDirectory": "mod"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	commandLine(t, f, 1, "go build ./...")
	commandLine(t, f, 2, "go vet ./...")
	commandLine(t, f, 3, "go test -count=1 ./...")
	if !hasLine(t, f, 3, "want 3, got 2") || !hasLine(t, f, 3, "--- FAIL: TestFails") {
		t.Errorf("test output %q", f.stepOutput(t, 3))
	}
}
