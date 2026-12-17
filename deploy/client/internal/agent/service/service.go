// SPDX-License-Identifier: Apache-2.0

// Package service installs the agent as a service that starts at boot: an SCM service on Windows,
// a systemd unit on Linux (R22, KTD12) and a launchd agent of the build user on macOS. The
// definitions are plain data built here, so tests on any system can check them.
package service

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"minzo.dev/minzo/internal/agent/product"
)

// Name is the default service name on every system, and the Windows Event Log source: the product
// name, minzo for an agent installed as minzo-client.
var Name = product.Name

// Brand is the product name in the service's display name and description: the server's
// application name, which `service install` sets from agent.json through SetBrand.
var Brand = "Minzo"

// SetBrand sets Brand from the server's application name, which an admin types: control characters
// are dropped, so a newline cannot add a directive to the root-owned unit, and % is doubled, so
// systemd does not read it as a specifier. A name left empty keeps the current Brand.
func SetBrand(name string) {
	b := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			return -1
		}
		return r
	}, name)
	if b = strings.TrimSpace(b); b != "" {
		Brand = strings.ReplaceAll(b, "%", "%%")
	}
}

// writtenBy marks a unit or plist this agent wrote; install and uninstall refuse to replace or
// remove a file without it, so a product name such as docker never takes over another service.
const writtenBy = " service install`"

// InstanceName is the service name of a self-contained install (ADR 0066): <product>.<pool>.<name>.
// Pool and agent names are already restricted to [A-Za-z0-9._-] by the registration rules, so the
// join is a legal systemd unit name, launchd label and Windows service name with no escaping, and
// the install scripts build the same string the same way.
func InstanceName(pool, name string) string { return Name + "." + pool + "." + name }

// Signal is a request to the running agent from its console or its service manager (KTD18).
type Signal int

const (
	// SignalStop is a stop: the first lets the current job end, the second kills it.
	SignalStop Signal = iota + 1
	// SignalKill kills the current job at once.
	SignalKill
)

// Windows is the SCM service definition.
var Windows = struct {
	Account          string
	Args             []string
	DelayedAutoStart bool
	// Recovery: restart after RestartDelay, Restarts times, counting reset after ResetPeriod.
	// Non-crash failures, such as exit 3 when the secret is refused, do not restart.
	RestartDelay time.Duration
	Restarts     int
	ResetPeriod  time.Duration
	EventSource  string
}{
	Account:          "LocalSystem",
	Args:             []string{"run"},
	DelayedAutoStart: true,
	RestartDelay:     5 * time.Second,
	Restarts:         3,
	ResetPeriod:      24 * time.Hour,
	EventSource:      Name,
}

// Unit returns the hardened default systemd unit for the binary at exe with the given work folder.
// deploy/client/minzo.service is this text for the defaults. Exit 3 means the secret was refused, so
// systemd does not restart it. The config folder stays read-only to the service.
func Unit(exe, work string) string { return unit(exe, work, "", "") }

// unit builds the systemd unit. With user empty it is the hardened default above: the minzo service
// account and filesystem hardening, reading the OS default config folder. With user set it is a
// self-contained install (ADR 0066): it runs as that user, drops the hardening so a step can sudo,
// and reads config from configDir, as the Azure unit does.
func unit(exe, work, user, configDir string) string {
	account := "User=" + Name + "\nGroup=" + Name
	exec := exe + " run"
	hardening := "NoNewPrivileges=true\nProtectSystem=full\nReadWritePaths=" + work + " " + filepath.Dir(exe)
	if user != "" {
		account = "User=" + user
		exec = exe + " run --config-dir " + configDir
		hardening = "WorkingDirectory=" + work
	}
	return `# SPDX-License-Identifier: Apache-2.0
#
# ` + Name + ` systemd unit, as written by ` + "`" + product.Exe() + " service install`" + `.
[Unit]
Description=` + Brand + ` agent (pull-based pipeline runner)
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=simple
` + account + `
ExecStart=` + exec + `
Restart=on-failure
RestartSec=5
RestartPreventExitStatus=3
# First signal: finish the current step and report; second signal: kill the process tree.
KillMode=mixed
KillSignal=SIGTERM
TimeoutStopSec=300
` + hardening + `

[Install]
WantedBy=multi-user.target
`
}

// Systemd installs the Linux service. Its fields are the system it acts on, so tests can use
// temporary folders and fake commands.
type Systemd struct {
	Exe, Work, Config string
	// User is the account the self-contained install (ADR 0066) runs as; empty is the hardened
	// default, which creates and runs as the minzo system user.
	User string
	// SvcName is the unit name without .service; empty means the default Name.
	SvcName string
	// UnitPath is where the unit is written, normally /etc/systemd/system/minzo.service.
	UnitPath string
	// SELinux says the host has SELinux on, so Install labels the program for systemd.
	SELinux bool
	// Command runs a program and returns its error.
	Command func(name string, args ...string) error
	// Lookup returns the uid and gid of a user, or an error when it does not exist.
	Lookup func(name string) (uid, gid int, err error)
}

func (s Systemd) svcName() string {
	if s.SvcName != "" {
		return s.SvcName
	}
	return Name
}

// errNoSystemd explains what to do on a host without systemd.
var errNoSystemd = errors.New("this host has no systemd tools; run `" + product.Exe() + " run` under your own supervisor instead")

func (s Systemd) run(name string, args ...string) error {
	err := s.Command(name, args...)
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: %w", name, errNoSystemd)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// Install creates the minzo user when missing, gives it the work folder and agent.key,
// writes the unit and reloads systemd. It never adds the user to other groups (AS11). Running it
// again updates the unit. The config folder and agent.json stay owned by root: install runs as
// root and reads the work path from agent.json, so the service account must not be able to change
// it.
func (s Systemd) Install() error {
	if err := s.ours(); err != nil {
		return err
	}
	if s.SELinux {
		// SELinux forbids systemd to start a program labelled as a home file (203/EXEC). The folder gets
		// the label too: a self-update's new file takes its folder's label. chcon prints why it fails,
		// which must not stop an install that may work without it.
		_ = s.run("chcon", "-t", "bin_t", filepath.Dir(s.Exe), s.Exe)
	}
	if s.User != "" {
		return s.installSelfContained()
	}
	if uid, _, err := s.Lookup(Name); err == nil && uid == 0 {
		return fmt.Errorf("the service account %s is root; the agent will not run jobs as root", Name)
	}
	if _, _, err := s.Lookup(Name); err != nil {
		if err := s.run("useradd", "--system", "--home-dir", s.Work, "--no-create-home", "--shell", "/usr/sbin/nologin", Name); err != nil {
			return err
		}
	}
	uid, gid, err := s.Lookup(Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Work, 0o750); err != nil {
		return err
	}
	// Lchown: a link planted in the work folder is changed itself, never its target.
	for _, p := range []string{s.Work, filepath.Join(s.Config, "credentials.json"), filepath.Join(s.Config, "agent.key"), filepath.Join(s.Config, "env.json"), filepath.Join(s.Config, ".env")} {
		if err := os.Lchown(p, uid, gid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.WriteFile(s.UnitPath, []byte(Unit(s.Exe, s.Work)), 0o644); err != nil {
		return err
	}
	return s.run("systemctl", "daemon-reload")
}

// installSelfContained writes a unit that runs as the installing user (ADR 0066). The whole folder
// is the user's, so it creates no system account; it gives the user the work folder and the config
// files, in case configure ran as root, then writes the unit and reloads. Lchown: a planted link is
// changed itself, never its target.
func (s Systemd) installSelfContained() error {
	uid, gid, err := s.Lookup(s.User)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Work, 0o750); err != nil {
		return err
	}
	for _, p := range []string{s.Work, s.Config, filepath.Join(s.Config, "agent.json"), filepath.Join(s.Config, "credentials.json"), filepath.Join(s.Config, "agent.key"), filepath.Join(s.Config, "env.json"), filepath.Join(s.Config, ".env")} {
		if err := os.Lchown(p, uid, gid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.WriteFile(s.UnitPath, []byte(unit(s.Exe, s.Work, s.User, s.Config)), 0o644); err != nil {
		return err
	}
	return s.run("systemctl", "daemon-reload")
}

// ours refuses a unit file at UnitPath that this agent did not write.
func (s Systemd) ours() error {
	b, err := os.ReadFile(s.UnitPath)
	if err != nil || strings.Contains(string(b), writtenBy) {
		return nil
	}
	return fmt.Errorf("%s exists and was not written by the agent; it will not replace or remove another service", s.UnitPath)
}

// Uninstall stops and removes the unit. A missing unit is not an error.
func (s Systemd) Uninstall() error {
	if _, err := os.Stat(s.UnitPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := s.ours(); err != nil {
		return err
	}
	if err := s.run("systemctl", "disable", "--now", s.svcName()); err != nil {
		return err
	}
	if err := os.Remove(s.UnitPath); err != nil {
		return err
	}
	return s.run("systemctl", "daemon-reload")
}

// Status prints `systemctl status` for the unit to the console. systemctl exits non-zero for a
// stopped or missing unit, but it has already printed the status, so only a host with no systemd
// tools is reported as an error.
func (s Systemd) Status() error {
	if err := s.run("systemctl", "--no-pager", "status", s.svcName()); errors.Is(err, errNoSystemd) {
		return err
	}
	return nil
}

// Start, Stop and Restart drive the unit through systemctl; each needs root for a system unit.
func (s Systemd) Start() error   { return s.run("systemctl", "start", s.svcName()) }
func (s Systemd) Stop() error    { return s.run("systemctl", "stop", s.svcName()) }
func (s Systemd) Restart() error { return s.run("systemctl", "restart", s.svcName()) }

// Plist returns the launchd property list of the macOS LaunchAgent that runs the binary at exe
// with the config folder config and the PATH path, writing its standard error to log. launchd
// sends SIGTERM, then SIGKILL after ExitTimeOut, so a running job gets its stop grace. ProcessType
// Interactive keeps macOS from throttling builds as background work.
// shortcut: launchd cannot spare one exit code, so exit 3 (secret refused) restarts the agent once a
// minute instead of stopping it; wrap run in a script that sleeps on exit 3 if the server's log
// fills (TD-210)
func Plist(exe, config, path, log string) string { return plist(exe, config, path, log, Name) }

// plist builds the launchd property list with the given label; Plist uses the default Name, a
// self-contained install (ADR 0066) its per-agent InstanceName.
func plist(exe, config, path, log, label string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- SPDX-License-Identifier: Apache-2.0. ` + xmlText(Name) + ` launchd agent, as written by ` + "`" + product.Exe() + " service install`" + `. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlText(label) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlText(exe) + `</string>
		<string>run</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>MZ_AGENT_CONFIG_DIR</key>
		<string>` + xmlText(config) + `</string>
		<key>PATH</key>
		<string>` + xmlText(path) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>60</integer>
	<key>ExitTimeOut</key>
	<integer>300</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardErrorPath</key>
	<string>` + xmlText(log) + `</string>
</dict>
</plist>
`
}

func xmlText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Launchd installs the macOS LaunchAgent. It runs in the GUI session of the user who installs it,
// where Xcode finds that user's keychains and simulators. Its fields are the system it acts on,
// so tests can use temporary folders and fake commands.
type Launchd struct {
	Exe, Config, Path string
	// Name is the plist Label and the launchd service name; empty means the default Name.
	Name string
	// PlistPath is where the plist is written, normally ~/Library/LaunchAgents/minzo.plist,
	// and Log the agent's log, normally ~/Library/Logs/minzo.log.
	PlistPath, Log string
	// Domain is the user's launchd domain, gui/<uid>.
	Domain string
	// Command runs a program and returns its error.
	Command func(name string, args ...string) error
}

func (l Launchd) label() string {
	if l.Name != "" {
		return l.Name
	}
	return Name
}

// Install writes the plist and loads it, which starts the agent. Running it again replaces a
// loaded agent: launchctl bootstrap refuses a label that is loaded, so it is booted out first.
func (l Launchd) Install() error {
	if err := l.ours(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.PlistPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(l.PlistPath, []byte(plist(l.Exe, l.Config, l.Path, l.Log, l.label())), 0o644); err != nil {
		return err
	}
	_ = l.Command("launchctl", "bootout", l.Domain+"/"+l.label()) // fails when it is not loaded
	if err := l.Command("launchctl", "bootstrap", l.Domain, l.PlistPath); err != nil {
		return fmt.Errorf("launchctl bootstrap %s %s: %w", l.Domain, l.PlistPath, err)
	}
	return nil
}

// ours refuses a plist at PlistPath that this agent did not write.
func (l Launchd) ours() error {
	b, err := os.ReadFile(l.PlistPath)
	if err != nil || strings.Contains(string(b), writtenBy) {
		return nil
	}
	return fmt.Errorf("%s exists and was not written by the agent; it will not replace or remove another agent", l.PlistPath)
}

// Uninstall stops the agent and removes the plist. A missing plist is not an error.
func (l Launchd) Uninstall() error {
	if _, err := os.Stat(l.PlistPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := l.ours(); err != nil {
		return err
	}
	_ = l.Command("launchctl", "bootout", l.Domain+"/"+l.label()) // fails when it is not loaded
	return os.Remove(l.PlistPath)
}

// target is the launchd service target, gui/<uid>/<label>.
func (l Launchd) target() string { return l.Domain + "/" + l.label() }

// Status prints `launchctl print` for the agent. launchctl exits non-zero when the agent is not
// loaded, but it has printed either way, so Status never returns that as an error.
func (l Launchd) Status() error {
	_ = l.Command("launchctl", "print", l.target())
	return nil
}

// Start, Stop and Restart drive the loaded LaunchAgent. kickstart starts it, -k restarts it, and
// kill sends SIGTERM so the agent gets its stop grace.
func (l Launchd) Start() error   { return l.Command("launchctl", "kickstart", l.target()) }
func (l Launchd) Stop() error    { return l.Command("launchctl", "kill", "SIGTERM", l.target()) }
func (l Launchd) Restart() error { return l.Command("launchctl", "kickstart", "-k", l.target()) }
