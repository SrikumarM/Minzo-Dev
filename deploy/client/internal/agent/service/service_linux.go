// SPDX-License-Identifier: Apache-2.0

package service

import (
	"log/slog"
	"os"
	"os/exec"

	"github.com/batikair/pipelines/internal/agent"
)

// Install installs the service for the binary at exe.
func Install(exe, work, config string) error { return system(exe, work, config).Install() }

// Uninstall removes the service.
func Uninstall() error { return system("", "", "").Uninstall() }

func system(exe, work, config string) Systemd {
	return Systemd{Exe: exe, Work: work, Config: config, UnitPath: "/etc/systemd/system/" + Name + ".service",
		Command: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		},
		Lookup: agent.LookupUser}
}

// IsService reports whether the process runs under the Windows service manager; never on Linux,
// where systemd runs it as a plain foreground process.
func IsService() bool { return false }

// RunService runs fn as a Windows service; it is not used on Linux.
func RunService(func(<-chan Signal, *slog.Logger) int) int { return 1 }
