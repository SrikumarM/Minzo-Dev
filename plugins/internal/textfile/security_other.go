// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !windows

package textfile

// keepSecurity does nothing here: the tasks run on Linux and Windows only.
// shortcut: no ACLs or extended attributes kept on other systems; add them if a task ever ships for one.
func keepSecurity(path, from string) (warning string, err error) { return "", nil }

func releaseSecurity(string) {}
