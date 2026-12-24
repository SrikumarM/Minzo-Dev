// SPDX-License-Identifier: Apache-2.0

// LinuxHostname sets the host name of the agent's machine: /etc/hostname, the kernel's name and,
// when asked, the 127.0.1.1 line of /etc/hosts.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, system{
			kernel:   os.Hostname,
			lookPath: exec.LookPath,
			run:      runTool,
			isRoot:   func() bool { return os.Geteuid() == 0 },
		})
	})
}

// runTool runs a tool without a shell; a failure carries the tool's output.
func runTool(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
