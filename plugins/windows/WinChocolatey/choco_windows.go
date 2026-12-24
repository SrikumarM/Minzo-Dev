// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
	"minzo.dev/plugins/internal/task"
)

type winMachine struct{}

func open() machine { return winMachine{} }

func (winMachine) Find() (string, error) {
	return findChoco(exec.LookPath, os.Getenv, func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.Mode().IsRegular()
	})
}

func (winMachine) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Read runs choco with its output captured; os/exec quotes each argument on its own.
func (winMachine) Read(exe string, args ...string) (string, int, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		out := stdout.String()
		if s := strings.TrimSpace(stderr.String()); s != "" {
			out += "\n" + s
		}
		return out, ee.ExitCode(), nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("run %s: %w", exe, err)
	}
	return stdout.String(), 0, nil
}

// Exec runs a changing choco command with its output in the step log.
func (winMachine) Exec(exe string, args ...string) (int, error) {
	cmd := exec.Command(exe, args...)
	var out task.LineLog
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	out.Flush()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("run %s: %w", exe, err)
	}
	return 0, nil
}
