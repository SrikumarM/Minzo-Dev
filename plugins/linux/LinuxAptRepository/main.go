// SPDX-License-Identifier: Apache-2.0

// LinuxAptRepository adds, turns on or removes a one-line apt source entry on the agent's machine.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, sys{root: "/", isRoot: func() bool { return os.Geteuid() == 0 }, has: onPath,
			update: aptUpdate, sleep: time.Sleep, get: download})
	})
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }

// aptUpdate runs apt-get update once, its output in the step log line by line.
func aptUpdate() error {
	c := exec.Command("apt-get", "-q", "update")
	c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	var l task.LineLog
	c.Stdout, c.Stderr = &l, &l
	err := c.Run()
	l.Flush()
	if ee, ok := err.(*exec.ExitError); ok {
		return fmt.Errorf("exit code %d", ee.ExitCode())
	}
	return err
}

const maxBody = 1 << 20

// download reads an https URL of at most maxBody bytes; a redirect to anything but https is refused.
func download(url string, insecure bool) ([]byte, error) {
	resp, err := httpget.Do(url, httpget.Options{Insecure: insecure, Timeout: time.Minute})
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	if resp.Request.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s was redirected to %s, which is not https", url, resp.Request.URL.Redacted())
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err == nil && len(b) > maxBody {
		err = fmt.Errorf("%s returned more than %d bytes", url, maxBody)
	}
	return b, err
}
