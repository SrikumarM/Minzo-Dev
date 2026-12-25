// SPDX-License-Identifier: Apache-2.0

// LinuxSudoers keeps one sudo rule file in /etc/sudoers.d on the agent's machine, checked by visudo first.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, sys{
			dir:    "/etc/sudoers.d",
			root:   os.Geteuid() == 0,
			mode:   0o440,
			visudo: visudo,
			find:   func() error { _, err := findVisudo(); return err },
			chown:  func(f *os.File) error { return f.Chown(0, 0) },
			owned: func(fi fs.FileInfo) bool {
				uid, gid, ok := textfile.Owner(fi)
				return ok && uid == 0 && gid == 0
			},
		})
	})
}

// findVisudo finds visudo on PATH or in the sbin folders, which a non-root PATH may lack.
func findVisudo() (string, error) {
	bin, err := exec.LookPath("visudo")
	for _, p := range []string{"/usr/sbin/visudo", "/sbin/visudo"} {
		if err == nil {
			break
		}
		if _, serr := os.Stat(p); serr == nil {
			bin, err = p, nil
		}
	}
	if err != nil {
		return "", errors.New("visudo is not on PATH: LinuxSudoers needs the sudo package installed")
	}
	return bin, nil
}

// visudo checks file alone with visudo -cf.
func visudo(file string) error {
	bin, err := findVisudo()
	if err != nil {
		return err
	}
	out, err := exec.Command(bin, "-c", "-f", file).CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("visudo refused the rule: %s", strings.TrimSpace(string(out)))
	}
	return err
}
