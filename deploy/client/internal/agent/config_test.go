// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// prepareDir runs PrepareDir, and skips the test on Windows when the shell may not set the
// folder's owner and ACL: access denied, or ERROR_INVALID_OWNER (1307).
func prepareDir(t *testing.T, dir string) {
	t.Helper()
	err := PrepareDir(dir)
	if err != nil && runtime.GOOS == "windows" && (errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.Errno(1307))) {
		// shortcut: needs an elevated shell on Windows, run it on the Windows end-to-end runner (TD-13)
		t.Skip("PrepareDir needs an elevated shell on Windows:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conf")
	prepareDir(t, dir)
	c := Config{URL: "https://ci.example.internal", AgentID: 7, Name: "web-01", Pool: "p", Work: "/w",
		Capabilities: map[string]string{"docker": "no"}, HeartbeatSeconds: 10, PollWaitSeconds: 30}
	for _, secret := range []string{"mzs_one", "mzs_two"} { // the second save replaces the first
		if err := save(dir, c, Credentials{Secret: secret}); err != nil {
			t.Fatal(err)
		}
	}
	got, cr, err := Load(dir)
	if err != nil || got.AgentID != 7 || got.Capabilities["docker"] != "no" || cr.Secret != "mzs_two" {
		t.Fatalf("loaded %+v %+v, %v", got, cr, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(dir, CredentialsFile)); st.Mode().Perm() != 0o600 {
			t.Fatalf("credentials.json mode %v", st.Mode().Perm())
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	if _, _, err := Load(t.TempDir()); err == nil {
		t.Fatal("loading an empty folder succeeded")
	}
}

// TestPrepareDir covers AS10: a folder that cannot be written fails before registration.
func TestPrepareDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	if err := PrepareDir(file); err == nil {
		t.Fatal("a regular file passed as the config folder")
	}
	if err := PrepareDir(filepath.Join(file, "below")); err == nil {
		t.Fatal("a folder below a file passed")
	}

	// configure runs as root in a work folder the service account owns: a link planted under the
	// old probe name must not be followed, so the file it points at keeps its content.
	dir, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, []byte("keep"), 0o644)
	if err := os.Symlink(target, filepath.Join(dir, ".write-check")); err != nil {
		t.Skip("cannot create links here:", err)
	}
	prepareDir(t, dir)
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatalf("PrepareDir wrote through a planted link: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".write-check-*")); len(left) != 0 {
		t.Fatalf("probe files left: %v", left)
	}
}

func TestCleanWork(t *testing.T) {
	work := t.TempDir()
	for _, p := range []string{"_temp/a/b.sh", "_spool/7.jsonl", "1/s/keep.txt"} {
		p = filepath.Join(work, p)
		os.MkdirAll(filepath.Dir(p), 0o750)
		os.WriteFile(p, nil, 0o600)
	}
	if err := CleanWork(work); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"_temp", "_spool"} {
		if left, _ := os.ReadDir(filepath.Join(work, d)); len(left) != 0 {
			t.Fatalf("%s not emptied: %v", d, left)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "1/s/keep.txt")); err != nil {
		t.Fatal("a workspace file was removed")
	}
	if err := CleanWork(t.TempDir()); err != nil {
		t.Fatalf("a new work folder: %v", err)
	}
}

func TestConfigDir(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if d := ConfigDir(env(map[string]string{"MZ_AGENT_CONFIG_DIR": "/tmp/x"})); d != "/tmp/x" {
		t.Fatalf("override: %s", d)
	}
	if runtime.GOOS == "linux" && (ConfigDir(env(nil)) != "/etc/minzo" || !strings.HasSuffix(DefaultWork(), "/_work")) {
		t.Fatal("Linux defaults")
	}

	// The program's own folder counts only when it holds an agent.json, and never over the variable.
	root := t.TempDir()
	at := env(map[string]string{"ProgramData": root, "HOME": root})
	exe := filepath.Join(root, "agent")
	if err := os.Mkdir(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	if d := configDir(at, exe); d != DefaultDir(at) {
		t.Fatalf("no agent.json beside the program: %s", d)
	}
	if err := os.WriteFile(filepath.Join(exe, ConfigFile), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d := configDir(at, exe); d != exe {
		t.Fatalf("agent.json beside the program: %s", d)
	}
	if d := configDir(env(map[string]string{"MZ_AGENT_CONFIG_DIR": "/tmp/x"}), exe); d != "/tmp/x" {
		t.Fatalf("the variable over the program's folder: %s", d)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(exe, link); err == nil && (!sameFolder(exe, link) || sameFolder(exe, root)) { // Windows needs a privilege for links
		t.Fatal("sameFolder")
	}
}

// TestDescriptors pins the Windows protection of KTD11: SYSTEM and Administrators only, protected
// from inheritance, and Administrators owning the folders.
func TestDescriptors(t *testing.T) {
	if CredentialsSDDL != "D:P(A;;FA;;;SY)(A;;FA;;;BA)" || FolderSDDL != "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)" {
		t.Fatal("security descriptors differ from the plan")
	}
}

// save writes agent.json and credentials.json into dir. Each file is written to a temporary file
// that is renamed into place, and credentials.json has its final protection from its creation:
// mode 0600 on Linux and macOS, CredentialsSDDL on Windows. When the minzo user exists and this process
// may change owners, credentials.json is given to it; agent.json stays with root, which reads its
// work path during service install.
func save(dir string, c Config, cr Credentials) error {
	cb, _ := json.MarshalIndent(c, "", "  ")
	sb, _ := json.MarshalIndent(cr, "", "  ")
	if err := writeFile(dir, ConfigFile, append(cb, '\n'), false); err != nil {
		return err
	}
	if err := writeFile(dir, CredentialsFile, append(sb, '\n'), true); err != nil {
		return err
	}
	return giveToServiceUser(filepath.Join(dir, CredentialsFile))
}
