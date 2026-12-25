// SPDX-License-Identifier: Apache-2.0

// LinuxApt installs, removes and upgrades Debian packages on the agent's machine with apt-get and dpkg.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, system{
			query:  query,
			change: change,
			has:    func(name string) bool { _, err := exec.LookPath(name); return err == nil },
			root:   func() bool { return os.Geteuid() == 0 },
			fetch:  fetch,
			sleep:  time.Sleep,
		})
	})
}

// env is the environment of every apt and dpkg run: no questions, and messages in English so they can be read.
func env() []string {
	return append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C", "LANG=C", "LANGUAGE=C", "APT_LISTCHANGES_FRONTEND=none")
}

// query runs a program and returns its stdout; a non-zero exit returns its code and stderr as the error.
func query(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Env = env()
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return string(out), runError(name, args, err, stderr.String())
	}
	return string(out), nil
}

// change runs a program with its output going to the step log line by line.
func change(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Env = env()
	var log task.LineLog
	var stderr bytes.Buffer
	c.Stdout = &log
	c.Stderr = io.MultiWriter(&log, &stderr)
	err := c.Run()
	log.Flush()
	if err != nil {
		return runError(name, args, err, stderr.String())
	}
	return nil
}

// runError names the command (its first words, not the package list) with its exit code and the end of its stderr.
func runError(name string, args []string, err error, stderr string) error {
	cmd := name + " " + strings.Join(args, " ")
	if len(cmd) > 300 {
		cmd = cmd[:300] + " ..."
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return fmt.Errorf("%s: %w", cmd, err)
	}
	msg := strings.TrimSpace(stderr)
	if len(msg) > 2000 {
		msg = "..." + msg[len(msg)-2000:]
	}
	return fmt.Errorf("%s: exit code %d: %s", cmd, ee.ExitCode(), msg)
}

// fetch downloads url into dest with certificates checked. A redirect to plain http is refused, as the
// file is installed without a signature check.
func fetch(url, dest string) error {
	resp, err := httpget.Do(url, httpget.Options{Timeout: 2 * time.Minute, HTTPSOnly: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
