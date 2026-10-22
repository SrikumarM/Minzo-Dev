// SPDX-License-Identifier: Apache-2.0

package servertasks

import (
	"testing"
	"time"
)

func TestStep(t *testing.T) {
	now := time.Date(2026, 10, 22, 8, 30, 0, 0, time.UTC)
	later := now.Add(5 * time.Minute)
	for _, c := range []struct {
		name     string
		task     string
		major    int
		inputs   map[string]string
		progress Progress
		now      time.Time
		want     Progress
		done     bool
		err      string
	}{
		{name: "a wait of 0 is done at once", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "0"},
			now: now, done: true},
		{name: "a wait without delayForMinutes takes the default 0", task: "Wait", major: 1, now: now, done: true},
		{name: "a wait of 5 stores when it ends", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "5"},
			now: now, want: Progress{Until: later}},
		{name: "a wait goes on until its end", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "5"},
			progress: Progress{Until: later}, now: later.Add(-time.Second), want: Progress{Until: later}},
		{name: "a wait is done at its end", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "5"},
			progress: Progress{Until: later}, now: later, done: true},
		{name: "a wait of 86400 minutes is allowed", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "86400"},
			now: now, want: Progress{Until: now.Add(86400 * time.Minute)}},
		{name: "a wait over 86400 minutes fails", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "86401"},
			now: now, err: "delayForMinutes '86401' must be a whole number of minutes from 0 to 86400"},
		{name: "a negative wait fails", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "-1"},
			now: now, err: "delayForMinutes '-1' must be a whole number of minutes from 0 to 86400"},
		{name: "a wait that is not a number fails", task: "Wait", major: 1, inputs: map[string]string{"delayForMinutes": "abc"},
			now: now, err: "delayForMinutes 'abc' must be a whole number of minutes from 0 to 86400"},
		{name: "a manual approval comes in M10", task: "ManualApproval", major: 1, now: now,
			err: "ManualApproval@1 runs in pool: server from milestone M10"},
		{name: "an HTTP request comes in M12", task: "HttpRequest", major: 1, now: now,
			err: "HttpRequest@1 runs in pool: server from milestone M12"},
		{name: "another version of Wait comes in M12", task: "Wait", major: 2, now: now,
			err: "Wait@2 runs in pool: server from milestone M12"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, done, err := Step(c.task, c.major, c.inputs, c.progress, c.now)
			switch {
			case c.err != "":
				if err == nil || err.Error() != c.err {
					t.Fatalf("err %v, want %q", err, c.err)
				}
			case err != nil:
				t.Fatal(err)
			case done != c.done || !done && !got.Until.Equal(c.want.Until):
				t.Fatalf("Step = %+v, done %v; want %+v, done %v", got, done, c.want, c.done)
			}
		})
	}
}
