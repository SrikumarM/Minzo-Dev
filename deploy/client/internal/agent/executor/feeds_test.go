// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// fakeFeedTool puts a sh script called name first on PATH. Each call writes its arguments, its
// working folder and what body prints to a file of its own under the returned folder.
func fakeFeedTool(t *testing.T, name, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tool is a shell script")
	}
	bin, rec := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nn=$(ls '" + rec + "' | wc -l)\n{ echo \"$*\"; pwd; " + body + "; } > '" + rec + "'/$((n+10))\necho \"printed npm-tok-a nuget-tok-a\"\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return rec
}

// feedCalls returns the lines each recorded call wrote, in call order.
func feedCalls(t *testing.T, rec string) [][]string {
	t.Helper()
	entries, err := os.ReadDir(rec)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(rec, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Split(strings.TrimRight(string(b), "\n"), "\n"))
	}
	return out
}

func feedMessage(vars map[string]string, steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"npm-a":   {Kind: "package-feed", URL: "https://feeds.example/npm/a/", Auth: protocol.ConnectionAuth{Token: "npm-tok-a"}},
		"npm-b":   {Kind: "package-feed", URL: "https://feeds.example/npm/b", Auth: protocol.ConnectionAuth{Username: "ci", Password: "npm-pass-b"}},
		"nuget-a": {Kind: "package-feed", URL: "https://feeds.example/nuget/a/v3/index.json", Auth: protocol.ConnectionAuth{Token: "nuget-tok-a"}},
		"nuget-b": {Kind: "package-feed", URL: "https://nuget.partner.example/v3/index.json", Auth: protocol.ConnectionAuth{Username: "pusher", Password: "nuget-pass-b"}},
		"reg":     {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "reg-user", Password: "reg-pass"}},
	}
	v := m["variables"].(map[string]string)
	for k, val := range vars {
		v[k] = val
	}
	return m
}

func wantLines(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s: no line %q in %q", what, w, got)
		}
	}
}

func gone(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("%s is still there: %v", p, err)
	}
}

// TestNpmCli: each command gets a temporary user config with the user's own settings and an
// auth entry per feed, deleted when npm ends; a feed chosen here is also the registry.
func TestNpmCli(t *testing.T) {
	rec := fakeFeedTool(t, "npm", `echo "cfg=$NPM_CONFIG_USERCONFIG"; echo "reg=$NPM_CONFIG_REGISTRY"; cat "$NPM_CONFIG_USERCONFIG"`)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NPM_CONFIG_USERCONFIG", "")
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte("color=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"web/package.json": "{}"})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(nil,
		installStep("NpmCli", map[string]string{"command": "ci", "workingDir": "web", "customEndpoint": "npm-a, npm-b", "verbose": "true"}),
		installStep("NpmCli", map[string]string{"command": "publish", "publishEndpoint": "npm-a"}),
		installStep("NpmCli", map[string]string{"command": "custom", "customCommand": `dist-tag ls "my pkg"`, "customRegistry": "useFeed", "customFeed": "npm-b"}),
		installStep("NpmCli", map[string]string{"command": "install", "customEndpoint": "reg"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	calls := feedCalls(t, rec)
	if len(calls) != 3 {
		t.Fatalf("npm calls %q", calls)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("npm-pass-b"))
	wantLines(t, "ci", calls[0], "ci --verbose", filepath.Join(src, "web"), "reg=", "color=false",
		"//feeds.example/npm/a/:_authToken=npm-tok-a", "//feeds.example/npm/b/:username=ci", "//feeds.example/npm/b/:_password="+b64)
	wantLines(t, "publish", calls[1], "publish", src, "reg=https://feeds.example/npm/a/", "//feeds.example/npm/a/:_authToken=npm-tok-a")
	wantLines(t, "custom", calls[2], "dist-tag ls my pkg", "reg=https://feeds.example/npm/b", "//feeds.example/npm/b/:username=ci")
	for _, c := range calls {
		cfg := strings.TrimPrefix(c[2], "cfg=")
		if !strings.HasPrefix(cfg, filepath.Join(work, "_temp")) {
			t.Errorf("user config %s is not in Agent.TempDirectory", cfg)
		}
		gone(t, cfg)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".npmrc")); string(b) != "color=false\n" {
		t.Errorf("the user's .npmrc changed: %q", b)
	}
	if out := f.stepOutput(t, 1); !slices.Contains(out, "printed *** ***") {
		t.Errorf("step 1 output %q", out)
	}
	if got := issueTexts(f.record(4).Issues); len(got) == 0 || !strings.Contains(got[len(got)-1], "did not receive package-feed connection 'reg'") {
		t.Errorf("step 4 issues %q", got)
	}
}

// TestNpmFeedAuth: the later steps of the job read a user config with the feed entries; the
// working file is never written, and the config goes with the job's temp folder.
func TestNpmFeedAuth(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the steps run sh")
	}
	newFakeTask(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NPM_CONFIG_USERCONFIG", "")
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	npmrc := "registry=https://feeds.example/npm/a/\n"
	writeTree(t, src, map[string]string{"web/.npmrc": npmrc})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(nil,
		installStep("NpmFeedAuth", map[string]string{"workingFile": "web/.npmrc", "customEndpoint": "npm-a,npm-b"}),
		installStep("NpmFeedAuth", map[string]string{"workingFile": "web/.npmrc", "feedConnection": "npm-b", "feedUrl": "https://feeds.example/npm/shared/"}),
		fakeStep(map[string]string{"env": "NPM_CONFIG_USERCONFIG", "sh": `cat "$NPM_CONFIG_USERCONFIG"`}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "config", f.stepOutput(t, 3), "//feeds.example/npm/a/:_authToken=***", "//feeds.example/npm/b/:username=ci",
		"//feeds.example/npm/b/:_password=***", "//feeds.example/npm/shared/:username=ci")
	if got := issueTexts(f.record(1).Issues); len(got) != 1 || !strings.Contains(got[0], "connection 'npm-b' is not a registry") {
		t.Errorf("step 1 issues %q", got)
	}
	gone(t, envLine(t, f, 3, "NPM_CONFIG_USERCONFIG"))
	if b, _ := os.ReadFile(filepath.Join(src, "web", ".npmrc")); string(b) != npmrc {
		t.Errorf("workingFile changed: %q", b)
	}

	for _, in := range []map[string]string{
		{"workingFile": "web/missing"},
		{"workingFile": "web/.npmrc", "feedConnection": "npm-a"},
		{"workingFile": "web/.npmrc", "feedConnection": "npm-a", "feedUrl": "https://x.example/", "customEndpoint": "npm-b"},
	} {
		f := &fakeReports{}
		runInWork(t, f, work, feedMessage(nil, installStep("NpmFeedAuth", in)))
		wantResults(t, f, protocol.Failed)
	}
}

// TestNuGetCli: restore, push and pack run nuget once per file; credentials reach nuget only in
// its environment, and the generated config lists sources only and is gone after the step.
func TestNuGetCli(t *testing.T) {
	newFakeTask(t)
	rec := fakeFeedTool(t, "nuget", `env | grep '^NuGetPackageSourceCredentials_' | sort; p=; for a in "$@"; do if [ "$p" = -ConfigFile ]; then cat "$a"; fi; p=$a; done`)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"a/A.sln": "", "b/B.sln": "", "a/A.csproj": "", "out/P.1.0.0.nupkg": "",
		"NuGet.Config": `<configuration><packageSources><add key="corp" value="https://feeds.example/nuget/a/v3/index.json/" /></packageSources></configuration>`})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(map[string]string{"Build.BuildNumber": "ci-1.4.2-x"},
		installStep("NuGetCli", map[string]string{"command": "restore", "platformFeed": "nuget-a", "noCache": "true"}),
		fakeStep(map[string]string{"sh": `ls "$AGENT_TEMPDIRECTORY"`}),
		installStep("NuGetCli", map[string]string{"command": "push", "packagesToPush": "out/*.nupkg", "nuGetFeedType": "external",
			"publishFeedCredentials": "nuget-b", "allowPackageConflicts": "true", "requestTimeout": "900"}),
		installStep("NuGetCli", map[string]string{"command": "pack", "packagesToPack": "a/*.csproj", "versioningScheme": "byBuildNumber",
			"packDestination": "pkgs", "configuration": "Release"}),
		installStep("NuGetCli", map[string]string{"command": "restore", "restoreSolution": "a/A.sln", "feedsToUse": "config",
			"nugetConfigPath": "NuGet.Config", "externalFeedCredentials": "nuget-a,nuget-b"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	calls := feedCalls(t, rec)
	if len(calls) != 5 {
		t.Fatalf("nuget calls %q", calls)
	}
	for i, sln := range []string{"a/A.sln", "b/B.sln"} {
		c := calls[i]
		if !strings.HasPrefix(c[0], "restore "+filepath.Join(src, sln)+" -NonInteractive -ConfigFile ") || !strings.HasSuffix(c[0], " -NoCache -Verbosity Detailed") {
			t.Errorf("restore %s: %q", sln, c[0])
		}
		wantLines(t, "restore", c, "NuGetPackageSourceCredentials_feed=Username=token;Password=nuget-tok-a",
			`    <add key="feed" value="https://feeds.example/nuget/a/v3/index.json" />`,
			`    <add key="nuget.org" value="https://api.nuget.org/v3/index.json" />`)
		if slices.ContainsFunc(c, func(l string) bool { return strings.Contains(l, "<add") && strings.Contains(l, "nuget-tok-a") }) {
			t.Errorf("a token is in the generated config: %q", c)
		}
	}
	if slices.ContainsFunc(f.stepOutput(t, 2), func(l string) bool { return strings.HasPrefix(l, "nuget-") }) {
		t.Errorf("the restore config outlived its step: %q", f.stepOutput(t, 2))
	}
	push := calls[2]
	if want := "push " + filepath.Join(src, "out", "P.1.0.0.nupkg") + " -Source push -ApiKey basic-auth -ConfigFile "; !strings.HasPrefix(push[0], want) ||
		!strings.HasSuffix(push[0], " -NonInteractive -Timeout 600 -SkipDuplicate -Verbosity Detailed") {
		t.Errorf("push %q", push[0])
	}
	wantLines(t, "push", push, "NuGetPackageSourceCredentials_push=Username=pusher;Password=nuget-pass-b",
		`    <add key="push" value="https://nuget.partner.example/v3/index.json" />`)
	if want := "pack " + filepath.Join(src, "a", "A.csproj") + " -NonInteractive -OutputDirectory " + filepath.Join(src, "pkgs") +
		" -Properties Configuration=Release -Version 1.4.2 -Verbosity Detailed"; calls[3][0] != want {
		t.Errorf("pack %q, want %q", calls[3][0], want)
	}
	if want := "restore " + filepath.Join(src, "a", "A.sln") + " -NonInteractive -ConfigFile " + filepath.Join(src, "NuGet.Config") + " -Verbosity Detailed"; calls[4][0] != want {
		t.Errorf("config restore %q, want %q", calls[4][0], want)
	}
	wantLines(t, "config restore", calls[4], "NuGetPackageSourceCredentials_corp=Username=token;Password=nuget-tok-a")
	if got := issueTexts(f.record(5).Issues); len(got) != 1 || !strings.Contains(got[0], "connection 'nuget-b'") {
		t.Errorf("config restore issues %q", got)
	}
	if out := f.stepOutput(t, 1); !slices.Contains(out, "printed *** ***") {
		t.Errorf("restore output %q", out)
	}
}

// TestNuGetFeedAuth: later steps get one credential variable per source name, the connection's
// and those of the repository's NuGet.Config with its URL.
func TestNuGetFeedAuth(t *testing.T) {
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"app/nuget.config": `<configuration><packageSources><add key="corp.feed" value="https://feeds.example/nuget/a/v3/index.json" />` +
		`<add key="public" value="https://api.nuget.org/v3/index.json" /></packageSources></configuration>`})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(nil,
		installStep("NuGetFeedAuth", map[string]string{"nuGetServiceConnections": "nuget-a, nuget-b"}),
		installStep("NuGetFeedAuth", map[string]string{"feedConnection": "nuget-b", "feedUrl": "https://feeds.example/shared/index.json"}),
		fakeStep(map[string]string{"env": "NuGetPackageSourceCredentials_nuget-a NuGetPackageSourceCredentials_corp.feed NuGetPackageSourceCredentials_nuget-b NuGetPackageSourceCredentials_public"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "env", f.stepOutput(t, 3), "NuGetPackageSourceCredentials_nuget-a=Username=token;Password=***",
		"NuGetPackageSourceCredentials_nuget-b=Username=pusher;Password=***", "NuGetPackageSourceCredentials_public unset",
		"NuGetPackageSourceCredentials_corp.feed=Username=token;Password=***")

	for _, in := range []map[string]string{
		{"feedConnection": "nuget-a"},
		{"feedConnection": "nuget-a", "feedUrl": "https://x.example/", "nuGetServiceConnections": "nuget-b"},
		{"nuGetServiceConnections": "nuget-a,missing"},
	} {
		f := &fakeReports{}
		runInWork(t, f, work, feedMessage(nil, installStep("NuGetFeedAuth", in)))
		wantResults(t, f, protocol.Failed)
	}
}

// TestNuGetFeedAuthSourceName: a source of the repository's config gets the credentials of the
// connection with its URL, under its own name.
func TestNuGetFeedAuthSourceName(t *testing.T) {
	newFakeTask(t)
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"NuGet.Config": `<configuration><packageSources>` +
		`<add key="corp" value="https://FEEDS.example/nuget/a/v3/index.json/" /></packageSources></configuration>`})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(nil,
		installStep("NuGetFeedAuth", map[string]string{"nuGetServiceConnections": "nuget-a"}),
		fakeStep(map[string]string{"env": "NuGetPackageSourceCredentials_corp"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "env", f.stepOutput(t, 2), "NuGetPackageSourceCredentials_corp=Username=token;Password=***")
}

// TestDotNetCli covers the commands: one call per project, test results in the temp folder,
// publish output zipped per web project, restore and push with feed credentials in the
// environment, and pack versions.
func TestDotNetCli(t *testing.T) {
	newFakeTask(t)
	rec := fakeFeedTool(t, "dotnet", `env | grep '^NuGetPackageSourceCredentials_' | sort; if [ -f NuGet.Config ]; then cat NuGet.Config; fi; `+
		`p=; for a in "$@"; do if [ "$p" = --output ] && [ "$1" = publish ]; then mkdir -p "$a" && echo x > "$a/app.dll"; fi; p=$a; done`)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		"app/Api/Api.csproj":             `<Project Sdk="Microsoft.NET.Sdk" />`,
		"app/Web/Web.csproj":             `<Project Sdk="Microsoft.NET.Sdk.Web" />`,
		"app/Api.Tests/Api.Tests.csproj": `<Project Sdk="Microsoft.NET.Sdk" />`,
		"pkgs/Api.2.4.1.nupkg":           "",
	})
	f := &fakeReports{}
	runInWork(t, f, work, feedMessage(map[string]string{"PACKAGE_VERSION": "2.4.1"},
		installStep("DotNetCli", map[string]string{"command": "build", "projects": "app/*/*.csproj\n!app/*.Tests/*.csproj", "arguments": "-c Release"}),
		installStep("DotNetCli", map[string]string{"command": "test", "projects": "app/*.Tests/*.csproj", "testRunTitle": "Unit"}),
		installStep("DotNetCli", map[string]string{"command": "publish", "arguments": "-c Release --output out"}),
		installStep("DotNetCli", map[string]string{"command": "restore", "platformFeed": "nuget-a", "includeNuGetOrg": "false", "verbosityRestore": "Minimal"}),
		installStep("DotNetCli", map[string]string{"command": "pack", "packagesToPack": "app/Api/Api.csproj", "versioningScheme": "byEnvVar",
			"versionEnvVar": "PACKAGE_VERSION", "nobuild": "true", "buildProperties": "Authors=ci; Owners=ci", "packDirectory": "pkgs"}),
		installStep("DotNetCli", map[string]string{"command": "push", "packagesToPush": "pkgs/*.nupkg", "publishPlatformFeed": "nuget-a", "requestTimeout": "1500"}),
		installStep("DotNetCli", map[string]string{"command": "custom", "custom": "format", "arguments": "--verify-no-changes", "workingDirectory": "app"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	calls := feedCalls(t, rec)
	var argv []string
	for _, c := range calls {
		argv = append(argv, c[0])
	}
	app := filepath.Join(src, "app")
	want := []string{
		"build " + filepath.Join(app, "Api", "Api.csproj") + " -c Release",
		"build " + filepath.Join(app, "Web", "Web.csproj") + " -c Release",
		"", // test: checked below
		"publish " + filepath.Join(app, "Web", "Web.csproj") + " -c Release --output " + filepath.Join("out", "Web"),
		"", // restore: checked below
		"pack " + filepath.Join(app, "Api", "Api.csproj") + " --output " + filepath.Join(src, "pkgs") + " --no-build -p:PackageVersion=2.4.1 -p:Authors=ci -p:Owners=ci --verbosity normal",
		"nuget push " + filepath.Join(src, "pkgs", "Api.2.4.1.nupkg") + " --source push --api-key basic-auth --timeout 2",
		"format --verify-no-changes",
	}
	if len(argv) != len(want) {
		t.Fatalf("dotnet calls %q", argv)
	}
	for i, w := range want {
		if w != "" && argv[i] != w {
			t.Errorf("call %d %q, want %q", i, argv[i], w)
		}
	}
	test := argv[2]
	if !strings.HasPrefix(test, "test "+filepath.Join(app, "Api.Tests", "Api.Tests.csproj")+" --logger trx --results-directory "+filepath.Join(work, "_temp", "TestResults-")) {
		t.Errorf("test %q", test)
	}
	if got := issueTexts(f.record(2).Issues); len(got) != 1 || !strings.Contains(got[0], "no TRX results") {
		t.Errorf("test issues %q", got)
	}
	if fi, err := os.Stat(filepath.Join(src, "out", "Web.zip")); err != nil || fi.Size() == 0 {
		t.Errorf("publish zip: %v", err)
	}
	gone(t, filepath.Join(src, "out", "Web"))
	restore := calls[4]
	if !strings.HasPrefix(restore[0], "restore --configfile "+filepath.Join(work, "_temp", "nuget-")) || !strings.HasSuffix(restore[0], " --verbosity minimal") {
		t.Errorf("restore %q", restore[0])
	}
	wantLines(t, "restore", restore, "NuGetPackageSourceCredentials_feed=Username=token;Password=nuget-tok-a")
	push := calls[6]
	if strings.Contains(push[0], "nuget-tok-a") {
		t.Errorf("the push command line exposes the token: %q", push[0])
	}
	wantLines(t, "push", push, "NuGetPackageSourceCredentials_push=Username=token;Password=nuget-tok-a",
		`    <add key="push" value="https://feeds.example/nuget/a/v3/index.json" />`)
	if !strings.HasPrefix(push[1], filepath.Join(work, "_temp", "nuget-")) {
		t.Errorf("push ran in %s, not beside its config", push[1])
	}
	gone(t, push[1])
	if calls[7][1] != app {
		t.Errorf("custom ran in %s", calls[7][1])
	}

	// A .nuspec cannot be packed with dotnet; a cloud connection never reaches the agent.
	for _, in := range []map[string]string{
		{"command": "pack", "packagesToPack": "app/*.nuspec;app/Api/Api.csproj"},
		{"command": "pack", "packagesToPack": "app/None/*.csproj"},
		{"command": "push", "packagesToPush": "pkgs/*.nupkg", "nuGetFeedType": "external", "publishFeedCredentials": "reg"},
	} {
		writeTree(t, src, map[string]string{"app/Lib.nuspec": "<package />"})
		f := &fakeReports{}
		runInWork(t, f, work, feedMessage(nil, installStep("DotNetCli", in)))
		wantResults(t, f, protocol.Failed)
	}
}

// TestPushSourceKey: a feed's push credential travels in the environment, not on the command
// line, so the key is the "basic-auth" stand-in; nuget.org is the exception, since its API key
// goes in a header no environment variable sets.
func TestPushSourceKey(t *testing.T) {
	for _, c := range []struct {
		name, url, token, wantKey string
	}{
		{"token feed", "https://feeds.example/nuget/a/v3/index.json", "nuget-tok-a", "basic-auth"},
		{"basic-auth feed", "https://nuget.partner.example/v3/index.json", "", "basic-auth"},
		{"nuget.org v3", "https://api.nuget.org/v3/index.json", "org-key", "org-key"},
		{"nuget.org push url", "https://www.nuget.org/api/v2/package", "org-key", "org-key"},
	} {
		s := &stepRun{temp: t.TempDir()}
		feed := &protocol.Connection{URL: c.url, Auth: protocol.ConnectionAuth{Token: c.token}}
		if c.token == "" {
			feed.Auth = protocol.ConnectionAuth{Username: "pusher", Password: "nuget-pass-b"}
		}
		_, env, cleanup, key, err := pushSource(s, feed)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		cleanup()
		if key != c.wantKey {
			t.Errorf("%s: key %q, want %q", c.name, key, c.wantKey)
		}
		if len(env) != 1 || !strings.HasPrefix(env[0], nugetCredPrefix+nugetPushSource+"=") {
			t.Errorf("%s: env %q", c.name, env)
		}
		if c.token != "" && c.wantKey == "basic-auth" && !strings.Contains(env[0], c.token) {
			t.Errorf("%s: the token is not in the environment: %q", c.name, env)
		}
	}
}

// TestConnectionsInput: a comma-separated input yields each connection in order; one the job
// did not receive, or of another kind, fails.
func TestConnectionsInput(t *testing.T) {
	s := &stepRun{j: &job{msg: &jobMessage{Connections: map[string]protocol.Connection{
		"a": {Kind: "package-feed", URL: "https://a"}, "b": {Kind: "package-feed", URL: "https://b"}, "r": {Kind: "registry"}}}},
		inputs: map[string]string{"one": " a , b ,", "bad": "a,r", "none": ""}}
	cs, err := s.connections("one", "package-feed")
	if err != nil || len(cs) != 2 || cs[0].URL != "https://a" || cs[1].URL != "https://b" {
		t.Fatalf("%+v, %v", cs, err)
	}
	if _, err := s.connections("bad", "package-feed"); err == nil || !strings.Contains(err.Error(), "connection 'r'") {
		t.Errorf("bad: %v", err)
	}
	if cs, err := s.connections("none", "package-feed"); cs != nil || err != nil {
		t.Errorf("none: %+v, %v", cs, err)
	}
}
