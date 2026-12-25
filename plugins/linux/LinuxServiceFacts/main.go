// SPDX-License-Identifier: Apache-2.0

// LinuxServiceFacts lists the services of the agent's machine and changes nothing.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
)

func main() {
	infoout.Main(func() error { return run(host{run: runTool, has: func(n string) bool { return findTool(n) != "" }}) })
}

// findTool finds a program on PATH or in the sbin folders an agent's PATH often lacks.
func findTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range []string{"/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
		if fi, err := os.Stat(d + "/" + name); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return d + "/" + name
		}
	}
	return ""
}

// runTool runs name with args in the C locale and returns its stdout; a failure carries stderr.
func runTool(name string, args ...string) (string, error) {
	p := findTool(name)
	if p == "" {
		return "", fmt.Errorf("%s is not installed", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.WaitDelay = time.Second // a child left holding stdout does not keep the task waiting
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=", "SYSTEMD_LESS=")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		err = fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), err
}
