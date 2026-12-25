// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// gnupg is keyTool through the gpg program. Each call works in its own new, empty gpg home folder, so the
// agent user's own keys are never read or changed.
type gnupg struct{}

var errNoGPG = errors.New("gpg is not on PATH: LinuxAptKey needs gpg to read and write keyrings (install the gpg package)")

// withHome runs fn with a new gpg home folder and removes it afterwards, stopping any gpg helper started for it.
func withHome(fn func(home string) error) error {
	home, err := os.MkdirTemp("", "mz-gpg-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	defer func() {
		if _, err := exec.LookPath("gpgconf"); err == nil {
			exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
		}
	}()
	return fn(home)
}

// gpg runs gpg in home and returns its stdout; a failure returns the end of its stderr.
func gpg(home string, args ...string) ([]byte, error) {
	args = append([]string{"--homedir", home, "--batch", "--no-tty", "--quiet"}, args...)
	c := exec.Command("gpg", args...)
	c.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=C")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return nil, errNoGPG
	case errors.As(err, &ee):
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return nil, fmt.Errorf("gpg exit code %d: %s", ee.ExitCode(), msg)
	}
	return out, err
}

func (gnupg) keys(data []byte) ([]key, error) {
	var ks []key
	err := withHome(func(home string) error {
		in := filepath.Join(home, "in.key")
		if err := os.WriteFile(in, data, 0o600); err != nil {
			return err
		}
		out, err := gpg(home, "--with-colons", "--show-keys", in)
		ks = parseColons(string(out))
		return err
	})
	return ks, err
}

// parseColons reads the pub, sub and fpr records of gpg's --with-colons listing.
func parseColons(out string) []key {
	var ks []key
	sub := false
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ":")
		switch {
		case f[0] == "pub" && len(f) > 4:
			ks = append(ks, key{ids: []string{strings.ToUpper(f[4])}})
			sub = false
		case f[0] == "sub" && len(f) > 4:
			if len(ks) > 0 {
				k := &ks[len(ks)-1]
				k.ids = append(k.ids, strings.ToUpper(f[4]))
				sub = true
			}
		case f[0] == "fpr" && len(f) > 9:
			if len(ks) > 0 {
				k := &ks[len(ks)-1]
				fp := strings.ToUpper(f[9])
				if !sub && k.fpr == "" {
					k.fpr = fp
				}
				k.fprs = append(k.fprs, fp)
			}
		}
	}
	return slices.DeleteFunc(ks, func(k key) bool { return k.fpr == "" })
}

func (g gnupg) merge(parts [][]byte, keep []string, armor bool) ([]byte, error) {
	var out []byte
	err := withHome(func(home string) error {
		for i, p := range parts {
			f := filepath.Join(home, fmt.Sprintf("part%d.key", i))
			if err := os.WriteFile(f, p, 0o600); err != nil {
				return err
			}
			if _, err := gpg(home, "--import", f); err != nil {
				return err
			}
		}
		args := []string{"--export"}
		if armor {
			args = append(args, "--armor")
		}
		var err error
		if out, err = gpg(home, append(append(args, "--"), keep...)...); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// gpg skips a name it does not have with only a warning: check that every key came out.
	got, err := g.keys(out)
	if err != nil {
		return nil, err
	}
	for _, f := range keep {
		if !slices.Contains(fprsOf(got), f) {
			return nil, fmt.Errorf("gpg did not export the key %s", f)
		}
	}
	return out, nil
}

func (gnupg) recv(server, id string) ([]byte, error) {
	var out []byte
	err := withHome(func(home string) error {
		if _, err := gpg(home, "--keyserver", server, "--recv-keys", "--", id); err != nil {
			return err
		}
		var err error
		out, err = gpg(home, "--export")
		return err
	})
	return out, err
}
