// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func t33Message(steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"mvn-a":   {Kind: "package-feed", URL: "https://feeds.example/maven/a/", Auth: protocol.ConnectionAuth{Token: "mvn-tok-a"}},
		"mvn-b":   {Kind: "package-feed", URL: "https://maven.partner.example/repo", Auth: protocol.ConnectionAuth{Username: "deployer", Password: "mvn-<pass>&b"}},
		"py-a":    {Kind: "package-feed", URL: "https://feeds.example/pypi/a/simple/", Auth: protocol.ConnectionAuth{Token: "py-tok-a"}},
		"py-b":    {Kind: "package-feed", URL: "https://pypi.partner.example/simple", Auth: protocol.ConnectionAuth{Username: "ci", Password: "p@ss:w/rd b"}},
		"cargo-a": {Kind: "package-feed", URL: "https://crates.example/index/", Auth: protocol.ConnectionAuth{Token: "cargo-tok-a"}},
		"cargo-b": {Kind: "package-feed", URL: "sparse+https://other.example/api/", Auth: protocol.ConnectionAuth{Username: "u", Password: "cargo-pass-b"}},
		"reg":     {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "r", Password: "reg-pass"}},
	}
	return m
}

func needSh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the steps run sh")
	}
}

func failsWith(t *testing.T, work string, task string, in map[string]string, text string) {
	t.Helper()
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(installStep(task, in)))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, text) {
		t.Errorf("%s %v: issues %q, want %q", task, in, issueTexts(f.record(1).Issues), text)
	}
}

// TestMavenFeedAuth: the user's settings.xml gets a server per connection, an entry of the same
// id replaced and everything else kept, readable by the user only while the job runs; the job
// end puts back the file and its mode.
func TestMavenFeedAuth(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	settings := filepath.Join(home, ".m2", "settings.xml")
	orig := `<?xml version="1.0"?>
<settings xmlns="http://maven.apache.org/SETTINGS/1.0.0">
  <!-- </servers> in a comment -->
  <localRepository>/cache/m2</localRepository>
  <servers>
    <server>
      <id>mvn-a</id>
      <username>old</username>
    </server>
    <server><id>keep</id><username>k</username></server>
  </servers>
</settings>
`
	writeTree(t, filepath.Dir(settings), map[string]string{"settings.xml": orig})
	if err := os.Chmod(settings, 0o644); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("MavenFeedAuth", map[string]string{"mavenServiceConnections": "mvn-a, mvn-b"}),
		fakeStep(map[string]string{"sh": `cat "$HOME/.m2/settings.xml"; stat -c 'mode=%a' "$HOME/.m2/settings.xml"`}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	out := f.stepOutput(t, 2)
	wantLines(t, "settings", out, "  <localRepository>/cache/m2</localRepository>", "    <server><id>keep</id><username>k</username></server>",
		"      <id>mvn-a</id>", "      <username>token</username>", "      <password>***</password>",
		"      <id>mvn-b</id>", "      <username>deployer</username>", "      <password>***</password>", "mode=600")
	if hasLine(t, f, 2, "<username>old</username>") {
		t.Errorf("the old mvn-a entry was kept: %q", out)
	}
	if got := readFile(t, settings); got != orig {
		t.Errorf("settings.xml after the job:\n%s", got)
	}
	if fi, _ := os.Stat(settings); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode after the job %v", fi.Mode())
	}

	// feedConnection: the ids of artifactsFeeds; a file that was not there is removed again.
	os.RemoveAll(filepath.Dir(settings))
	f = &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("MavenFeedAuth", map[string]string{"feedConnection": "mvn-b", "artifactsFeeds": "internal,shared", "mavenServiceConnections": "mvn-a"}),
		fakeStep(map[string]string{"sh": `cat "$HOME/.m2/settings.xml"`}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "new settings", f.stepOutput(t, 2), "<settings>", "      <id>internal</id>", "      <id>shared</id>", "      <username>deployer</username>")
	if hasLine(t, f, 2, "<id>mvn-a</id>") || !issueWith(f, 1, "mavenServiceConnections was ignored") {
		t.Errorf("mavenServiceConnections was used: %q %q", f.stepOutput(t, 2), issueTexts(f.record(1).Issues))
	}
	gone(t, settings)

	failsWith(t, work, "MavenFeedAuth", map[string]string{"artifactsFeeds": "internal"}, "needs feedConnection")
	failsWith(t, work, "MavenFeedAuth", map[string]string{"mavenServiceConnections": "mvn-a,reg"}, "connection 'reg'")
}

// TestMavenSettings: entries go into <servers>, which is made where it is missing or empty; an
// entry change accepts is replaced where it stands, or removed with its line; a byte order mark
// is kept and another encoding refused.
func TestMavenSettings(t *testing.T) {
	e := "<server><id>x</id></server>"
	add := "    " + e + "\n"
	repl := func(id, _ string) (string, bool) { return e, id == "x" }
	drop := func(id, _ string) (string, bool) { return "", id == "x" }
	for _, c := range []struct {
		old       string
		change    func(id, raw string) (string, bool)
		add, want string
	}{
		{"", nil, add, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<settings>\n  <servers>\n" + add + "  </servers>\n</settings>\n"},
		{"<settings>\n  <offline>true</offline>\n</settings>\n", nil, add, "<settings>\n  <offline>true</offline>\n  <servers>\n" + add + "  </servers>\n</settings>\n"},
		{"<settings><servers/></settings>", nil, add, "<settings><servers>\n" + add + "  </servers></settings>"},
		{"<settings/>", nil, add, "<settings>\n  <servers>\n" + add + "  </servers>\n</settings>"},
		{"<settings><servers><server><id> x </id><username>u</username></server></servers></settings>", repl, "", "<settings><servers>" + e + "</servers></settings>"},
		{"<settings><profiles><profile><servers><server><id>x</id></server></servers></profile></profiles></settings>", repl, add,
			"<settings><profiles><profile><servers><server><id>x</id></server></servers></profile></profiles>  <servers>\n" + add + "  </servers>\n</settings>"},
		{"<settings>\n  <servers>\n    <server><id>x</id></server>\r\n    <server><id>y</id></server>\n  </servers>\n</settings>\n", drop, "",
			"<settings>\n  <servers>\n    <server><id>y</id></server>\n  </servers>\n</settings>\n"},
		{"<settings><servers><server><id>y</id></server><server><id>x</id></server></servers></settings>", drop, "",
			"<settings><servers><server><id>y</id></server></servers></settings>"},
		{"\ufeff<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<settings/>", nil, add,
			"\ufeff<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<settings>\n  <servers>\n" + add + "  </servers>\n</settings>"},
	} {
		got, err := mavenSettings(c.old, c.change, c.add)
		if err != nil || got != c.want {
			t.Errorf("%q:\ngot  %q, %v\nwant %q", c.old, got, err, c.want)
		}
	}
	for old, want := range map[string]string{"<settings><servers>": "EOF", "<project/>": "no <settings>",
		`<?xml version="1.0" encoding="ISO-8859-1"?><settings/>`: "only UTF-8"} {
		if _, err := mavenSettings(old, nil, add); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", old, err, want)
		}
	}
}

// TestMavenFeedAuthSharedFile: another agent under the same user edits settings.xml while the
// job runs; the job end takes out only this job's entries, puts back the one it replaced, keeps
// the other agent's entry and the byte order mark, and leaves the file readable by the user only
// while it holds another job's entry. A file the job made is kept while another entry is in it.
func TestMavenFeedAuthSharedFile(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	settings := filepath.Join(home, ".m2", "settings.xml")
	head := "\ufeff<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<settings>\n  <servers>\n"
	own := "    <server><id>mvn-a</id><username>own</username></server>\n"
	other := "    <server><id>other</id><password>theirs</password></server>\n"
	tail := "  </servers>\n</settings>\n"
	writeTree(t, filepath.Dir(settings), map[string]string{"settings.xml": head + own + tail})
	if err := os.Chmod(settings, 0o644); err != nil {
		t.Fatal(err)
	}
	addOther := fakeStep(map[string]string{"sh": `sed -i 's#^  </servers>#` + strings.TrimSuffix(other, "\n") + `\n  </servers>#' "$HOME/.m2/settings.xml"`})
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(installStep("MavenFeedAuth", map[string]string{"mavenServiceConnections": "mvn-a,mvn-b"}), addOther))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got, want := readFile(t, settings), head+own+other+tail; got != want {
		t.Errorf("settings.xml after the job:\n%q\nwant\n%q", got, want)
	}
	if fi, _ := os.Stat(settings); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode after the job %v", fi.Mode())
	}
	if entries, _ := os.ReadDir(filepath.Dir(settings)); len(entries) != 1 {
		t.Errorf("files beside settings.xml: %v", entries)
	}

	os.RemoveAll(filepath.Dir(settings))
	f = &fakeReports{}
	runInWork(t, f, work, t33Message(installStep("MavenFeedAuth", map[string]string{"mavenServiceConnections": "mvn-b"}), addOther))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got, want := readFile(t, settings), "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<settings>\n  <servers>\n"+other+tail; got != want {
		t.Errorf("made settings.xml after the job:\n%q\nwant\n%q", got, want)
	}

	writeTree(t, filepath.Dir(settings), map[string]string{"settings.xml": `<?xml version="1.0" encoding="ISO-8859-1"?>` + "\n<settings/>\n"})
	failsWith(t, work, "MavenFeedAuth", map[string]string{"mavenServiceConnections": "mvn-a"}, "only UTF-8 can be edited")
}

// TestGradleFeedAuth: the build files' URLs on the connection's host get its credentials through
// an auth file the init script reads; a second run adds to it; the script goes at the job end.
func TestGradleFeedAuth(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	gh := t.TempDir()
	t.Setenv("GRADLE_USER_HOME", gh)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		"settings.gradle":  `pluginManagement { repositories { maven { url 'https://feeds.example/maven/a/' } } }`,
		"build.gradle":     `repositories { mavenCentral(); maven { url = uri("https://repo.maven.apache.org/maven2") }; maven { url "https://feeds.example/maven/libs" } }`,
		"app/x.gradle.kts": `repositories { maven { url = uri("https://FEEDS.example/maven/kts/") } }`,
	})
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("GradleFeedAuth", map[string]string{"feedConnection": "mvn-a", "pluginToolVersion": "1.0.0"}),
		installStep("GradleFeedAuth", map[string]string{"feedConnection": "mvn-b", "buildFiles": "app/x.gradle.kts\nbuild.gradle",
			"repositoryUrl": "https://maven.partner.example/repo/"}),
		fakeStep(map[string]string{"sh": `cat "$GRADLE_FEED_AUTH_FILE"; ls "$GRADLE_USER_HOME/init.d"; stat -c 'mode=%a' "$GRADLE_FEED_AUTH_FILE"`}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	out := f.stepOutput(t, 3)
	auth := out[0]
	for _, w := range []string{`"https://feeds.example/maven/a":{"password":"***","username":"token"}`,
		`"https://feeds.example/maven/libs":{"password":"***","username":"token"}`,
		`"https://maven.partner.example/repo":{"password":"***","username":"deployer"}`} {
		if !strings.Contains(auth, w) {
			t.Errorf("auth file %s has no %s", auth, w)
		}
	}
	if strings.Contains(auth, "apache") || strings.Contains(auth, "kts") {
		t.Errorf("auth file %s", auth)
	}
	if len(out) != 3 || !strings.HasPrefix(out[1], "feed-auth-") || out[2] != "mode=600" {
		t.Errorf("init.d and mode %q", out)
	}
	if !issueWith(f, 1, "pluginToolVersion has no effect") {
		t.Errorf("step 1 issues %q", issueTexts(f.record(1).Issues))
	}
	gone(t, filepath.Join(gh, "init.d", out[1]))

	// A listed file's URLs on the host; a missing listed file fails; no URL is no work.
	f = &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("GradleFeedAuth", map[string]string{"feedConnection": "mvn-a", "buildFiles": "app/x.gradle.kts"}),
		fakeStep(map[string]string{"sh": `cat "$GRADLE_FEED_AUTH_FILE"`}),
		installStep("GradleFeedAuth", map[string]string{"repositoryUrl": "  "}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "kts", f.stepOutput(t, 2), `{"https://feeds.example/maven/kts":{"password":"***","username":"token"}}`)
	failsWith(t, work, "GradleFeedAuth", map[string]string{"feedConnection": "mvn-a", "buildFiles": "missing.gradle"}, "read buildFiles")
	failsWith(t, work, "GradleFeedAuth", map[string]string{"repositoryUrl": "https://feeds.example/maven/a/"}, "feedConnection is required")
}

// TestPipFeedAuth: the index URLs carry the credentials, escaped, and reach later steps' pip as
// PIP_INDEX_URL and PIP_EXTRA_INDEX_URL; the log masks them.
func TestPipFeedAuth(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	work := t.TempDir()
	dump := filepath.Join(t.TempDir(), "env")
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("PipFeedAuth", map[string]string{"artifactFeeds": "py-a", "pythonDownloadServiceConnections": "py-b,mvn-a"}),
		fakeStep(map[string]string{"env": "PIP_INDEX_URL PIP_EXTRA_INDEX_URL",
			"sh": `printf '%s\n%s\n' "$PIP_INDEX_URL" "$PIP_EXTRA_INDEX_URL" > '` + dump + `'`}),
		installStep("PipFeedAuth", map[string]string{"feedConnection": "py-b", "feedUrl": "https://feeds.example/pypi/shared/simple/", "onlyAddExtraIndex": "true"}),
		fakeStep(map[string]string{"env": "PIP_INDEX_URL PIP_EXTRA_INDEX_URL"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "env", strings.Split(readFile(t, dump), "\n"), "https://__token__:py-tok-a@feeds.example/pypi/a/simple/",
		"https://ci:p%40ss%3Aw%2Frd%20b@pypi.partner.example/simple https://__token__:mvn-tok-a@feeds.example/maven/a/")
	wantLines(t, "masked", f.stepOutput(t, 2), "PIP_INDEX_URL=https://__token__:***@feeds.example/pypi/a/simple/",
		"PIP_EXTRA_INDEX_URL=https://ci:***@pypi.partner.example/simple https://__token__:***@feeds.example/maven/a/")
	// onlyAddExtraIndex leaves the index of the earlier run; the extra indexes are replaced.
	wantLines(t, "second run", f.stepOutput(t, 4), "PIP_INDEX_URL=https://__token__:***@feeds.example/pypi/a/simple/",
		"PIP_EXTRA_INDEX_URL=https://ci:***@feeds.example/pypi/shared/simple/")

	failsWith(t, work, "PipFeedAuth", map[string]string{"feedConnection": "py-a"}, "set together")
	failsWith(t, work, "PipFeedAuth", map[string]string{"feedConnection": "py-a", "feedUrl": "https://x.example/", "artifactFeeds": "py-b"}, "cannot be combined with artifactFeeds")
	failsWith(t, work, "PipFeedAuth", map[string]string{"artifactFeeds": "reg"}, "connection 'reg'")
}

// TestTwineFeedAuth: a .pypirc of the user's own in Agent.TempDirectory with a section per
// target, named in PYPIRC_PATH; a later run replaces it.
func TestTwineFeedAuth(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("TwineFeedAuth", map[string]string{"artifactFeed": "py-a", "pythonUploadServiceConnection": "py-b"}),
		fakeStep(map[string]string{"env": "PYPIRC_PATH", "sh": `cat "$PYPIRC_PATH"; stat -c 'mode=%a' "$PYPIRC_PATH"`}),
		installStep("TwineFeedAuth", map[string]string{"feedConnection": "py-b", "feedUrl": "https://feeds.example/pypi/shared/upload/"}),
		fakeStep(map[string]string{"env": "PYPIRC_PATH", "sh": `cat "$(PYPIRC_PATH)"`}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	first := envLine(t, f, 2, "PYPIRC_PATH")
	if !strings.HasPrefix(first, filepath.Join(work, "_temp", "pypirc-")) {
		t.Errorf("PYPIRC_PATH %s", first)
	}
	wantLines(t, ".pypirc", f.stepOutput(t, 2), "[distutils]", "index-servers =", "    py-a", "    py-b", "[py-a]",
		"repository = https://feeds.example/pypi/a/simple/", "username = __token__", "password = ***", "[py-b]",
		"repository = https://pypi.partner.example/simple", "username = ci", "mode=600")
	wantLines(t, "second", f.stepOutput(t, 4), "    py-b", "repository = https://feeds.example/pypi/shared/upload/")
	if hasLine(t, f, 4, "[py-a]") || envLine(t, f, 4, "PYPIRC_PATH") == first {
		t.Errorf("second run %q", f.stepOutput(t, 4))
	}
	gone(t, first)
	failsWith(t, work, "TwineFeedAuth", map[string]string{"feedUrl": "https://x.example/"}, "set together")
}

// TestCargoFeedAuth: each registry of the config gets a token variable, by connection URL or by
// name; the config file is never written.
func TestCargoFeedAuth(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	cfg := `[registry]
default = "corp"

[registries]
corp = { index = "sparse+https://crates.example/index" }
"other-reg" = { index = 'sparse+https://other.example/api/', credential-provider = "cargo:token" }

[registries.my-libs]
index = "sparse+https://crates.example/index/"

[net]
index = "https://ignored.example/"
`
	writeTree(t, src, map[string]string{".cargo/config.toml": cfg})
	f := &fakeReports{}
	vars := "CARGO_REGISTRIES_MY_LIBS_CREDENTIAL_PROVIDER CARGO_REGISTRY_CREDENTIAL_PROVIDER CARGO_REGISTRIES_CORP_TOKEN CARGO_REGISTRIES_MY_LIBS_TOKEN CARGO_REGISTRIES_OTHER_REG_TOKEN CARGO_REGISTRY_TOKEN"
	dump := filepath.Join(t.TempDir(), "env")
	runInWork(t, f, work, t33Message(
		installStep("CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml", "cargoServiceConnections": "cargo-a,cargo-b"}),
		fakeStep(map[string]string{"env": vars, "sh": `echo "$CARGO_REGISTRIES_OTHER_REG_TOKEN" > '` + dump + `'`}),
		installStep("CargoFeedAuth", map[string]string{"configFile": "$(Build.SourcesDirectory)/.cargo/config.toml", "feedConnection": "cargo-b", "registryNames": "corp, crates-io"}),
		fakeStep(map[string]string{"env": vars}),
		installStep("CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantLines(t, "by URL", f.stepOutput(t, 2), "CARGO_REGISTRIES_CORP_TOKEN=***", "CARGO_REGISTRIES_MY_LIBS_TOKEN=***", "CARGO_REGISTRIES_MY_LIBS_CREDENTIAL_PROVIDER=cargo:token",
		"CARGO_REGISTRIES_OTHER_REG_TOKEN=Basic ***", "CARGO_REGISTRY_TOKEN unset")
	if got, want := strings.TrimSpace(readFile(t, dump)), "Basic "+base64.StdEncoding.EncodeToString([]byte("u:cargo-pass-b")); got != want {
		t.Errorf("token %q, want %q", got, want)
	}
	wantLines(t, "by name", f.stepOutput(t, 4), "CARGO_REGISTRIES_CORP_TOKEN=Basic ***", "CARGO_REGISTRY_TOKEN=Basic ***", "CARGO_REGISTRY_CREDENTIAL_PROVIDER=cargo:token")
	if !issueWith(f, 5, "no credential input") {
		t.Errorf("step 5 issues %q", issueTexts(f.record(5).Issues))
	}
	if readFile(t, filepath.Join(src, ".cargo", "config.toml")) != cfg {
		t.Errorf("configFile changed")
	}

	failsWith(t, work, "CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml", "cargoServiceConnections": "py-a"}, "no registry of")
	failsWith(t, work, "CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml", "feedConnection": "cargo-a", "registryNames": "net"}, "declares no registry 'net'")
	failsWith(t, work, "CargoFeedAuth", map[string]string{"configFile": ".cargo/missing.toml", "cargoServiceConnections": "cargo-a"}, "read configFile")
	failsWith(t, work, "CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml", "feedConnection": "cargo-a", "registryNames": "corp",
		"cargoServiceConnections": "cargo-b"}, "cannot be combined")
}

// TestPodInstall: pod repo update when asked, then pod install with the project folder, in the
// working folder; a failing pod fails the step and stops it.
func TestPodInstall(t *testing.T) {
	newFakeTask(t)
	rec := recTool(t, "pod", "true", `case "$*" in *broken*) exit 1;; esac`)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"ios/Podfile": "", "broken/Podfile": ""})
	f := &fakeReports{}
	runInWork(t, f, work, t33Message(
		installStep("PodInstall", map[string]string{"workingDirectory": "ios", "forceRepoUpdate": "true", "projectDirectory": "ios/App"}),
		installStep("PodInstall", map[string]string{}),
		installStep("PodInstall", map[string]string{"workingDirectory": "broken", "projectDirectory": "broken", "forceRepoUpdate": "false"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	calls := feedCalls(t, rec)
	ios := filepath.Join(src, "ios")
	want := [][2]string{{"repo update", ios}, {"install --project-directory=" + filepath.Join(src, "ios", "App"), ios}, {"install", src},
		{"install --project-directory=" + filepath.Join(src, "broken"), filepath.Join(src, "broken")}}
	if len(calls) != len(want) {
		t.Fatalf("pod calls %q", calls)
	}
	for i, w := range want {
		if calls[i][0] != w[0] || calls[i][1] != w[1] {
			t.Errorf("call %d %q, want %q", i, calls[i][:2], w)
		}
	}
	if !hasLine(t, f, 1, "pod repo update") {
		t.Errorf("no command line: %q", f.stepOutput(t, 1))
	}
}
