// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package agent

import (
	"os"
	"os/user"
	"strconv"
)

func createPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// secureDir leaves folder permissions to the operating system's defaults outside Windows.
func secureDir(string) error { return nil }

// giveToServiceUser hands paths to the agenthall user when it exists and this process runs as
// root; otherwise service install does it later (AS11). Lchown never follows a link.
func giveToServiceUser(paths ...string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	uid, gid, err := LookupUser(ServiceUser)
	if err != nil {
		return nil
	}
	for _, p := range paths {
		if err := os.Lchown(p, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// LookupUser returns the uid and gid of user name, or an error when it does not exist.
func LookupUser(name string) (uid, gid int, err error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}
