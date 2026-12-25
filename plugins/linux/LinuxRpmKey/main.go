// SPDX-License-Identifier: Apache-2.0

// LinuxRpmKey imports an OpenPGP key into the rpm database, or removes one.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, system{
			rpm:   func(args ...string) (string, error) { return command("rpm", args...) },
			keys:  gpgKeys,
			fetch: fetch,
			root:  func() bool { return os.Geteuid() == 0 },
		})
	})
}

// command runs a program and returns its stdout, also when it fails; a failure carries the end of its stderr.
func command(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=C")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound) && name == "gpg":
		return "", errors.New("gpg is not on PATH: LinuxRpmKey needs gpg to read the fingerprints of a key URL or file (install gnupg2)")
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("%s is not on PATH: LinuxRpmKey needs a machine that uses rpm", name)
	case errors.As(err, &ee):
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return string(out), fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	}
	return string(out), err
}

// gpgKeys lists the keys of a file with gpg, in a new, empty gpg home folder so no one's keys are touched.
func gpgKeys(path string) ([]key, error) {
	home, err := os.MkdirTemp("", "mz-gpg-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	out, err := command("gpg", "--homedir", home, "--batch", "--no-tty", "--quiet", "--with-colons", "--show-keys", "--", path)
	if err != nil {
		return nil, err
	}
	return parseColons(out), nil
}

// parseColons reads the pub, sub and fpr records of gpg's --with-colons listing.
func parseColons(out string) []key {
	var ks []key
	sub := false
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ":")
		switch {
		case f[0] == "pub" && len(f) > 4:
			ks = append(ks, key{id: strings.ToUpper(f[4])})
			sub = false
		case f[0] == "sub":
			sub = true
		case f[0] == "fpr" && len(f) > 9 && len(ks) > 0:
			k := &ks[len(ks)-1]
			fp := strings.ToUpper(f[9])
			if !sub && k.fpr == "" {
				k.fpr = fp
			}
			k.fprs = append(k.fprs, fp)
		}
	}
	return slices.DeleteFunc(ks, func(k key) bool { return k.fpr == "" || k.id == "" })
}

// fetch downloads a key of at most maxKey bytes.
func fetch(url string, insecure bool) ([]byte, error) {
	resp, err := httpget.Do(url, httpget.Options{Insecure: insecure, HTTPSOnly: true, Timeout: 2 * time.Minute})
	if resp != nil {
		defer resp.Body.Close() // also open on a status error
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKey+1))
	if err == nil && len(b) > maxKey {
		err = fmt.Errorf("%s sent more than %d bytes, which is no key", url, maxKey)
	}
	return b, err
}
