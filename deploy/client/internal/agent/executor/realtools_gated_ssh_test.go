// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool run of SshCommand@1 and SshFileCopy@1 against an OpenSSH server named by the
// environment, with the real OpenSSH client of the test image:
//   GATED_SSH_HOST      host name of the server, port 22
//   GATED_SSH_KEY_B64   base64 of an encrypted private key of user deploy, passphrase real-pass-7
//   GATED_SSH_HOSTKEY   base64 of the server's ssh-ed25519 public host key line (type and key)
// User deploy's password is pw-real-1.

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestRealSsh(t *testing.T) {
	host := os.Getenv("GATED_SSH_HOST")
	if host == "" {
		t.Skip("GATED_SSH_HOST is not set")
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GATED_SSH_KEY_B64"))
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := base64.StdEncoding.DecodeString(os.Getenv("GATED_SSH_HOSTKEY"))
	if err != nil {
		t.Fatal(err)
	}
	pinned := host + " " + strings.TrimSpace(string(hostKey))
	wrong := host + " ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	msg := func(steps ...map[string]any) map[string]any {
		m := fakeMessage(steps...)
		m["connections"] = map[string]protocol.Connection{
			"key":   {Kind: "ssh", URL: "ssh://" + host, Auth: protocol.ConnectionAuth{Username: "deploy", PrivateKey: string(key), Passphrase: "real-pass-7", KnownHosts: pinned}},
			"pw":    {Kind: "ssh", URL: "ssh://" + host + ":22", Auth: protocol.ConnectionAuth{Username: "deploy", Password: "pw-real-1"}},
			"wrong": {Kind: "ssh", URL: "ssh://" + host, Auth: protocol.ConnectionAuth{Username: "deploy", Password: "pw-real-1", KnownHosts: wrong}},
			"badpw": {Kind: "ssh", URL: "ssh://" + host, Auth: protocol.ConnectionAuth{Username: "deploy", Password: "nope", KnownHosts: pinned}},
		}
		return m
	}
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	for _, p := range []string{"site/index.html", "site/css/app.css", "site/.hidden", "deploy.sh"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(src, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, p), []byte("echo script-ran-with \"$@\"\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeReports{}
	runInWork(t, f, work, msg(
		installStep("SshCommand", map[string]string{"sshEndpoint": "key", "commands": "echo hello-$(whoami)\nmkdir -p /tmp/up/old && touch /tmp/up/old/x /tmp/up/.keep"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "pw", "runOptions": "script", "scriptPath": "deploy.sh", "args": "a 'b c'"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "pw", "runOptions": "inline", "inline": "echo inline-$0-ok", "interpreterCommand": "/bin/sh"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "pw", "sourceFolder": "site", "contents": "**/*.css", "targetFolder": "/tmp/up", "cleanTargetFolder": "true"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "key", "sourceFolder": "site", "targetFolder": "/tmp/up/site", "cleanTargetFolder": "true"}),
		installStep("SshFileCopy", map[string]string{"sshEndpoint": "pw", "sourceFolder": "site", "targetFolder": "/tmp/up/site", "overwrite": "false"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "key", "commands": "cd /tmp/up && find . | sort | tr '\\n' ' ' && echo; ls ci-ssh-* ~/ci-ssh-* 2>/dev/null; true"}),
		installStep("SshCommand", map[string]string{"sshEndpoint": "wrong", "commands": "echo should-not-run"}, "condition", "always()"),
		installStep("SshCommand", map[string]string{"sshEndpoint": "badpw", "commands": "echo should-not-run"}, "condition", "always()"),
	))
	for i := 1; i <= 9; i++ {
		t.Logf("step %d %s %q\n%s", i, f.record(i).Result, issueTexts(f.record(i).Issues), strings.Join(f.stepOutput(t, i), "\n"))
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	for _, c := range []struct {
		seq  int
		want string
	}{
		{1, "hello-deploy"},
		{2, "script-ran-with a b c"},
		{3, "inline-ci-ssh-"},
		{6, "Skipping index.html"},
		{7, ". ./.keep ./css ./css/app.css ./site ./site/.hidden ./site/css ./site/css/app.css ./site/index.html "},
	} {
		if !hasLine(t, f, c.seq, c.want) {
			t.Errorf("step %d lacks %q", c.seq, c.want)
		}
	}
	if issueWith(f, 1, "not pinned") || !issueWith(f, 2, "not pinned") {
		t.Errorf("pin warnings: %q %q", issueTexts(f.record(1).Issues), issueTexts(f.record(2).Issues))
	}
	only := func(seq int, text string) bool {
		return slices.ContainsFunc(f.stepOutput(t, seq), func(l string) bool { return strings.HasPrefix(l, text) })
	}
	if only(7, "ci-ssh-") || only(8, "should-not-run") || only(9, "should-not-run") {
		t.Error("a script was left, or a step ran that should not have")
	}
	for i := 1; i <= 9; i++ {
		for _, l := range f.stepOutput(t, i) {
			if strings.Contains(l, "real-pass-7") || strings.Contains(l, "pw-real-1") {
				t.Errorf("step %d logged a secret: %s", i, l)
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(work, "_temp", "ssh-*")); len(left) > 0 {
		t.Errorf("step folders left: %q", left)
	}
}
