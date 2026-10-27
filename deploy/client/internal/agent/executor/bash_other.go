// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import "os/exec"

// BashPath returns the bash the script tasks run and the bash capability reports: bash on PATH.
func BashPath() (string, error) {
	return exec.LookPath("bash")
}

// setCmdLine is Windows only; a command line is an argument list elsewhere.
func setCmdLine(*exec.Cmd, string) {}
