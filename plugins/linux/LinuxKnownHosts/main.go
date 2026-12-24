// SPDX-License-Identifier: Apache-2.0

// LinuxKnownHosts adds a host key to a known_hosts file on the agent's machine, or removes a host's keys.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
