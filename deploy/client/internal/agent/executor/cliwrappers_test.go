// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/protocol"
)

// writeTool writes a sh script name into dir that prints its folder and each argument, then runs
// body.
func writeTool(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	script := "#!/bin/sh\necho \"cwd: $(pwd)\"\nfor a in \"$@\"; do echo \"arg: $a\"; done\n" + body + "\n"
	if err := os.WriteFile(p, []byte(script), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeTools puts the tools first on the agent's PATH.
func fakeTools(t *testing.T, tools map[string]string) {
	dir := t.TempDir()
	for name, body := range tools {
		writeTool(t, dir, name, body, 0o755)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type toolCall struct {
	cwd  string
	args []string
}

// toolCalls reads the calls writeTool scripts printed in step seq's output.
func toolCalls(t *testing.T, f *fakeReports, seq int) []toolCall {
	var calls []toolCall
	for _, l := range f.stepOutput(t, seq) {
		if v, ok := strings.CutPrefix(l, "cwd: "); ok {
			calls = append(calls, toolCall{cwd: v})
		} else if v, ok := strings.CutPrefix(l, "arg: "); ok && len(calls) > 0 {
			calls[len(calls)-1].args = append(calls[len(calls)-1].args, v)
		}
	}
	return calls
}

func wantCall(t *testing.T, got toolCall, cwd string, args ...string) {
	t.Helper()
	if got.cwd != cwd || !slices.Equal(got.args, args) {
		t.Fatalf("call in %s with %q, want in %s with %q", got.cwd, got.args, cwd, args)
	}
}

func hasLine(t *testing.T, f *fakeReports, seq int, want string) bool {
	return slices.ContainsFunc(f.stepOutput(t, seq), func(l string) bool { return strings.Contains(l, want) })
}

func issueWith(f *fakeReports, seq int, text string) bool {
	return slices.ContainsFunc(f.record(seq).Issues, func(is protocol.Issue) bool { return strings.Contains(is.Message, text) })
}

// workStep makes files in System.DefaultWorkingDirectory with sh and prints its path.
func workStep(sh string) map[string]any {
	return fakeStep(map[string]string{"sh": sh, "env": "SYSTEM_DEFAULTWORKINGDIRECTORY BUILD_SOURCESDIRECTORY"})
}

func TestGoCli(t *testing.T) {
	newFakeTask(t)
	bin := t.TempDir() // reached only through the path a step prepends
	writeTool(t, bin, "go", "", 0o755)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		fakeStep(map[string]string{"sh": "mkdir -p sub", "env": "SYSTEM_DEFAULTWORKINGDIRECTORY BUILD_SOURCESDIRECTORY",
			"out": "##mz[task.prependpath]" + bin}),
		installStep("GoCli", map[string]string{"command": "custom", "customCommand": "mod tidy", "arguments": `-v 'a b'`, "workingDirectory": "sub"}),
		installStep("GoCli", map[string]string{"command": "Test", "arguments": "-race ./..."}),
		installStep("GoCli", map[string]string{"command": "custom"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd, src := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY"), envLine(t, f, 1, "BUILD_SOURCESDIRECTORY")
	wantCall(t, toolCalls(t, f, 2)[0], filepath.Join(wd, "sub"), "mod", "tidy", "-v", "a b")
	wantCall(t, toolCalls(t, f, 3)[0], src, "test", "-race", "./...")
	if !hasLine(t, f, 2, "##[command]"+filepath.Join(bin, "go")+" mod tidy") {
		t.Fatalf("no command line: %q", f.stepOutput(t, 2))
	}
	if !issueWith(f, 4, "customCommand is required") {
		t.Fatalf("issues %v", f.record(4).Issues)
	}

	t.Setenv("PATH", t.TempDir())
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("GoCli", map[string]string{"command": "build"})))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "go is not on the agent's PATH") {
		t.Fatalf("issues %v", f.record(1).Issues)
	}
}

const fakeMvn = `echo "JAVA_HOME=$JAVA_HOME"; echo "MAVEN_OPTS=$MAVEN_OPTS"; echo "M2_HOME=$M2_HOME"
mkdir -p target/surefire-reports && touch target/surefire-reports/TEST-a.xml
case "$*" in *nocov*) ;; *) touch target/jacoco.exec ;; esac`

func TestMavenBuild(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"mvn": fakeMvn})
	jdk := t.TempDir()
	f := &fakeReports{}
	msg := fakeMessage(workStep("touch pom.xml"),
		installStep("MavenBuild", map[string]string{"goals": "clean verify", "options": "-B", "codeCoverageToolOption": "JaCoCo",
			"codeCoverageFailIfEmpty": "true", "checkStyleRunAnalysis": "true", "pmdRunAnalysis": "true", "spotBugsRunAnalysis": "true",
			"spotBugsGoal": "check", "failWhenBugsFound": "false", "jdkVersionOption": "1.17"}),
		installStep("MavenBuild", map[string]string{"jdkVersionOption": "1.11"}))
	msg["variables"].(map[string]string)["JAVA_HOME_17_X64"] = jdk
	runInWork(t, f, t.TempDir(), msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	wantCall(t, toolCalls(t, f, 2)[0], wd, "-f", filepath.Join(wd, "pom.xml"), "-B", "-Dspotbugs.failOnError=false",
		"org.jacoco:jacoco-maven-plugin:prepare-agent", "clean", "verify", "org.jacoco:jacoco-maven-plugin:report",
		"checkstyle:checkstyle", "pmd:pmd", "com.github.spotbugs:spotbugs-maven-plugin:4.5.3.0:check")
	if envLine(t, f, 2, "JAVA_HOME") != jdk || envLine(t, f, 2, "MAVEN_OPTS") != "-Xmx1024m" {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}
	if issueWith(f, 2, "no test result files match") {
		t.Fatalf("the results were not found: %v", f.record(2).Issues)
	}
	if !issueWith(f, 3, "JAVA_HOME_11_X64") {
		t.Fatalf("issues %v", f.record(3).Issues)
	}

	// A Maven at a path; no coverage data with codeCoverageFailIfEmpty fails the step.
	mvnHome := t.TempDir()
	if err := os.Mkdir(filepath.Join(mvnHome, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	mvn := writeTool(t, filepath.Join(mvnHome, "bin"), "mvn", fakeMvn, 0o755)
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep("touch pom.xml"),
		installStep("MavenBuild", map[string]string{"options": "-Dnocov", "codeCoverageToolOption": "jacoco", "codeCoverageFailIfEmpty": "true",
			"mavenVersionOption": "Path", "mavenDirectory": mvnHome, "mavenSetM2Home": "true", "mavenOptions": "-Xmx2g", "publishJUnitResults": "false"})))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !hasLine(t, f, 2, "##[command]"+mvn+" -f ") || envLine(t, f, 2, "M2_HOME") != mvnHome || envLine(t, f, 2, "MAVEN_OPTS") != "-Xmx2g" {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}
	if !issueWith(f, 2, "jacoco.exec") {
		t.Fatalf("issues %v", f.record(2).Issues)
	}

	// A broken link among the result files fails the step only with allowBrokenSymlinks false.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("touch pom.xml && mkdir -p old/surefire-reports && ln -s gone old/surefire-reports/TEST-x.xml"),
		installStep("MavenBuild", nil),
		installStep("MavenBuild", map[string]string{"allowBrokenSymlinks": "false"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 3, "TEST-x.xml") {
		t.Fatalf("issues %v", f.record(3).Issues)
	}
}

func TestGradleBuild(t *testing.T) {
	newFakeTask(t)
	jdk := t.TempDir()
	// Without its executable bit, so it runs with sh.
	wrapper := writeTool(t, t.TempDir(), "gradlew", `echo "JAVA_HOME=$JAVA_HOME"; echo "GRADLE_OPTS=$GRADLE_OPTS"`, 0o644)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep("mkdir -p app"),
		installStep("GradleBuild", map[string]string{"gradleWrapperFile": wrapper, "workingDirectory": "app", "options": "--info",
			"tasks": "clean build", "javaHomeOption": "Path", "jdkDirectory": jdk, "gradleOptions": "-Xmx2g"}),
		installStep("GradleBuild", map[string]string{"gradleWrapperFile": "missing/gradlew"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	wantCall(t, toolCalls(t, f, 2)[0], filepath.Join(wd, "app"), "--info", "clean", "build")
	if envLine(t, f, 2, "JAVA_HOME") != jdk || envLine(t, f, 2, "GRADLE_OPTS") != "-Xmx2g" {
		t.Fatalf("lines %q", f.stepOutput(t, 2))
	}
	if !issueWith(f, 2, "no test result files match **/TEST-*.xml") {
		t.Fatalf("issues %v", f.record(2).Issues)
	}
	if !issueWith(f, 3, "Gradle wrapper cannot be read") {
		t.Fatalf("issues %v", f.record(3).Issues)
	}
}

func TestMsBuildRun(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"msbuild": `case "$*" in *Clean*) exit 0;; esac
echo "  1>src/a.cs(3,5): error CS1002: ; expected [/x/a.csproj]"
echo "src/a.cs(3,5): error CS1002: ; expected [/x/a.csproj]"
echo "CSC : warning CS8032: An analyzer cannot be created"
case "$*" in *fail*) exit 1;; esac`})
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep("mkdir -p b && touch a.sln b/b.sln"),
		installStep("MsBuildRun", map[string]string{"clean": "true", "maximumCpuCount": "true", "platform": "Any CPU",
			"configuration": "Release", "createLogFile": "true", "msbuildArguments": "/p:X=1"}),
		installStep("MsBuildRun", map[string]string{"solution": "*.sln", "msbuildArguments": "/p:fail=1", "logProjectEvents": "true"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	a, b := filepath.Join(wd, "a.sln"), filepath.Join(wd, "b", "b.sln")
	calls := toolCalls(t, f, 2)
	if len(calls) != 4 {
		t.Fatalf("%d calls, want clean and build of two solutions: %v", len(calls), calls)
	}
	props := []string{"/nologo", "/nr:false", "/p:Platform=Any CPU", "/p:Configuration=Release", "/m"}
	wantCall(t, calls[0], wd, append(append([]string{a}, props...), "/t:Clean", "/p:X=1")...)
	wantCall(t, calls[1], wd, append(append([]string{a}, props...), "/fl", "/flp:LogFile="+a+".log;Verbosity=normal", "/p:X=1")...)
	wantCall(t, calls[3], filepath.Join(wd, "b"), append(append([]string{b}, props...), "/fl", "/flp:LogFile="+b+".log;Verbosity=normal", "/p:X=1")...)
	var errs, warns int
	for _, is := range f.record(2).Issues {
		switch {
		case is == protocol.Issue{Type: protocol.IssueError, Code: "CS1002", Message: "; expected", SourcePath: "src/a.cs", LineNumber: 3}:
			errs++
		case is.Type == protocol.IssueWarning && is.Code == "CS8032" && is.SourcePath == "CSC":
			warns++
		default:
			t.Errorf("issue %+v", is)
		}
	}
	if errs != 2 || warns != 2 {
		t.Fatalf("%d errors and %d warnings, want each once per build", errs, warns)
	}
	if calls := toolCalls(t, f, 3); len(calls) != 1 || !slices.Contains(calls[0].args, "/clp:PerformanceSummary") {
		t.Fatalf("calls %v", calls)
	}
	if !issueWith(f, 3, "the process exited with code 1") {
		t.Fatalf("issues %v", f.record(3).Issues)
	}

	// The default pattern falls back to .slnx only when no .sln exists.
	for files, want := range map[string]string{"o.sln o.slnx": "o.sln", "n.slnx": "n.slnx"} {
		f = &fakeReports{}
		runInWork(t, f, t.TempDir(), fakeMessage(workStep("touch "+files), installStep("MsBuildRun", nil)))
		if calls := toolCalls(t, f, 2); len(calls) != 1 || filepath.Base(calls[0].args[0]) != want {
			t.Fatalf("with %s: calls %v, want %s only", files, calls, want)
		}
	}

	// SolutionBuild needs Visual Studio, so it fails outside Windows.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep("touch a.sln"), installStep("SolutionBuild", nil)))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "Windows only") {
		t.Fatalf("issues %v", f.record(2).Issues)
	}
}

func TestMsBuildArgs(t *testing.T) {
	s := &stepRun{inputs: map[string]string{"platform": "x64", "configuration": "Release", "restoreNugetPackages": "true",
		"createLogFile": "true", "logFileVerbosity": "detailed"}}
	sln := `C:\src\App.sln`
	got := msbuildArgs(s, sln, []string{"/p:VisualStudioVersion=17.0"}, []string{"/v:m"}, true, false)
	want := []string{sln, "/nologo", "/nr:false", "/p:VisualStudioVersion=17.0", "/p:Platform=x64", "/p:Configuration=Release",
		"/clp:PerformanceSummary", "/restore", "/p:RestorePackagesConfig=true", "/fl", `/flp:LogFile=C:\src\App.sln.log;Verbosity=detailed`, "/v:m"}
	if !slices.Equal(got, want) {
		t.Fatalf("build %q\nwant  %q", got, want)
	}
	got = msbuildArgs(s, sln, nil, nil, false, true)
	if want := []string{sln, "/nologo", "/nr:false", "/p:Platform=x64", "/p:Configuration=Release", "/t:Clean"}; !slices.Equal(got, want) {
		t.Fatalf("clean %q, want %q", got, want)
	}
	if p, v := msbuildAt("latest", "x64"); os.Getenv("ProgramFiles(x86)") == "" && (p != "" || v != "") {
		t.Fatalf("found %s %s outside Windows", p, v)
	}
}

func TestMsBuildIssue(t *testing.T) {
	for line, want := range map[string]protocol.Issue{
		`C:\src\Foo.cs(12,5): error CS1002: ; expected [C:\src\Foo.csproj]`:       {Type: "error", Code: "CS1002", Message: "; expected", SourcePath: `C:\src\Foo.cs`, LineNumber: 12},
		`     3>C:\a b\x.vbproj(7): warning BC42024: Unused local variable: 'y'.`: {Type: "warning", Code: "BC42024", Message: "Unused local variable: 'y'.", SourcePath: `C:\a b\x.vbproj`, LineNumber: 7},
		`MSBUILD : error MSB1009: Project file does not exist.`:                   {Type: "error", Code: "MSB1009", Message: "Project file does not exist.", SourcePath: "MSBUILD"},
		`/src/x.targets(10,5,10,40): error : the task failed [/src/x.csproj]`:     {Type: "error", Message: "the task failed", SourcePath: "/src/x.targets", LineNumber: 10},
	} {
		if got, ok := msbuildIssue(line); !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", line, got, ok, want)
		}
	}
	for _, line := range []string{"Build succeeded.", "    0 Warning(s)", "    1 Error(s)", "cwd: /tmp/x", "Time Elapsed 00:00:01.23"} {
		if is, ok := msbuildIssue(line); ok {
			t.Errorf("%q read as %+v", line, is)
		}
	}
}

const fakePwsh = `for a; do last=$a; done
cat "$last"
echo "PW=$SQL_TASK_PASSWORD"
cat "$(sed -n "s/.*InputFile = '\([^']*\)'.*/\1/p" "$last")"`

func TestSqlDacpacDeploy(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"sqlpackage": "", "pwsh": fakePwsh})
	login := map[string]string{"ServerName": "db1", "DatabaseName": "Orders", "AuthScheme": "sqlServerAuthentication",
		"SqlUsername": "deploy", "SqlPassword": "pw-s3cret"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range login {
			m[k] = v
		}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(workStep(`mkdir -p drop && touch drop/Orders.dacpac && printf 'SELECT 1\nGO\n' > q.sql && `+
		`printf '%s' '<?xml version="1.0" encoding="utf-8"?><Project xmlns="http://schemas.microsoft.com/developer/msbuild/2003">`+
		`<PropertyGroup><TargetConnectionString>Server=old;Password=stale</TargetConnectionString><TargetDatabaseName>OldDb</TargetDatabaseName>`+
		`<BlockOnPossibleDataLoss>True</BlockOnPossibleDataLoss></PropertyGroup></Project>' > prod.publish.xml`),
		installStep("SqlDacpacDeploy", with("DacpacFile", "drop/*.dacpac", "AdditionalArguments", "/p:BlockOnPossibleDataLoss=true")),
		installStep("SqlDacpacDeploy", with("TaskType", "sqlQuery", "SqlFile", "q.sql", "ExecuteInTransaction", "true",
			"ExclusiveLock", "true", "AppLockName", "deploy's lock", "AdditionalArgumentsSql", "-QueryTimeout 600")),
		installStep("SqlDacpacDeploy", map[string]string{"TargetMethod": "connectionString", "DacpacFile": "drop/*.dacpac",
			"ConnectionString": "Server=db2;Password=cs-s3cret", "PublishProfile": "prod.publish.xml"}),
		installStep("SqlDacpacDeploy", with("DacpacFile", "none/*.dacpac"))))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	dacpac := filepath.Join(wd, "drop", "Orders.dacpac")
	// The SQL login and the connection string travel in a publish profile under the temp folder,
	// not on the command line (the profile's contents are checked in TestSqlPackageArgsProfile).
	// The user's profile is merged into the second one, so it is not referenced by its own path
	// either.
	prof2 := sqlProfileArg(t, toolCalls(t, f, 2)[0])
	if !strings.Contains(prof2, "_temp") {
		t.Errorf("the login profile is not in the temp folder: %q", prof2)
	}
	if !slices.Equal(toolCalls(t, f, 2)[0].args, []string{"/Action:Publish", "/SourceFile:" + dacpac, "/Profile:" + prof2, "/p:BlockOnPossibleDataLoss=true"}) {
		t.Errorf("login call %q", toolCalls(t, f, 2)[0].args)
	}
	for _, want := range []string{"Invoke-Sqlcmd @p -QueryTimeout 600", "$p.Username = 'deploy'", "ServerInstance = 'db1'; Database = 'Orders'",
		"PW=***", "SET XACT_ABORT ON;", "@Resource = N'deploy''s lock', @LockMode = 'Exclusive', @LockOwner = 'Transaction';",
		"SELECT 1", "COMMIT TRANSACTION;"} {
		if !hasLine(t, f, 3, want) {
			t.Errorf("no line with %q in %q", want, f.stepOutput(t, 3))
		}
	}
	if hasLine(t, f, 3, "pw-s3cret") || hasLine(t, f, 4, "cs-s3cret") {
		t.Fatal("a password reached the log")
	}
	prof4 := sqlProfileArg(t, toolCalls(t, f, 4)[0])
	if prof4 == filepath.Join(wd, "prod.publish.xml") {
		t.Errorf("the user profile is referenced directly, so the connection string stayed on it unmerged: %q", prof4)
	}
	if !slices.Equal(toolCalls(t, f, 4)[0].args, []string{"/Action:Publish", "/SourceFile:" + dacpac, "/Profile:" + prof4}) {
		t.Errorf("connection-string call %q", toolCalls(t, f, 4)[0].args)
	}
	if !issueWith(f, 5, "matches 0 files") {
		t.Fatalf("issues %v", f.record(5).Issues)
	}
}

// TestSqlPackageArgsProfile builds the SqlPackage command line directly, which the end-to-end
// test cannot inspect because its recorder masks the argv. It proves the target credentials leave
// the command line for a 0600 publish profile: the SQL login as a connection string, a given
// connection string whole, merged into the user's profile with that profile's own connection
// string dropped.
func TestSqlPackageArgsProfile(t *testing.T) {
	login := &stepRun{temp: t.TempDir(), m: mask.New(), inputs: map[string]string{
		"AuthScheme": "sqlServerAuthentication", "ServerName": "db1", "DatabaseName": "Orders",
		"SqlUsername": "deploy", "SqlPassword": `pw;s3cret`}}
	argv, _, err := sqlPackageArgs(login, "sqlpackage", "app.dacpac")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range argv {
		if strings.Contains(a, "pw;s3cret") {
			t.Errorf("the password is on the command line: %q", a)
		}
	}
	prof := profileOf(t, argv, login.temp)
	// The semicolon forces the value to be quoted, then XML-escaped for the element, so it survives
	// both the connection string and the profile.
	fileHas(t, prof, `Data Source=db1`, `Initial Catalog=Orders`, `User ID=deploy`, `Password=&#34;pw;s3cret&#34;`, "<TargetDatabaseName>Orders</TargetDatabaseName>")

	work := t.TempDir()
	user := filepath.Join(work, "prod.publish.xml")
	if err := os.WriteFile(user, []byte(`<?xml version="1.0" encoding="utf-16"?>`+"\n"+
		`<Project xmlns="http://schemas.microsoft.com/developer/msbuild/2003"><PropertyGroup>`+
		`<TargetConnectionString>Server=old;Password=stale</TargetConnectionString>`+
		`<BlockOnPossibleDataLoss>True</BlockOnPossibleDataLoss></PropertyGroup></Project>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cs := &stepRun{temp: t.TempDir(), workDir: work, m: mask.New(), inputs: map[string]string{
		"TargetMethod": "connectionString", "ConnectionString": "Server=db2;Password=cs-s3cret", "PublishProfile": "prod.publish.xml"}}
	argv, _, err = sqlPackageArgs(cs, "sqlpackage", "app.dacpac")
	if err != nil {
		t.Fatal(err)
	}
	prof = profileOf(t, argv, cs.temp)
	fileHas(t, prof, "cs-s3cret", "BlockOnPossibleDataLoss", `encoding="utf-8"`)
	if b, _ := os.ReadFile(prof); strings.Contains(string(b), "Server=old;Password=stale") {
		t.Errorf("the user profile's own connection string survived the merge:\n%s", b)
	}
}

// profileOf is the one /Profile path of a SqlPackage argv, checked to be under temp with no target
// credential beside it.
func profileOf(t *testing.T, argv []string, temp string) string {
	t.Helper()
	prof := ""
	for _, a := range argv {
		for _, bad := range []string{"/TargetConnectionString:", "/TargetUser:", "/TargetPassword:", "/TargetServerName:"} {
			if strings.HasPrefix(a, bad) {
				t.Errorf("a target credential is on the command line: %q", a)
			}
		}
		if v, ok := strings.CutPrefix(a, "/Profile:"); ok {
			prof = v
		}
	}
	if prof == "" {
		t.Fatalf("no /Profile in %q", argv)
	}
	if filepath.Dir(prof) != filepath.Clean(temp) {
		t.Errorf("the profile %q is not in the temp folder %q", prof, temp)
	}
	return prof
}

// fileHas fails unless the file holds every want.
func fileHas(t *testing.T, path string, want ...string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(string(b), w) {
			t.Errorf("no %q in %s:\n%s", w, path, b)
		}
	}
}

// sqlProfileArg is the one /Profile path of a sqlpackage call, after it has checked that no target
// server, user, password or connection string is on the command line.
func sqlProfileArg(t *testing.T, c toolCall) string {
	t.Helper()
	prof := ""
	for _, a := range c.args {
		for _, bad := range []string{"/TargetConnectionString:", "/TargetUser:", "/TargetPassword:", "/TargetServerName:"} {
			if strings.HasPrefix(a, bad) {
				t.Errorf("a target credential is on the command line: %q", a)
			}
		}
		if v, ok := strings.CutPrefix(a, "/Profile:"); ok {
			if prof != "" {
				t.Errorf("more than one /Profile in %q", c.args)
			}
			prof = v
		}
	}
	if prof == "" {
		t.Errorf("no /Profile in %q", c.args)
	}
	return prof
}

func TestSqlText(t *testing.T) {
	utf16 := []byte{0xff, 0xfe, 'S', 0, 0xe9, 0, '\n', 0}
	if got := sqlText(utf16); got != "S\u00e9\n" {
		t.Fatalf("UTF-16 read as %q", got)
	}
	if got := sqlText([]byte("\xef\xbb\xbfSELECT 1")); got != "SELECT 1" {
		t.Fatalf("UTF-8 with a BOM read as %q", got)
	}
	got := sqlTransaction("SELECT 1", "")
	if want := "SET XACT_ABORT ON;\nBEGIN TRANSACTION;\nGO\nSELECT 1\nGO\nCOMMIT TRANSACTION;\n"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}
