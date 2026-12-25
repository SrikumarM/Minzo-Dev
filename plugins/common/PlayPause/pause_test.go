// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with a fake clock and returns its stdout, the waits it asked for and its error.
func try(t testing.TB, seconds, minutes string, checkOnly bool) (string, []time.Duration, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	if os.Setenv("INPUT_SECONDS", seconds) != nil || os.Setenv("INPUT_MINUTES", minutes) != nil {
		t.Skip("the environment cannot hold the value")
	}
	defer os.Unsetenv("INPUT_SECONDS")
	defer os.Unsetenv("INPUT_MINUTES")
	clock := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	var waits []time.Duration
	sleep = func(d time.Duration) { waits = append(waits, d); clock = clock.Add(d) }
	now = func() time.Time { return clock }
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	return out.String(), waits, err
}

func TestPause(t *testing.T) {
	cases := []struct {
		seconds, minutes string
		want             time.Duration
	}{
		{"1", "", time.Second},
		{"30", "", 30 * time.Second},
		{" 86400 ", "", 24 * time.Hour},
		{"", "2", 2 * time.Minute},
		{"", "1440", 24 * time.Hour},
	}
	for _, c := range cases {
		out, waits, err := try(t, c.seconds, c.minutes, false)
		if err != nil {
			t.Fatalf("%q/%q: %v", c.seconds, c.minutes, err)
		}
		if len(waits) != 1 || waits[0] != c.want {
			t.Errorf("%q/%q: waits %v, want %v", c.seconds, c.minutes, waits, c.want)
		}
		stop := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC).Add(c.want).Format(time.RFC3339)
		for _, line := range []string{
			"##mz[task.setvariable variable=start;isOutput=true]2026-12-25T08:00:00Z\n",
			"##mz[task.setvariable variable=stop;isOutput=true]" + stop + "\n",
			"##mz[task.setvariable variable=delta;isOutput=true]" + strconv.Itoa(int(c.want/time.Second)) + "\n",
		} {
			if !strings.Contains(out, line) {
				t.Errorf("%q/%q: no line %q:\n%s", c.seconds, c.minutes, line, out)
			}
		}
	}
}

func TestCheckOnlyDoesNotWait(t *testing.T) {
	out, waits, err := try(t, "", "5", true)
	if err != nil || len(waits) != 0 || strings.Contains(out, "setvariable") || !strings.Contains(out, "Would pause for 5m0s") {
		t.Errorf("err %v, waits %v, output:\n%s", err, waits, out)
	}
}
