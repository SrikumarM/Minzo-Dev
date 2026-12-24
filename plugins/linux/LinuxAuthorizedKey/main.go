// SPDX-License-Identifier: Apache-2.0

// LinuxAuthorizedKey adds SSH public keys to a local user's authorized_keys file, or removes them.
package main

import (
	"errors"
	"fmt"
	"io/fs"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		err := run(r, "/", realOS{})
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("%w: another user's keys need root", err)
		}
		return err
	})
}
