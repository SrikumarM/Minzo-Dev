// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

// Every msg is valid: injection marks, quotes and line breaks are the error text, escaped by task.Error
// (TestFailEscaped). A bad checkOnly fails in task.Main before run.

// FuzzInputs: no panic, and every run fails with the trimmed message or the default.
func FuzzInputs(f *testing.F) {
	for _, s := range []string{"", "boom", " x ", "x;echo INJECTED", "$(echo INJECTED)", "`", "\"'", "|&", "a\nb", "-x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, msg string) {
		_, err := try(t, msg, false)
		if err == nil {
			t.Fatal("the step did not fail")
		}
		if m := strings.TrimSpace(msg); m != "" && err.Error() != m {
			t.Fatalf("err %q, want %q", err, m)
		}
	})
}
