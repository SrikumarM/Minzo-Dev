// SPDX-License-Identifier: Apache-2.0

// LinuxPackageRepo adds or removes a package repository file on the agent's machine.
package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, sys{root: "/", has: onPath, run: command, get: download}) })
}

// command runs a program; a non-zero exit returns its stderr as the error.
func command(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	out, err := c.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	}
	return err
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }

const maxKey = 1 << 20

// download fetches a key of at most maxKey bytes, following redirects only to https.
func download(url string) ([]byte, error) {
	c := &http.Client{Timeout: time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("refused redirect to %s", req.URL.Redacted())
		}
		return nil
	}}
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKey+1))
	if err == nil && len(b) > maxKey {
		err = fmt.Errorf("downloading %s: the key is larger than %d bytes", url, maxKey)
	}
	return b, err
}
