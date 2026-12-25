// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.1", -1},
		{"1.10", "1.9", 1},
		{"1.0~rc1", "1.0", -1},
		{"1.0~rc1", "1.0~rc2", -1},
		{"1.0~~", "1.0~", -1},
		{"1.0", "1.0+deb13u1", -1},
		{"1.0a", "1.0+", -1}, // a letter sorts before any other sign
		{"1.0", "1.0a", -1},
		{"1:1.0", "2.0", 1},
		{"0:1.0", "1.0", 0},
		{"1.0-1", "1.0-2", -1},
		{"1.0-10", "1.0-9", 1},
		{"1.0-1", "1.0", 1},
		{"2.41-12", "2.41-12+deb13u1", -1},
		{"8.14.1-2", "8.14.1-3", -1},
		{"1:2.47.3-0+deb13u1", "1:2.47.3-0", 1},
		{"1.2-3-4", "1.2-3-5", -1}, // the last dash starts the revision
		{"001.0", "1.0", 0},
		{"99999999999999999999.1", "99999999999999999998.9", 1}, // numbers of any length
		{"10:1", "9:9", 1},
	} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := compareVersions(c.b, c.a); got != -c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}
