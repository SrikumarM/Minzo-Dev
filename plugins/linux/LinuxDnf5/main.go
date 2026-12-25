// SPDX-License-Identifier: Apache-2.0

// LinuxDnf5 installs, upgrades and removes packages with dnf5. It shares its work with LinuxDnf
// (plugins/linux/LinuxDnf/dnfcore) and always runs dnf5.
package main

import (
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore"
)

var options = dnfcore.Options{Task: "LinuxDnf5"}

func main() {
	task.Main(func(r *task.Run) error { return dnfcore.Run(r, dnfcore.Machine(), options) })
}
