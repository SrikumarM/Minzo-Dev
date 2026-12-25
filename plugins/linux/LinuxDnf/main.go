// SPDX-License-Identifier: Apache-2.0

// LinuxDnf installs, upgrades and removes packages with dnf 4, or with dnf5 where dnf is dnf5 or
// useBackend asks for it. The work is in dnfcore, which LinuxDnf5 shares.
package main

import (
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore"
)

var options = dnfcore.Options{Task: "LinuxDnf", Backends: true}

func main() {
	task.Main(func(r *task.Run) error { return dnfcore.Run(r, dnfcore.Machine(), options) })
}
