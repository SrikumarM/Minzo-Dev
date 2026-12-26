// SPDX-License-Identifier: Apache-2.0

package client_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The agent the stub curl serves: it logs its calls and names its service.
const stubAgent = "#!/bin/sh\n[ \"$1 $2\" = 'service name' ] && echo minzo.pool.n\nexit 0\n"

const stubCurl = `#!/bin/bash
echo "$*" >> "$CURL_LOG"
out=""; url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	-H|--proto|--proto-redir) shift 2 ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
case "$url" in
*/api/org/identity) echo '{"product":"minzo"}' ;;
*/download/minzo-client) cp "$STUB_AGENT" "$out" ;;
*/download/minzo-client.sha256) sha256sum "$STUB_AGENT" ;;
*) exit 22 ;;
esac
`

// installScript runs a copy of install-agent.sh in its own folder with stubs for root, curl, sudo,
// chown, systemctl and sleep, and returns the folder, the exit code, stderr and curl's calls.
func installScript(t *testing.T, url string, prepare func(dir string)) (string, int, string, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("install-agent.sh is a Linux script")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script, err := os.ReadFile("install-agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir, bin := t.TempDir(), t.TempDir()
	stubs := map[string]string{
		"id": "#!/bin/sh\necho 0\n", "curl": stubCurl, "sudo": "#!/bin/sh\nshift 2; exec \"$@\"\n",
		"chown": "#!/bin/sh\n", "systemctl": "#!/bin/sh\n", "sleep": "#!/bin/sh\n", "agent": stubAgent,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "install-agent.sh"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(dir)
	}
	log := filepath.Join(bin, "curl.log")
	cmd := exec.Command("bash", filepath.Join(dir, "install-agent.sh"), url, "mz_tok", "pool", "n", "")
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CURL_LOG="+log,
		"STUB_AGENT="+filepath.Join(bin, "agent"), "SUDO_USER=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	code := 0
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	return dir, code, stderr.String(), string(calls)
}

// A URL that is not https is refused before any request, so nothing is downloaded or run.
func TestInstallScriptRefusesPlainHTTP(t *testing.T) {
	for _, url := range []string{"http://ci.example", "ci.example", "ftp://ci.example"} {
		_, code, stderr, calls := installScript(t, url, nil)
		if code != 2 || calls != "" || !strings.Contains(stderr, "must start with https://") {
			t.Errorf("%s: exit %d, curl calls %q, stderr %q; want exit 2 and no request", url, code, calls, stderr)
		}
	}
}

// Every request is https only, and a link left in the agent folder never sends root's write elsewhere.
func TestInstallScriptDownload(t *testing.T) {
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("victim"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, code, stderr, calls := installScript(t, "https://ci.example", func(dir string) {
		for _, name := range []string{"minzo-client.new", "minzo-client"} {
			if err := os.Symlink(victim, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if n := strings.Count(calls, "--proto =https --proto-redir =https"); n != 3 || strings.Count(calls, "\n") != 3 {
		t.Errorf("curl calls %q, want 3, each https only", calls)
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Errorf("the link's target was written: %q", b)
	}
	fi, err := os.Lstat(filepath.Join(dir, "minzo-client"))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o755 {
		t.Errorf("minzo-client = %v, %v; want a regular file of mode 0755", fi, err)
	}
}
