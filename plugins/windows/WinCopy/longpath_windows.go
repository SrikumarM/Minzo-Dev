// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "strings"

// long gives a long absolute clean path the \\?\ form. Go's os functions do that on their own, but
// textfile keeps the DACL through Win32 security calls, which get the path as it is. 200, not 260: the
// temporary and backup names textfile makes next to the file are up to 40 characters longer.
func long(p string) string {
	switch {
	case len(p) < 200, strings.HasPrefix(p, `\\?\`):
		return p
	case strings.HasPrefix(p, `\\`):
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

// short undoes long, for a name shown in the log or an output.
func short(p string) string {
	if s, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return `\\` + s
	}
	return strings.TrimPrefix(p, `\\?\`)
}
