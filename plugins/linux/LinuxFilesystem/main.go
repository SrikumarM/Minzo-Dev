// SPDX-License-Identifier: Apache-2.0

// LinuxFilesystem creates a filesystem on a block device or image file, carefully.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	m := &machine{run: command, stat: statDevice, euid: os.Geteuid()}
	task.Main(func(r *task.Run) error { return run(r, m) })
}

// packages names what to install when a tool is missing.
var packages = map[string]string{"blkid": "util-linux", "mkswap": "util-linux", "mkfs.ext4": "e2fsprogs",
	"mkfs.ext3": "e2fsprogs", "dumpe2fs": "e2fsprogs", "resize2fs": "e2fsprogs", "mkfs.xfs": "xfsprogs",
	"xfs_growfs": "xfsprogs", "mkfs.btrfs": "btrfs-progs", "btrfs": "btrfs-progs", "mkfs.vfat": "dosfstools"}

// onPath tells whether a tool is on PATH; tests replace it.
var onPath = func(name string) bool { _, err := exec.LookPath(name); return err == nil }

// notOnPath is the error for a missing tool.
func notOnPath(name string) error {
	return fmt.Errorf("%s is not on PATH: install %s on the agent's machine", name, packages[name])
}

// command runs a tool without a shell and returns its stdout; a non-zero exit is a *cmdError.
func command(args ...string) (string, error) {
	out, err := exec.Command(args[0], args[1:]...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", notOnPath(args[0])
	case errors.As(err, &ee):
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		return string(out), &cmdError{ee.ExitCode(), fmt.Sprintf("%s: %s", strings.Join(args, " "), msg)}
	}
	return string(out), err
}
