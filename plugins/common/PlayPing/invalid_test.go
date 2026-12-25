// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

// The data crash fails the step on purpose, in a real and a check-only run, and sets no ping output.
func TestCrash(t *testing.T) {
	for _, data := range []string{"crash", " crash ", "\tcrash\n"} {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, data, checkOnly)
			if err == nil || !strings.Contains(err.Error(), "on purpose") {
				t.Errorf("data %q, checkOnly %v: err = %v, want the on-purpose failure", data, checkOnly, err)
			}
			if strings.Contains(out, "setvariable") {
				t.Errorf("data %q: a failed run set an output: %s", data, out)
			}
		}
	}
}
