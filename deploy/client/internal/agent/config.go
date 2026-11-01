// SPDX-License-Identifier: Apache-2.0

// Package agent is the AgentHall agent's core: its files, its client of the agent API
// (docs/api/agent-protocol.md), capability detection and the heartbeat and poll loops.
package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Config is agent.json: what the agent needs to find its server, apart from its secret.
type Config struct {
	URL     string `json:"url"`
	AgentID int64  `json:"agentId"`
	PoolID  int64  `json:"poolId"`
	Name    string `json:"name"`
	Pool    string `json:"pool"`
	Work    string `json:"work"`
	// Capabilities are the --capability values given to configure. They replace detected
	// capabilities of the same name.
	Capabilities     map[string]string `json:"capabilities"`
	HeartbeatSeconds int               `json:"heartbeatSeconds"`
	PollWaitSeconds  int               `json:"pollWaitSeconds"`
	// InstallID is this install's random id, unique across servers, which labels and names the
	// containers of its container jobs. An install configured before it has none; see InstallIDOf.
	InstallID string `json:"installId,omitempty"`
}

// Credentials is credentials.json.
type Credentials struct {
	Secret     string             `json:"secret"`
	PrivateKey ed25519.PrivateKey `json:"-"`
}

// The file names in the config directory.
const (
	ConfigFile      = "agent.json"
	CredentialsFile = "credentials.json"
	EnvFile         = "env.json"
	KeyFile         = "agent.key"
)

// ServiceUser is the account the Linux service runs as.
const ServiceUser = "agenthall"

// Security descriptors applied on Windows (KTD11). The service runs as
// LocalSystem, so only SYSTEM and Administrators may read the secret or change the files the
// service reads.
const (
	// CredentialsSDDL protects credentials.json.
	CredentialsSDDL = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	// FolderSDDL is the owner and inheritable DACL of the config and work folders.
	FolderSDDL = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
)

// ConfigDir returns the config directory configure writes: CI_AGENT_CONFIG_DIR when set, else
// /etc/agenthall, %ProgramData%\agenthall, or on macOS ~/agenthall, because there the agent runs as
// the build user.
func ConfigDir(getenv func(string) string) string {
	if d := getenv("CI_AGENT_CONFIG_DIR"); d != "" {
		return d
	}
	return defaultDir(getenv, "agenthall")
}

// LoadDir returns the config directory run and service install read: ConfigDir, or the folder of an
// agent configured before the rename (/etc/ci-agent and so on, ADR 0032) while only that one has
// an agent.json.
func LoadDir(getenv func(string) string) string {
	dir := ConfigDir(getenv)
	if getenv("CI_AGENT_CONFIG_DIR") != "" {
		return dir
	}
	return loadDir(dir, defaultDir(getenv, "ci-agent"))
}

func loadDir(dir, old string) string {
	if _, err := os.Stat(filepath.Join(dir, ConfigFile)); err != nil {
		if _, err := os.Stat(filepath.Join(old, ConfigFile)); err == nil {
			return old
		}
	}
	return dir
}

func defaultDir(getenv func(string) string, name string) string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(programData(getenv), name)
	case "darwin":
		return filepath.Join(getenv("HOME"), name)
	}
	return "/etc/" + name
}

// DefaultWork returns the default work folder.
func DefaultWork(_ func(string) string) string {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "_work"
	}
	return filepath.Join(filepath.Dir(exe), "_work")
}

// ResolveWork makes a relative work path relative to the agent executable, not the caller's
// current directory. Configure stores the resulting absolute path.
func ResolveWork(work string) (string, error) {
	if filepath.IsAbs(work) {
		return filepath.Clean(work), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(filepath.Dir(exe), work))
}

func programData(getenv func(string) string) string {
	if d := getenv("ProgramData"); d != "" {
		return d
	}
	return `C:\ProgramData`
}

// Load reads agent.json and credentials.json from dir.
func Load(dir string) (Config, Credentials, error) {
	var c Config
	var cr Credentials
	if err := readJSON(filepath.Join(dir, ConfigFile), &c); err != nil {
		return c, cr, err
	}
	if key, err := ReadKey(filepath.Join(dir, KeyFile)); err == nil {
		cr.PrivateKey = key
	} else if err := readJSON(filepath.Join(dir, CredentialsFile), &cr); err != nil {
		return c, cr, err
	}
	if c.URL == "" || c.AgentID == 0 || cr.Secret == "" && len(cr.PrivateKey) == 0 {
		return c, cr, fmt.Errorf("%s is incomplete; run agenthall-client configure again", dir)
	}
	if c.InstallID != "" && !installID.MatchString(c.InstallID) {
		return c, cr, fmt.Errorf("%s: installId must be 32 lower-case hex digits", filepath.Join(dir, ConfigFile))
	}
	if !filepath.IsAbs(c.Work) { // configure stores it absolute; an older one may not have
		w, err := ResolveWork(c.Work)
		if err != nil {
			return c, cr, err
		}
		c.Work = w
	}
	return c, cr, nil
}

var installID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewInstallID returns a random install id.
func NewInstallID() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// KeptInstallID is the install id of the agent.json in dir, so configuring an install again keeps
// it, or a new one.
func KeptInstallID(dir string) string {
	var c Config
	if b, err := os.ReadFile(filepath.Join(dir, ConfigFile)); err == nil && json.Unmarshal(b, &c) == nil && installID.MatchString(c.InstallID) {
		return c.InstallID
	}
	return NewInstallID()
}

// InstallIDOf is c's install id. An install configured before install ids keeps one in the work
// folder's .install-id, made on the first call, because the agent may not rewrite agent.json.
func InstallIDOf(c Config) (string, error) {
	if c.InstallID != "" {
		return c.InstallID, nil
	}
	file := filepath.Join(c.Work, ".install-id")
	if b, err := os.ReadFile(file); err == nil {
		if id := strings.TrimSpace(string(b)); installID.MatchString(id) {
			return id, nil
		}
	}
	id := NewInstallID()
	return id, os.WriteFile(file, []byte(id+"\n"), 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w; run agenthall-client configure first", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// PrepareDir creates dir when missing, protects it (Windows) and checks that files can be
// written in it, so configure fails before it spends a registration token use (AS10).
func PrepareDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := secureDir(dir); err != nil {
		return fmt.Errorf("protect %s: %w", dir, err)
	}
	// CreateTemp opens a new random name with O_EXCL, so a planted link is never followed.
	f, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// CleanWork empties the work folder's _temp and _spool, which a job running when the agent last
// stopped may have left (KTD18). It tries both and returns what failed, such as a locked file.
func CleanWork(work string) error {
	var errs []error
	for _, d := range []string{"_temp", "_spool"} {
		dir := filepath.Join(work, d)
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, e := range entries {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// Save writes agent.json and credentials.json into dir. Each file is written to a temporary file
// that is renamed into place, and credentials.json has its final protection from its creation:
// mode 0600 on Linux and macOS, CredentialsSDDL on Windows. When the agenthall user exists and this process
// may change owners, credentials.json is given to it; agent.json stays with root, which reads its
// work path during service install.
func Save(dir string, c Config, cr Credentials) error {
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

// NewKey creates an Ed25519 private key for a new registration.
func NewKey() (ed25519.PublicKey, ed25519.PrivateKey, error) { return ed25519.GenerateKey(rand.Reader) }

// SaveKey writes agent.json and a PKCS#8 PEM private key, removing a legacy bearer credential.
func SaveKey(dir string, c Config, key ed25519.PrivateKey) error {
	cb, _ := json.MarshalIndent(c, "", "  ")
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeFile(dir, ConfigFile, append(cb, '\n'), false); err != nil {
		return err
	}
	if err := writeFile(dir, KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), true); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, CredentialsFile))
	return giveToServiceUser(filepath.Join(dir, KeyFile))
}

// ReadKey reads a PKCS#8 PEM Ed25519 private key.
func ReadKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("private key is not PEM")
	}
	v, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := v.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not Ed25519")
	}
	return key, nil
}

// SaveEnv writes the configure-time environment selected for service jobs. PATH is normally the
// only automatic entry; callers may add explicitly named non-secret variables.
func SaveEnv(dir string, env map[string]string) error {
	b, _ := json.MarshalIndent(env, "", "  ")
	if err := writeFile(dir, EnvFile, append(b, '\n'), true); err != nil {
		return err
	}
	return giveToServiceUser(filepath.Join(dir, EnvFile))
}

// ApplyEnv applies env.json when present. A missing file is compatible with older installs.
func ApplyEnv(dir string) error {
	var env map[string]string
	b, err := os.ReadFile(filepath.Join(dir, EnvFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return fmt.Errorf("%s: %w", filepath.Join(dir, EnvFile), err)
	}
	for k, v := range env {
		if strings.EqualFold(k, "CI_AGENT_CONFIG_DIR") {
			continue
		}
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

// RemoveEnv removes a previously saved configure-time environment.
func RemoveEnv(dir string) error {
	err := os.Remove(filepath.Join(dir, EnvFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func writeFile(dir, name string, data []byte, private bool) (err error) {
	tmp := filepath.Join(dir, "."+name+".tmp")
	os.Remove(tmp) // left by an interrupted run
	var f *os.File
	if private {
		f, err = createPrivate(tmp)
	} else {
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}
