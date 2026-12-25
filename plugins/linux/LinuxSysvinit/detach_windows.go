// SPDX-License-Identifier: Apache-2.0

package main

import "os/exec"

// detach does nothing: this task runs on Linux only, and builds for Windows just so the repository's checks pass.
func detach(*exec.Cmd) {}
