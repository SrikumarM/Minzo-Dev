// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// errRoot explains that the macOS service belongs to a user's session.
var errRoot = errors.New("run service install as the user the agent runs as, not as root: on macOS it is a LaunchAgent of that user")

// Install installs and starts the LaunchAgent for the binary at exe, with the plist label name
// (empty for the default). user is ignored: on macOS the agent always runs as the current user.
func Install(exe, work, config, name, user string) error {
	if os.Geteuid() == 0 {
		return errRoot
	}
	config, err := filepath.Abs(config)
	if err != nil {
		return err
	}
	l, err := system(exe, config, name)
	if err != nil {
		return err
	}
	return l.Install()
}

// Uninstall stops and removes the LaunchAgent named name (empty for the default).
func Uninstall(config, name string) error {
	l, err := system("", config, name)
	if err != nil {
		return err
	}
	return l.Uninstall()
}

// Status, Start, Stop and Restart drive the already-installed LaunchAgent named name (empty for the
// default).
func Status(name string) error  { return launchctl(name, Launchd.Status) }
func Start(name string) error   { return launchctl(name, Launchd.Start) }
func Stop(name string) error    { return launchctl(name, Launchd.Stop) }
func Restart(name string) error { return launchctl(name, Launchd.Restart) }

func launchctl(name string, fn func(Launchd) error) error {
	l, err := system("", "", name)
	if err != nil {
		return err
	}
	return fn(l)
}

func system(exe, config, name string) (Launchd, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Launchd{}, err
	}
	label := name
	if label == "" {
		label = Name
	}
	return Launchd{Exe: exe, Config: config, Name: name, Path: os.Getenv("PATH"),
		PlistPath: filepath.Join(home, "Library", "LaunchAgents", label+".plist"),
		Log:       filepath.Join(home, "Library", "Logs", label+".log"),
		Domain:    "gui/" + strconv.Itoa(os.Getuid()),
		Command: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		}}, nil
}

// IsService is always false on macOS, where launchd runs the agent as a plain foreground process.
func IsService() bool { return false }

// RunService runs fn as a Windows service; it is not used on macOS.
func RunService(string, func(<-chan Signal, *slog.Logger) int) int { return 1 }
