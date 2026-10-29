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

// Install installs and starts the LaunchAgent for the binary at exe.
func Install(exe, work, config string) error {
	if os.Geteuid() == 0 {
		return errRoot
	}
	config, err := filepath.Abs(config)
	if err != nil {
		return err
	}
	l, err := system(exe, config)
	if err != nil {
		return err
	}
	return l.Install()
}

// Uninstall stops and removes the LaunchAgent.
func Uninstall() error {
	l, err := system("", "")
	if err != nil {
		return err
	}
	return l.Uninstall()
}

func system(exe, config string) (Launchd, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Launchd{}, err
	}
	return Launchd{Exe: exe, Config: config, Path: os.Getenv("PATH"),
		PlistPath: filepath.Join(home, "Library", "LaunchAgents", Name+".plist"),
		Log:       filepath.Join(home, "Library", "Logs", Name+".log"),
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
func RunService(func(<-chan Signal, *slog.Logger) int) int { return 1 }
