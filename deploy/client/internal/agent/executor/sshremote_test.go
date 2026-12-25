// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"minzo.dev/minzo/internal/protocol"
)

const sshTestKey = "-----BEGIN OPENSSH PRIVATE KEY-----\r\nKEYDATA-0123\r\n-----END OPENSSH PRIVATE KEY-----"

func sshMessage(steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"web01": {Kind: "ssh", URL: "ssh://web01.example:2222", Auth: protocol.ConnectionAuth{Username: "deploy",
			PrivateKey: sshTestKey, Passphrase: "key-pass-1", KnownHosts: "[web01.example]:2222 ssh-ed25519 AAAAHOSTKEY"}},
		"plain": {Kind: "ssh", URL: "ssh://plain.example", Auth: protocol.ConnectionAuth{Username: "ci", PrivateKey: sshTestKey}},
		"pw":    {Kind: "ssh", URL: "ssh://[fd00::5]", Auth: protocol.ConnectionAuth{Username: "ops", Password: "pw-secret-2"}},
		"both":  {Kind: "ssh", URL: "ssh://both.example", Auth: protocol.ConnectionAuth{Username: "x", PrivateKey: sshTestKey, Password: "both-pass-3"}},
		"reg":   {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "r", Password: "reg-pass"}},
	}
	return m
}

// sshFake reports what the step gave the fake ssh tools: the key file while it runs, the
// known_hosts it was given and whether askpass answers $WANT_SECRET.
const sshFake = `prev=
for a in "$@"; do
  if [ "$prev" = -i ]; then [ -f "$a" ] && echo "key-mode: $(stat -c %a "$a") $(tr -d '\r' < "$a" | grep -c KEYDATA)"; fi
  if [ "$prev" = -b ]; then sed 's/^/batch: /' "$a"; fi
  case "$a" in UserKnownHostsFile=*) f=${a#UserKnownHostsFile=}; f=${f#\"}; f=${f%\"}; echo "kh: $(cat "$f")";; esac
  case "$a" in GlobalKnownHostsFile=*) f=${a#GlobalKnownHostsFile=}; f=${f#\"}; f=${f%\"}; [ -f "$f" ] && echo "global-kh: $(wc -c < "$f") $(dirname "$f")";; esac
  prev=$a
done
if [ -n "$SSH_ASKPASS" ]; then
  [ "$SSH_ASKPASS_REQUIRE" = force ] && [ "$("$SSH_ASKPASS")" = "$WANT_SECRET" ] && echo askpass-ok
fi
`

func sshTools(t *testing.T, sshBody string) {
	fakeTools(t, map[string]string{
		"ssh":  sshFake + sshBody,
		"scp":  sshFake + `for a in "$@"; do src=$prev; prev=$a; done; echo "upload: $(tr '\r' R < "$src" | tr '\n' '|')"`,
		"sftp": sshFake,
	})
}

// argAfter is the argument after flag in call c.
func argAfter(c toolCall, flag string) string {
	if i := slices.Index(c.args, flag); i >= 0 && i+1 < len(c.args) {
		return c.args[i+1]
	}
	return ""
}

func sshNoSecretArgs(t *testing.T, calls []toolCall) {
	t.Helper()
	for _, c := range calls {
		for _, a := range c.args {
			if strings.Contains(a, "***") || strings.Contains(a, "key-pass-1") || strings.Contains(a, "pw-secret-2") || strings.Contains(a, "KEYDATA") {
				t.Errorf("a secret is on the command line: %q", c.args)
			}
		}
	}
}

// TestSshCommandCommands: each line is its own ssh run with the step's own config, key,
// known_hosts and askpass, the passphrase reaches ssh only through askpass, and the key is gone
// after the step.
func TestSshCommandCommands(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	sshTools(t, "")
	t.Setenv("WANT_SECRET", "key-pass-1")
	f := &fakeReports{}
	work := t.TempDir()
	runInWork(t, f, work, sshMessage(installStep("SshCommand", map[string]string{"sshEndpoint": "web01",
		"commands": "sudo systemctl restart api\n\n  systemctl is-active api  ", "readyTimeout": "1500"})))
	wantResults(t, f, protocol.Succeeded)
	calls := toolCalls(t, f, 1)
	if len(calls) != 2 {
		t.Fatalf("calls %q", calls)
	}
	for i, cmd := range []string{"sudo systemctl restart api", "systemctl is-active api"} {
		a := calls[i].args
		if a[len(a)-3] != "--" || a[len(a)-2] != "web01.example" || a[len(a)-1] != cmd {
			t.Errorf("call %d %q", i, a)
		}
		for _, o := range []string{"User=deploy", "Port=2222", "StrictHostKeyChecking=yes", "ConnectTimeout=2", "IdentitiesOnly=yes",
			"IdentityAgent=none", "BatchMode=no", "PreferredAuthentications=publickey", "NumberOfPasswordPrompts=1"} {
			if !slices.Contains(a, o) {
				t.Errorf("call %d lacks -o %s: %q", i, o, a)
			}
		}
		if a[0] != "-F" || a[1] != "none" {
			t.Errorf("call %d does not start with -F none: %q", i, a)
		}
	}
	key := argAfter(calls[0], "-i")
	for _, want := range []string{"key-mode: 600 1", "kh: [web01.example]:2222 ssh-ed25519 AAAAHOSTKEY", "askpass-ok", "global-kh: 0 " + filepath.ToSlash(filepath.Dir(key))} {
		if !hasLine(t, f, 1, want) {
			t.Errorf("no %q in %q", want, f.stepOutput(t, 1))
		}
	}
	sshNoSecretArgs(t, calls)
	if _, err := os.Stat(key); key == "" || !os.IsNotExist(err) {
		t.Errorf("key file %q: %v", key, err)
	}
	if issueWith(f, 1, "not pinned") {
		t.Errorf("pinned host warned: %q", issueTexts(f.record(1).Issues))
	}
}

// TestSshCommandFailures: the first failing line stops the run; stderr fails the step unless
// failOnStdErr is false; inputs and connections that cannot work fail before ssh runs.
func TestSshCommandFailures(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	sshTools(t, `case "$*" in *boom*) exit 3;; *stderr*) echo oops >&2;; esac`)
	f := &fakeReports{}
	work := t.TempDir()
	runInWork(t, f, work, sshMessage(
		installStep("SshCommand", map[string]string{"sshEndpoint": "plain", "commands": "echo one\nboom\necho three"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "plain", "commands": "stderr"}, "condition", "always()"),
		installStep("SshCommand", map[string]string{"sshEndpoint": "plain", "commands": "stderr", "failOnStdErr": "false"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Succeeded)
	if n := len(toolCalls(t, f, 1)); n != 2 || !issueWith(f, 1, "exited with code 3") {
		t.Errorf("%d calls, issues %q", n, issueTexts(f.record(1).Issues))
	}
	for _, c := range []struct {
		in   map[string]string
		text string
	}{
		{map[string]string{"sshEndpoint": "both", "commands": "x"}, "a private key or a password, not both"},
		{map[string]string{"sshEndpoint": "reg", "commands": "x"}, "did not receive ssh connection 'reg'"},
		{map[string]string{"sshEndpoint": "plain"}, "the input commands is required"},
		{map[string]string{"sshEndpoint": "plain", "commands": "x", "readyTimeout": "soon"}, "readyTimeout"},
		{map[string]string{"sshEndpoint": "plain", "commands": "x", "interactiveSession": "true"}, "interactiveSession"},
	} {
		failsWithMsg(t, work, sshMessage(installStep("SshCommand", c.in)), c.text)
	}
}

func failsWithMsg(t *testing.T, work string, msg map[string]any, text string) {
	t.Helper()
	f := &fakeReports{}
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, text) {
		t.Errorf("issues %q, want %q", issueTexts(f.record(1).Issues), text)
	}
}

// TestSshCommandScripts: a script file goes up with scp, LF line ends, and runs with args, then
// is deleted; an inline script runs with interpreterCommand. A password connection to an IPv6
// host answers through askpass, an unpinned host key is accepted with a warning, and remote
// logging commands run only when enableRemoteLoggingCommands is true.
func TestSshCommandScripts(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	sshTools(t, `echo '##mz[task.logissue type=warning]from the remote side'`)
	t.Setenv("WANT_SECRET", "pw-secret-2")
	f := &fakeReports{}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "12", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "12", "s", "deploy.sh"), []byte("#!/bin/sh\r\necho hi\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runInWork(t, f, work, sshMessage(
		installStep("SshCommand", map[string]string{"sshEndpoint": "pw", "runOptions": "Script", "scriptPath": "deploy.sh",
			"args": "--env prod", "interactiveKeyboardAuthentication": "true"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "plain", "runOptions": "inline", "inline": "print('x')",
			"interpreterCommand": "/usr/bin/env python3", "enableRemoteLoggingCommands": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	calls := toolCalls(t, f, 1)
	if len(calls) != 2 {
		t.Fatalf("calls %q", calls)
	}
	up, run := calls[0].args, calls[1].args
	remote := strings.TrimPrefix(up[len(up)-1], "[fd00::5]:")
	if up[0] != "-q" || !regexp.MustCompile(`^mz-ssh-[0-9]+$`).MatchString(remote) || up[len(up)-2] != "./"+remote {
		t.Fatalf("scp %q", up)
	}
	if !strings.HasPrefix(calls[0].cwd, filepath.Join(work, "_temp", "ssh-")) {
		t.Errorf("scp runs in %s, not the step's ssh folder", calls[0].cwd)
	}
	if !hasLine(t, f, 1, "upload: #!/bin/sh|echo hi|") {
		t.Errorf("uploaded %q", f.stepOutput(t, 1))
	}
	want := "chmod +x '" + remote + "' && './" + remote + "' --env prod; rc=$?; rm -f '" + remote + "'; exit $rc"
	if run[len(run)-2] != "fd00::5" || run[len(run)-1] != want {
		t.Errorf("run %q, want %q", run, want)
	}
	for _, o := range []string{"User=ops", "Port=22", "PubkeyAuthentication=no", "PreferredAuthentications=password,keyboard-interactive", "StrictHostKeyChecking=accept-new"} {
		if !slices.Contains(run, o) {
			t.Errorf("run lacks %s: %q", o, run)
		}
	}
	if slices.Contains(run, "-i") || !hasLine(t, f, 1, "askpass-ok") || !issueWith(f, 1, "host key of fd00::5 is not pinned") {
		t.Errorf("password auth: %q %q", run, issueTexts(f.record(1).Issues))
	}
	if issueWith(f, 1, "from the remote side") || !hasLine(t, f, 1, "##mz[task.logissue type=warning]from the remote side") {
		t.Errorf("remote logging command ran: %q", issueTexts(f.record(1).Issues))
	}
	sshNoSecretArgs(t, calls)

	calls = toolCalls(t, f, 2)
	run = calls[1].args
	if !strings.HasPrefix(run[len(run)-1], "/usr/bin/env python3 'mz-ssh-") || !slices.Contains(run, "BatchMode=yes") || hasLine(t, f, 2, "askpass-ok") {
		t.Errorf("inline run %q", run)
	}
	if !issueWith(f, 2, "from the remote side") {
		t.Errorf("remote logging command did not run: %q", issueTexts(f.record(2).Issues))
	}
}

// TestSshFileCopy: the matched files go up in one sftp batch that makes each folder first; clean
// and the overwrite check run as ssh commands; flattenFolders drops folders.
func TestSshFileCopy(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	sshTools(t, `case "$*" in *"find . -type f"*) echo ./sub/b.txt; echo ./other.txt;; esac`)
	t.Setenv("WANT_SECRET", "key-pass-1")
	f := &fakeReports{}
	work := t.TempDir()
	for _, p := range []string{"site/a.txt", "site/sub/b.txt", "site/sub/c.map", "site/.env"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, "12", "s", p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, "12", "s", p), []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	site := filepath.ToSlash(filepath.Join(work, "12", "s", "site"))
	runInWork(t, f, work, sshMessage(
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "contents": "**\n!**/*.map",
			"targetFolder": "/srv/app/", "cleanTargetFolder": "true"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "contents": "**/*.txt",
			"targetFolder": "~/www", "overwrite": "false"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "contents": "**/*.txt",
			"targetFolder": `D:\www`, "isWindowsOnTarget": "true", "flattenFolders": "true", "cleanTargetFolder": "true", "cleanHiddenFilesInTarget": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)

	calls := toolCalls(t, f, 1)
	if len(calls) != 2 {
		t.Fatalf("calls %q", calls)
	}
	clean := calls[0].args
	if clean[len(clean)-1] != "[ ! -d '/srv/app' ] || find '/srv/app' -mindepth 1 -maxdepth 1 ! -name '.*' -exec rm -rf -- {} +" {
		t.Errorf("clean %q", clean)
	}
	if sftp := calls[1].args; sftp[len(sftp)-1] != "web01.example" || argAfter(calls[1], "-b") == "" ||
		slices.Index(sftp, "BatchMode=no") > slices.Index(sftp, "-b") {
		t.Errorf("sftp %q", sftp)
	}
	wantBatch(t, f, 1, `-mkdir "/srv"`, `-mkdir "/srv/app"`, `-mkdir "/srv/app/sub"`,
		`put "`+site+`/.env" "/srv/app/.env"`, `put "`+site+`/a.txt" "/srv/app/a.txt"`, `put "`+site+`/sub/b.txt" "/srv/app/sub/b.txt"`)

	if calls = toolCalls(t, f, 2); len(calls) != 1 { // the listing's output is not logged
		t.Fatalf("calls %q", calls)
	}
	wantBatch(t, f, 2, `-mkdir "www"`, `put "`+site+`/a.txt" "www/a.txt"`)
	if !hasLine(t, f, 2, "Skipping sub/b.txt") {
		t.Errorf("no skip in %q", f.stepOutput(t, 2))
	}

	calls = toolCalls(t, f, 3)
	want := "if (Test-Path -LiteralPath 'D:/www') { " + psRemoveTree + "Get-ChildItem -Force -LiteralPath 'D:/www' | ForEach-Object { Remove-Tree $_ } }"
	if c := calls[0].args; decodePs(t, c[len(c)-1]) != want {
		t.Errorf("windows clean %q", decodePs(t, c[len(c)-1]))
	}
	wantBatch(t, f, 3, `-mkdir "D:"`, `-mkdir "D:/www"`, `put "`+site+`/a.txt" "D:/www/a.txt"`, `put "`+site+`/sub/b.txt" "D:/www/b.txt"`)
}

// decodePs is the script of a powershell -EncodedCommand command line.
func decodePs(t *testing.T, cmd string) string {
	t.Helper()
	enc, ok := strings.CutPrefix(cmd, "powershell -NoProfile -NonInteractive -EncodedCommand ")
	if !ok {
		t.Fatalf("not an encoded powershell command: %q", cmd)
	}
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(b)%2 != 0 {
		t.Fatalf("encoded command %q: %v", enc, err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// TestPsRemote: the script goes UTF-16LE base64 encoded, so quotes, %, & and non-ASCII names
// reach PowerShell as written, and hidden adds -Force to the folder's own listing only.
func TestPsRemote(t *testing.T) {
	dir := `D:/a 'b' ‘c’ 50% & "d" é`
	got := decodePs(t, psRemote(dir, psRemoveTree+"Get-ChildItem -LiteralPath %s | ForEach-Object { Remove-Tree $_ }", true))
	q := `'D:/a ''b'' ‘‘c’’ 50% & "d" é'`
	if got != "if (Test-Path -LiteralPath "+q+") { "+psRemoveTree+"Get-ChildItem -Force -LiteralPath "+q+" | ForEach-Object { Remove-Tree $_ } }" {
		t.Errorf("script %q", got)
	}
}

// TestPsQuote: every character PowerShell reads as a single quote is doubled.
func TestPsQuote(t *testing.T) {
	if got := psQuote("it's ‘a’ ‚b‛ \"c\" $d"); got != "'it''s ‘‘a’’ ‚‚b‛‛ \"c\" $d'" {
		t.Errorf("psQuote %s", got)
	}
}

func wantBatch(t *testing.T, f *fakeReports, seq int, want ...string) {
	t.Helper()
	var got []string
	for _, l := range f.stepOutput(t, seq) {
		if b, ok := strings.CutPrefix(l, "batch: "); ok {
			got = append(got, b)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("step %d batch %q, want %q", seq, got, want)
	}
}

// TestSshFileCopyFailures: no match, a clean of the home folder, two files flattened onto one
// name and a failed upload fail the step; no match without failOnEmptySource succeeds.
func TestSshFileCopyFailures(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	fakeTools(t, map[string]string{"ssh": "", "sftp": "exit 1"})
	work := t.TempDir()
	for _, p := range []string{"a/x.txt", "b/x.txt"} {
		if err := os.MkdirAll(filepath.Join(work, "12", "s", filepath.Dir(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, "12", "s", p), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeReports{}
	runInWork(t, f, work, sshMessage(installStep("SshFileCopy", map[string]string{"sshEndpoint": "plain", "contents": "*.none"})))
	wantResults(t, f, protocol.Succeeded)
	for _, c := range []struct {
		in   map[string]string
		text string
	}{
		{map[string]string{"sshEndpoint": "plain", "contents": "*.none", "failOnEmptySource": "true"}, "no file under"},
		{map[string]string{"sshEndpoint": "plain", "targetFolder": "~", "cleanTargetFolder": "true"}, "refusing to clean"},
		{map[string]string{"sshEndpoint": "plain", "targetFolder": "/", "cleanTargetFolder": "true"}, "refusing to clean"},
		{map[string]string{"sshEndpoint": "plain", "flattenFolders": "true"}, "would both be copied"},
		{map[string]string{"sshEndpoint": "plain", "targetFolder": "/srv"}, "exited with code 1"},
	} {
		failsWithMsg(t, work, sshMessage(installStep("SshFileCopy", c.in)), c.text)
	}
}

// TestSshFileCopySameContent: with overwrite, one ssh command reads the SHA-256 of each target
// file, here by running it in a folder standing in for the remote home; a file of the same
// content is skipped, one that differs or is missing goes up, and changed says whether sftp ran.
// A Windows target hashes with Get-FileHash in an encoded script.
func TestSshFileCopySameContent(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	home := t.TempDir()
	t.Setenv("REMOTE_HOME", home)
	sshTools(t, `case "$*" in *mz-sum*|*EncodedCommand*) for a; do last=$a; done; echo "sum-cmd: $last" >&2;; esac
case "$*" in *mz-sum*) cd "$REMOTE_HOME" && sh -c "$last";; esac`)
	t.Setenv("WANT_SECRET", "key-pass-1")
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s", "site"), map[string]string{"a.txt": "same", "-it's.txt": "same too", "sub/b.txt": "new", "c.txt": "c"})
	writeTree(t, filepath.Join(home, "www"), map[string]string{"a.txt": "same", "-it's.txt": "same too", "sub/b.txt": "old"})
	site := filepath.ToSlash(filepath.Join(work, "12", "s", "site"))
	f := &fakeReports{}
	req := runInWork(t, f, work, sshMessage(
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "targetFolder": "~/www"}, "name", "up"),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "contents": "a.txt\n-it's.txt",
			"targetFolder": "~/www"}, "name", "same"),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "web01", "sourceFolder": "site", "contents": "a.txt",
			"targetFolder": `D:\www`, "isWindowsOnTarget": "true"}, "name", "win"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantBatch(t, f, 1, `-mkdir "www"`, `-mkdir "www/sub"`, `put "`+site+`/c.txt" "www/c.txt"`, `put "`+site+`/sub/b.txt" "www/sub/b.txt"`)
	for _, want := range []string{"Skipping a.txt: it has the same content in www", "Skipping -it's.txt: it has the same content in www",
		"Copying 2 files to www on web01.example, skipped 2 with the same content and 0 that exist"} {
		if !hasLine(t, f, 1, want) {
			t.Errorf("no %q in %q", want, f.stepOutput(t, 1))
		}
	}
	if hasLine(t, f, 1, "No such file") || hasLine(t, f, 1, "cannot open") {
		t.Errorf("the missing c.txt logged an error: %q", f.stepOutput(t, 1))
	}
	wantBatch(t, f, 2)
	if !hasLine(t, f, 2, "Copied no files to www on web01.example: skipped 2 with the same content") {
		t.Errorf("step 2 %q", f.stepOutput(t, 2))
	}
	var script string
	for _, l := range f.stepOutput(t, 3) {
		if c, ok := strings.CutPrefix(l, "sum-cmd: "); ok {
			script = decodePs(t, c)
		}
	}
	if want := "if (Test-Path -LiteralPath 'D:/www') { foreach ($f in @('a.txt')) { $p = Join-Path 'D:/www' $f; " +
		"if (Test-Path -LiteralPath $p -PathType Leaf) { 'mz-sum:' + (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash } else { 'mz-sum:-' } } }"; script != want {
		t.Errorf("windows script %q, want %q", script, want)
	}
	wantBatch(t, f, 3, `-mkdir "D:"`, `-mkdir "D:/www"`, `put "`+site+`/a.txt" "D:/www/a.txt"`)
	out := outputsOf(t, req)
	for step, want := range map[string]string{"up": "true", "same": "false", "win": "true"} {
		if out[step+".changed"] != want {
			t.Errorf("%s.changed = %q, want %q (outputs %v)", step, out[step+".changed"], want, out)
		}
	}
}

// TestSameOnRemoteBatches: many names go in several checksum commands, each under sumBatch,
// and for a Windows target under cmd.exe's 8191 characters.
func TestSameOnRemoteBatches(t *testing.T) {
	needSh(t)
	newFakeTask(t)
	sshTools(t, `for a; do last=$a; done; echo "len: ${#last}" >&2`)
	work := t.TempDir()
	files := map[string]string{}
	for i := range 400 {
		files[strings.Repeat("n", 40)+strconv.Itoa(i)+".txt"] = "x"
	}
	writeTree(t, filepath.Join(work, "12", "s", "site"), files)
	f := &fakeReports{}
	runInWork(t, f, work, sshMessage(
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "plain", "sourceFolder": "site", "targetFolder": "/srv"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "plain", "sourceFolder": "site", "targetFolder": `D:\srv`, "isWindowsOnTarget": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	for seq, limit := range map[int]int{1: sumBatch + 500, 2: 8191} {
		n := 0
		for _, l := range f.stepOutput(t, seq) {
			if v, ok := strings.CutPrefix(l, "len: "); ok {
				if c, _ := strconv.Atoi(v); c > limit {
					t.Errorf("step %d: a checksum command of %d characters", seq, c)
				}
				n++
			}
		}
		if n < 3 {
			t.Errorf("step %d: %d checksum commands for 400 names", seq, n)
		}
	}
}
