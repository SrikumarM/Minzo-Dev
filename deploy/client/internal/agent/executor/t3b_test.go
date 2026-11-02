// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// recTool puts sh script name first on PATH. Each call writes its arguments, its working folder
// and what record prints to a file of its own under the returned folder, then runs after.
func recTool(t *testing.T, name, record, after string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tool is a shell script")
	}
	bin, rec := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nn=$(ls '" + rec + "' | wc -l)\n{ echo \"$*\"; pwd; " + record + "; } > '" + rec + "'/$((n+10))\n" + after + "\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return rec
}

// catCfg prints the file after curl's -K, prefixed cfg=, then its lines.
const catCfg = `cfg=$(echo "$*" | sed -n 's/.*-K \([^ ]*\).*/\1/p'); echo "cfg=$cfg"; cat "$cfg"`

func t3Message(steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"up":    {Kind: "generic", URL: "sftp://files.example/", Auth: protocol.ConnectionAuth{Username: "ci", Password: "up-pass"}},
		"tok":   {Kind: "generic", URL: "https://up.example/in", Auth: protocol.ConnectionAuth{Token: "up-tok"}},
		"ftp-a": {Kind: "generic", URL: "ftps://ftp.example:2121", Auth: protocol.ConnectionAuth{Username: "ftpuser", Password: "ftp-pass"}},
		"reg":   {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "r", Password: "reg-pass"}},
	}
	m["variables"].(map[string]string)["Build.BuildId"] = "99"
	return m
}

// noSecretArgs fails when a recorded command line holds one of the secrets.
func noSecretArgs(t *testing.T, calls [][]string, secrets ...string) {
	t.Helper()
	for _, c := range calls {
		for _, s := range secrets {
			if strings.Contains(c[0], s) {
				t.Errorf("command line %q holds %q", c[0], s)
			}
		}
	}
}

// cfgGone checks that each call's curl config was in Agent.TempDirectory and is deleted.
func cfgGone(t *testing.T, work string, calls [][]string) {
	t.Helper()
	for _, c := range calls {
		cfg := strings.TrimPrefix(c[2], "cfg=")
		if !strings.HasPrefix(cfg, filepath.Join(work, "_temp")) {
			t.Errorf("config %q is not in Agent.TempDirectory", cfg)
		}
		gone(t, cfg)
	}
}

// TestCurlUpload: one curl run per step, -T <file> <url> per file, credentials only in the -K
// config, which is deleted; no match, a wrong connection kind and a curl failure fail the step.
func TestCurlUpload(t *testing.T) {
	newFakeTask(t)
	rec := recTool(t, "curl", catCfg, `echo "curl saw pl@in-pass"; case "$*" in *broken*) exit 7;; esac`)
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t3Message(
		workStep("mkdir -p out && touch out/a.zip out/b.zip out/c.txt out/broken.bin"),
		installStep("CurlUpload", map[string]string{"files": "out/*.zip", "serviceEndpoint": "up", "remotePath": "rel/7/"}),
		installStep("CurlUpload", map[string]string{"files": "out/c.txt", "authType": "userandpass", "url": "https://reports.example/upload/",
			"username": "me", "password": "pl@in-pass", "remotePath": "", "redirectStderr": "false", "options": "--fail --retry 3"}),
		installStep("CurlUpload", map[string]string{"files": "out/c.txt", "serviceEndpoint": "tok"}),
		installStep("CurlUpload", map[string]string{"files": "none/*.zip", "serviceEndpoint": "up"}),
		installStep("CurlUpload", map[string]string{"files": "out/c.txt", "serviceEndpoint": "reg"}, "condition", "always()"),
		installStep("CurlUpload", map[string]string{"files": "out/broken.bin", "serviceEndpoint": "up"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	calls := feedCalls(t, rec)
	if len(calls) != 4 {
		t.Fatalf("curl calls %q", calls)
	}
	out := func(n string) string { return filepath.Join(wd, "out", n) }
	cfg := func(i int) string { return strings.TrimPrefix(calls[i][2], "cfg=") }
	if want := "-K " + cfg(0) + " --fail-early --ftp-create-dirs -T " + out("a.zip") + " sftp://files.example/rel/7/ -T " + out("b.zip") +
		" sftp://files.example/rel/7/ --stderr -"; calls[0][0] != want {
		t.Errorf("connection call %q, want %q", calls[0][0], want)
	}
	wantLines(t, "connection", calls[0], wd, `user = "ci:up-pass"`)
	if want := "-K " + cfg(1) + " --fail-early -T " + out("c.txt") + " https://reports.example/upload/ --fail --retry 3"; calls[1][0] != want {
		t.Errorf("inputs call %q, want %q", calls[1][0], want)
	}
	wantLines(t, "inputs", calls[1], `user = "me:pl@in-pass"`)
	if want := "-K " + cfg(2) + " --fail-early -T " + out("c.txt") + " https://up.example/in/upload/99/ --stderr -"; calls[2][0] != want {
		t.Errorf("token call %q, want %q", calls[2][0], want)
	}
	wantLines(t, "token", calls[2], `header = "Authorization: Bearer up-tok"`)
	noSecretArgs(t, calls, "up-pass", "pl@in-pass", "up-tok")
	cfgGone(t, work, calls)
	if hasLine(t, f, 3, "pl@in-pass") || !hasLine(t, f, 3, "curl saw ***") {
		t.Errorf("the input password is not masked: %q", f.stepOutput(t, 3))
	}
	if !issueWith(f, 5, "no file matches 'none/*.zip'") || !issueWith(f, 6, "generic connection 'reg'") ||
		!issueWith(f, 7, "exited with code 7") {
		t.Fatalf("issues %v / %v / %v", f.record(5).Issues, f.record(6).Issues, f.record(7).Issues)
	}
}

// fakeFtpCurl answers MLSD for /, /site/ and /site/sub/, refuses /missing/ and /locked/ with
// curl's CWD error 9, though / lists locked, and fails an upload into /down/ with 67.
const fakeFtpCurl = `case "$*" in
*MLSD*%2Fsite/sub/) echo "type=file;size=3; c.txt";;
*MLSD*%2Fsite/) printf 'type=cdir; .\r\ntype=file;size=1; a b.txt\r\ntype=dir; sub\r\n';;
*MLSD*%2Fmissing/|*MLSD*%2Flocked/) exit 9;;
*MLSD*%2F/) echo "type=dir; locked";;
esac
grep -q '%2Fdown/' "$(echo "$*" | sed -n 's/.*-K \([^ ]*\).*/\1/p')" && exit 67
exit 0`

// TestFtpTransfer: login commands and the clean listing in one session, one listing per
// subfolder, one session of deletes, then one upload session; ftps:// requires TLS, ftp:// tries
// it, implicitFTPS uses curl's ftps://.
func TestFtpTransfer(t *testing.T) {
	newFakeTask(t)
	rec := recTool(t, "curl", catCfg, fakeFtpCurl)
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t3Message(
		workStep("mkdir -p site/css && touch site/index.html site/css/x.css site/css/index.html"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "**",
			"remoteDirectory": "/site/", "preservePaths": "true", "clean": "true", "enableUtf8": "true",
			"customCmds": "SITE CHMOD 600 x\n", "trustSSL": "true"}),
		installStep("FtpTransfer", map[string]string{"credentialsOption": "inputs", "serverUrl": "ftp://plain.example", "username": "u",
			"password": "ftp-pl4in", "rootDirectory": "site", "filePatterns": "*.html\ncss/x.css", "remoteDirectory": "/missing/",
			"cleanContents": "true"}),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "**/index.html"}),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "index.html",
			"remoteDirectory": "rel/dir", "implicitFTPS": "true"}, "condition", "always()"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "index.html",
			"remoteDirectory": "/down/"}, "condition", "always()"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "tok", "rootDirectory": "site"}, "condition", "always()"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "index.html",
			"remoteDirectory": "/locked/", "clean": "true"}, "condition", "always()"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "index.html",
			"remoteDirectory": "/site//", "clean": "true"}, "condition", "always()"),
		installStep("FtpTransfer", map[string]string{"serverEndpoint": "ftp-a", "rootDirectory": "site", "filePatterns": "index.html",
			"remoteDirectory": "/", "cleanContents": "true"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded,
		protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	calls := feedCalls(t, rec)
	if len(calls) != 11 {
		t.Fatalf("curl calls %q", calls)
	}
	args := func(i int, rest string) string {
		return "--silent --show-error -K " + strings.TrimPrefix(calls[i][2], "cfg=") + " " + rest
	}
	const a = "ftp://ftp.example:2121/"
	site := filepath.Join(wd, "site")
	wantArgs := []string{
		args(0, "--ssl-reqd --insecure --request MLSD "+a+"%2Fsite/"),
		args(1, "--ssl-reqd --insecure --request MLSD "+a+"%2Fsite/sub/"),
		args(2, "--ssl-reqd --insecure --list-only "+a),
		args(3, "--ssl-reqd --insecure --ftp-create-dirs --fail-early"),
		args(4, "--ssl --request MLSD ftp://plain.example/%2Fmissing/"),
		args(5, "--ssl --request MLSD ftp://plain.example/%2F/"),
		args(6, "--ssl --ftp-create-dirs --fail-early"),
		args(7, "--ftp-create-dirs --fail-early"),
		args(8, "--ssl-reqd --ftp-create-dirs --fail-early"),
		args(9, "--ssl-reqd --request MLSD "+a+"%2Flocked/"),
		args(10, "--ssl-reqd --request MLSD "+a+"%2F/"),
	}
	for i, w := range wantArgs {
		if calls[i][0] != w {
			t.Errorf("call %d: %q, want %q", i, calls[i][0], w)
		}
	}
	user := `user = "ftpuser:ftp-pass"`
	utf8 := `quote = "*OPTS UTF8 ON"`
	wantLines(t, "login", calls[0], user, utf8, `quote = "SITE CHMOD 600 x"`)
	wantLines(t, "subfolder", calls[1], utf8)
	if slices.Contains(calls[1], `quote = "SITE CHMOD 600 x"`) || slices.Contains(calls[3], `quote = "SITE CHMOD 600 x"`) {
		t.Errorf("custom commands sent again: %q %q", calls[1], calls[3])
	}
	if got := calls[2][3:]; !slices.Equal(got, []string{user, utf8, `quote = "DELE /site/a b.txt"`, `quote = "DELE /site/sub/c.txt"`,
		`quote = "RMD /site/sub"`, `quote = "RMD /site"`}) {
		t.Errorf("deletes %q", got)
	}
	if got := calls[3][3:]; !slices.Equal(got, []string{user, utf8,
		`upload-file = "` + filepath.Join(site, "css", "index.html") + `"`, `url = "` + a + `%2Fsite/css/index.html"`,
		`upload-file = "` + filepath.Join(site, "css", "x.css") + `"`, `url = "` + a + `%2Fsite/css/x.css"`,
		`upload-file = "` + filepath.Join(site, "index.html") + `"`, `url = "` + a + `%2Fsite/index.html"`}) {
		t.Errorf("upload %q", got)
	}
	wantLines(t, "flat upload", calls[6], `user = "u:ftp-pl4in"`, `url = "ftp://plain.example/%2Fmissing/index.html"`,
		`url = "ftp://plain.example/%2Fmissing/x.css"`)
	wantLines(t, "implicit", calls[7], `url = "ftps://ftp.example:2121/rel/dir/index.html"`)
	if !hasLine(t, f, 3, "nothing to clean") {
		t.Errorf("no clean message: %q", f.stepOutput(t, 3))
	}
	noSecretArgs(t, calls, "ftp-pass", "ftp-pl4in")
	cfgGone(t, work, calls)
	if !issueWith(f, 4, "would both be uploaded to /upload/99/index.html") || !issueWith(f, 6, "curl exited with code 67") ||
		!issueWith(f, 7, "takes a user name and password") {
		t.Fatalf("issues %v / %v / %v", f.record(4).Issues, f.record(6).Issues, f.record(7).Issues)
	}
	if !issueWith(f, 8, "refused to open the remote folder /locked/") || !issueWith(f, 9, "refusing to clean the remote folder '/site//'") ||
		!issueWith(f, 10, "refusing to clean the remote folder '/'") {
		t.Fatalf("issues %v / %v / %v", f.record(8).Issues, f.record(9).Issues, f.record(10).Issues)
	}
}

// TestSshKeySetup: the key goes into a job ssh-agent through ssh-add -t <the job's time left>
// with the passphrase from the askpass script, asked once; later steps get the agent's
// variables, and a later SshKeySetup adds its key to the same agent; the known_hosts line and
// the config entry are there for the job and gone after it, with the user's own lines kept, and
// the agent is stopped once. The key has a temp name of its own, so a SecureFileDownload@1 copy
// of the same file stays. A wrong passphrase fails the step.
func TestSshKeySetup(t *testing.T) {
	newFakeTask(t)
	agents := recTool(t, "ssh-agent", ":", `case "$1" in
-s) n=$(ls "$(dirname "$0")" | grep -c pid); touch "$(dirname "$0")/pid$n"
   echo "SSH_AUTH_SOCK=/tmp/fake-$n.sock; export SSH_AUTH_SOCK;"; echo "SSH_AGENT_PID=424$n; export SSH_AGENT_PID;"; echo "echo Agent pid 424$n;";;
-k) [ -n "$SSH_AGENT_PID" ] || exit 1; echo "killed $SSH_AGENT_PID";;
esac`)
	adds := recTool(t, "ssh-add", `echo "sock=$SSH_AUTH_SOCK"; p=$("$SSH_ASKPASS" "Enter passphrase for k: "); echo "pass=$p"; "$SSH_ASKPASS" "Bad passphrase, try again for k: " >/dev/null && echo "asked twice"; cat "$3"`,
		`echo "ssh-add got $ASKPASS_SECRET"; [ "$ASKPASS_SECRET" = right-pass ] || { echo "Bad passphrase" >&2; exit 1; }`)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/inherited.sock") // the agent's own, never reused
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const oldHosts, oldConfig = "old.example ssh-rsa AAAAOLD", "Host other\n  HostName other.example\n"
	writeTree(t, sshDir, map[string]string{"known_hosts": oldHosts, "config": oldConfig})
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"deploy-key": []byte("PRIVATE KEY BYTES")}
	work := t.TempDir()
	const hostLine = "[git.example]:2222 ssh-ed25519 AAAAHOST"
	req := runInWork(t, f, work, t3Message(
		installStep("SecureFileDownload", map[string]string{"secureFile": "deploy-key"}),
		installStep("SshKeySetup", map[string]string{"knownHostsEntry": hostLine, "sshKeySecureFile": "deploy-key", "sshPassphrase": "right-pass",
			"addEntryToConfig": "true", "configHostAlias": "mirror", "configHostname": "git.example", "configUser": "git", "configPort": "2222",
			"sshPublicKey": "ssh-ed25519 AAAAPUB"}),
		fakeStep(map[string]string{"env": "SSH_AUTH_SOCK SSH_AGENT_PID", "sh": `cat "$HOME/.ssh/known_hosts" "$HOME/.ssh/config"`}),
		installStep("SshKeySetup", map[string]string{"knownHostsEntry": "other.example ssh-ed25519 AAAA2", "sshKeySecureFile": "deploy-key",
			"sshPassphrase": "right-pass"}),
		fakeStep(map[string]string{"env": "SSH_AUTH_SOCK", "sh": `test -f "$AGENT_TEMPDIRECTORY/deploy-key"`}),
		installStep("SshKeySetup", map[string]string{"knownHostsEntry": hostLine, "sshKeySecureFile": "deploy-key", "sshPassphrase": "wrong-pass"}),
		installStep("SshKeySetup", map[string]string{"knownHostsEntry": hostLine, "sshKeySecureFile": "deploy-key", "addEntryToConfig": "true"},
			"condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	if envLine(t, f, 3, "SSH_AUTH_SOCK") != "/tmp/fake-0.sock" || envLine(t, f, 3, "SSH_AGENT_PID") != "4240" || envLine(t, f, 5, "SSH_AUTH_SOCK") != "/tmp/fake-0.sock" {
		t.Errorf("later step env %q / %q", f.stepOutput(t, 3), f.stepOutput(t, 5))
	}
	addCalls := feedCalls(t, adds)
	if len(addCalls) != 3 {
		t.Fatalf("ssh-add calls %q", addCalls)
	}
	argv := strings.Fields(addCalls[0][0])
	key := argv[len(argv)-1]
	if life, _ := strconv.Atoi(argv[1]); len(argv) != 3 || argv[0] != "-t" || life < 3800 || life > 3900 ||
		!strings.HasPrefix(key, filepath.Join(work, "_temp", "sshkey-")) {
		t.Errorf("ssh-add %q, want -t <about 65 minutes> <a key of its own>", addCalls[0][0])
	}
	wantLines(t, "step 3", f.stepOutput(t, 3), "old.example ssh-rsa AAAAOLD", hostLine, "Host mirror", "  HostName git.example",
		"  User git", "  Port 2222", `  IdentityFile "`+key+`"`, "Host other")
	wantLines(t, "ssh-add", addCalls[0], "sock=/tmp/fake-0.sock", "pass=right-pass", "PRIVATE KEY BYTES")
	wantLines(t, "ssh-add again", addCalls[1], "sock=/tmp/fake-0.sock", "pass=right-pass")
	wantLines(t, "ssh-add wrong", addCalls[2], "sock=/tmp/fake-0.sock", "pass=wrong-pass")
	if slices.Contains(addCalls[0], "asked twice") {
		t.Error("the askpass script answered twice")
	}
	if hasLine(t, f, 2, "right-pass") || !hasLine(t, f, 2, "ssh-add got ***") || !hasLine(t, f, 4, "ssh-agent an earlier step started") {
		t.Errorf("step output %q / %q", f.stepOutput(t, 2), f.stepOutput(t, 4))
	}
	if !issueWith(f, 7, "configHostAlias and configHostname are required") {
		t.Errorf("issues %v", f.record(7).Issues)
	}
	// After the job: the one agent stopped, the user's files as they were, the key gone.
	var kills []string
	for _, c := range feedCalls(t, agents) {
		kills = append(kills, c[0])
	}
	if !slices.Equal(kills, []string{"-s", "-k"}) {
		t.Errorf("ssh-agent calls %q, job issues %v", feedCalls(t, agents), req.Issues)
	}
	for name, want := range map[string]string{"known_hosts": oldHosts, "config": oldConfig} {
		if b, _ := os.ReadFile(filepath.Join(sshDir, name)); string(b) != want {
			t.Errorf("%s after the job: %q, want %q", name, b, want)
		}
	}
	gone(t, key)
	if len(req.Issues) != 0 {
		t.Errorf("job issues %v", req.Issues)
	}
}

// TestSshKeySetupAgentGone: an agent that is gone when the job ends, as the Windows Job Object
// kill leaves it, is no warning; one that answers but cannot be stopped is.
func TestSshKeySetupAgentGone(t *testing.T) {
	for _, tc := range []struct {
		list string
		warn bool
	}{{"exit 2", false}, {"exit 0", true}} {
		recTool(t, "ssh-agent", ":", `case "$1" in
-s) echo "SSH_AUTH_SOCK=/tmp/gone.sock; export SSH_AUTH_SOCK;"; echo "SSH_AGENT_PID=4999; export SSH_AGENT_PID;";;
-k) echo "kill: No such process" >&2; exit 1;;
esac`)
		recTool(t, "ssh-add", ":", `case "$1" in -l) `+tc.list+`;; esac`)
		t.Setenv("HOME", t.TempDir())
		f := newArtifactReports(t)
		f.secureFiles = map[string][]byte{"k": []byte("KEY")}
		req := runInWork(t, f, t.TempDir(), t3Message(installStep("SshKeySetup", map[string]string{"knownHostsEntry": "h ssh-ed25519 AAAA",
			"sshKeySecureFile": "k"})))
		wantResults(t, f, protocol.Succeeded)
		if got := slices.ContainsFunc(req.Issues, func(is protocol.Issue) bool { return strings.Contains(is.Message, "could not be stopped") }); got != tc.warn {
			t.Errorf("ssh-add -l %s: job issues %v", tc.list, req.Issues)
		}
	}
}

// TestMySqlScriptRun: the password goes only into the option file given first; a file or inline
// SQL is run with source; a client failure fails the step.
func TestMySqlScriptRun(t *testing.T) {
	newFakeTask(t)
	rec := recTool(t, "mysql", `opt=$(echo "$1" | sed 's/--defaults-extra-file=//'); echo "opt=$opt"; cat "$opt"
for a; do case "$a" in "source "*) echo "sql:"; cat "${a#source }";; esac; done`, `case "$*" in *"-u fail"*) exit 1;; esac`)
	work := t.TempDir()
	f := &fakeReports{}
	runInWork(t, f, work, t3Message(
		workStep("mkdir -p db && echo 'select 1;' > db/m.sql"),
		installStep("MySqlScriptRun", map[string]string{"SqlFile": "db/m.sql", "DatabaseName": "orders", "SqlUsername": "deploy",
			"SqlPassword": `p"w\d`, "SqlAdditionalArguments": "--connect-timeout=10"}),
		installStep("MySqlScriptRun", map[string]string{"TaskNameSelector": "inlinesqltask", "SqlInline": "select 2;", "ServerName": "db.example",
			"SqlUsername": "u", "SqlPassword": "inline-pass"}),
		installStep("MySqlScriptRun", map[string]string{"SqlFile": "db/m.sql", "SqlUsername": "fail", "SqlPassword": "x-pass"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	calls := feedCalls(t, rec)
	if len(calls) != 3 {
		t.Fatalf("mysql calls %q", calls)
	}
	opt := func(i int) string { return strings.TrimPrefix(calls[i][2], "opt=") }
	if want := "--defaults-extra-file=" + opt(0) + " -h localhost -u deploy -D orders --connect-timeout=10 -e source " +
		filepath.Join(wd, "db", "m.sql"); calls[0][0] != want {
		t.Errorf("file call %q, want %q", calls[0][0], want)
	}
	wantLines(t, "file", calls[0], "[client]", `password="p\"w\\d"`, "select 1;")
	if !strings.HasPrefix(calls[1][0], "--defaults-extra-file="+opt(1)+" -h db.example -u u -e source "+filepath.Join(work, "_temp")) {
		t.Errorf("inline call %q", calls[1][0])
	}
	wantLines(t, "inline", calls[1], `password="inline-pass"`, "select 2;")
	for i, c := range calls {
		if !strings.HasPrefix(opt(i), filepath.Join(work, "_temp")) {
			t.Errorf("option file %q is not in Agent.TempDirectory", opt(i))
		}
		gone(t, opt(i))
		if strings.Contains(c[0], "pass") || strings.Contains(c[0], `p"w`) {
			t.Errorf("command line %q holds the password", c[0])
		}
	}
	if !issueWith(f, 4, "exited with code 1") {
		t.Fatalf("issues %v", f.record(4).Issues)
	}
}
