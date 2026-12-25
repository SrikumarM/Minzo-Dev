// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os/exec"
	"time"

	"minzo.dev/plugins/internal/cmdrun"
)

type winRunner struct{}

func open() runner { return winRunner{} }

func (winRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Run runs dsc without counting a change: run records the change for set, and a test is no change.
// A configuration that installs software can take long; the job's own timeout still applies.
func (winRunner) Run(c cmdrun.Cmd) (cmdrun.Result, error) {
	c.Timeout = 4 * time.Hour
	return cmdrun.Read(c)
}
