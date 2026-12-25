// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func encode(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return strings.TrimSpace(b.String())
}

const query = `<QueryList><Query Id="0" Path="System"><Select Path="System">*[System[EventID=6005]]</Select></Query></QueryList>`

// TestTriggerMapping: each trigger type, from the input to the properties written, back from what the
// scheduler reports, and its log text.
func TestTriggerMapping(t *testing.T) {
	cases := []struct{ name, in, want, text string }{
		{"boot", `{type: boot, delay: PT1M}`, `{"Type":8,"Enabled":true,"Delay":"PT1M"}`, "at startup"},
		{"daily", `{type: daily, start_boundary: 2027-01-01T03:00:00, days_interval: 2, random_delay: PT10M}`,
			`{"Type":2,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","RandomDelay":"PT10M","DaysInterval":2}`, "every 2 days at 03:00"},
		{"weekly", `{type: weekly, startBoundary: '2027-01-01T03:00:00', daysOfWeek: [monday, Friday], weeksInterval: 2}`,
			`{"Type":3,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","WeeksInterval":2,"DaysOfWeek":34}`, "every 2 weeks on Monday, Friday at 03:00"},
		{"weekly days as text", `{type: weekly, start_boundary: 2027-01-01T03:00:00, days_of_week: "sunday, saturday"}`,
			`{"Type":3,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","WeeksInterval":1,"DaysOfWeek":65}`, "weekly on Sunday, Saturday at 03:00"},
		{"monthly", `{type: monthly, start_boundary: 2027-01-01T03:00:00, days_of_month: "1,15,31", run_on_last_day_of_month: true, months_of_year: [january, December]}`,
			`{"Type":4,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","DaysOfMonth":1073758209,"MonthsOfYear":2049,"RunOnLastDayOfMonth":true}`, "monthly on day 1, 15, 31, last at 03:00"},
		{"monthly last day only", `{type: monthly, start_boundary: 2027-01-01T03:00:00, run_on_last_day_of_month: true}`,
			`{"Type":4,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","MonthsOfYear":4095,"RunOnLastDayOfMonth":true}`, "monthly on day last at 03:00"},
		{"monthlydow", `{type: monthlydow, start_boundary: 2027-01-01T03:00:00, days_of_week: sunday, weeks_of_month: [1, 3], run_on_last_week_of_month: true}`,
			`{"Type":5,"Enabled":true,"StartBoundary":"2027-01-01T03:00:00","DaysOfWeek":1,"WeeksOfMonth":5,"MonthsOfYear":4095,"RunOnLastWeekOfMonth":true}`, "monthly on Sunday of week 1, 3, last at 03:00"},
		{"time", `{type: time, start_boundary: 2027-01-31T03:30:00, end_boundary: 2027-02-28T00:00:00, execution_time_limit: PT2H, repetition: {interval: PT15M, duration: P1D, stop_at_duration_end: true}}`,
			`{"Type":1,"Enabled":true,"StartBoundary":"2027-01-31T03:30:00","EndBoundary":"2027-02-28T00:00:00","ExecutionTimeLimit":"PT2H","Repetition":{"Interval":"PT15M","Duration":"P1D","StopAtDurationEnd":true}}`, "once at 2027-01-31 03:30"},
		{"event", `{type: event, subscription: '` + query + `'}`, `{"Type":0,"Enabled":true,"Subscription":"` + strings.ReplaceAll(query, `"`, `\"`) + `"}`, "on an event"},
		{"idle", `{type: IDLE, enabled: false}`, `{"Type":6,"Enabled":false}`, "when idle (disabled)"},
		{"registration", `{type: registration, delay: pt30s}`, `{"Type":7,"Enabled":true,"Delay":"PT30S"}`, "when registered"},
		{"logon", `{type: logon, user_id: 'CORP\bob', delay: PT1M}`, `{"Type":9,"Enabled":true,"Delay":"PT1M","UserId":"CORP\\bob"}`, `at logon of CORP\bob`},
		{"session state change", `{type: session_state_change, state_change: session_lock, user_id: bob}`, `{"Type":11,"Enabled":true,"UserId":"bob","StateChange":7}`, "on session_lock"},
		{"enabled as text", `{"type": "boot", "enabled": "false"}`, `{"Type":8,"Enabled":false}`, "at startup (disabled)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("INPUT_TRIGGERS", "["+c.in+"]")
			got, err := readTriggers()
			if err != nil {
				t.Fatal(err)
			}
			w := (*got)[0]
			if g := encode(w); g != c.want {
				t.Errorf("wrote %s\nwant  %s", g, c.want)
			}
			if w.String() != c.text {
				t.Errorf("text %q, want %q", w.String(), c.text)
			}
			// The scheduler reports the same trigger back; any one property changed is a difference.
			var back trigger
			json.Unmarshal([]byte(c.want), &back)
			cur := &current{Triggers: []trigger{back}}
			tidy(cur)
			if !sameTrigger(w, cur.Triggers[0]) {
				t.Errorf("the reported trigger %+v does not match %+v", cur.Triggers[0], w)
			}
			for _, f := range []func(*trigger){
				func(t *trigger) { t.Enabled = !t.Enabled }, func(t *trigger) { t.Type = 99 }, func(t *trigger) { t.EndBoundary = "2030-01-01T00:00:00" },
				func(t *trigger) { t.DaysOfWeek ^= 4 }, func(t *trigger) { t.MonthsOfYear ^= 8 }, func(t *trigger) { t.RunOnLastWeekOfMonth = !t.RunOnLastWeekOfMonth },
				func(t *trigger) { t.UserId = "alice" }, func(t *trigger) { t.Repetition = &repetition{Interval: "PT1M"} }, func(t *trigger) { t.Delay = "PT9M" },
			} {
				if h := edit(back, f); sameTrigger(w, h) {
					t.Errorf("a changed trigger %+v matches %+v", h, w)
				}
			}
		})
	}
}

func TestTriggerReportedForms(t *testing.T) {
	utc := time.Date(2027, 1, 1, 3, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	w := trigger{Type: 1, Enabled: true, StartBoundary: "2027-01-01T03:00:00", ExecutionTimeLimit: "PT1H", UserId: `.\bob`, Repetition: &repetition{Interval: "PT60M"}}
	h := trigger{Type: 1, Enabled: true, StartBoundary: utc, ExecutionTimeLimit: "PT60M", UserId: `PC1\BOB`, Repetition: &repetition{Interval: "PT1H"}}
	if !sameTrigger(w, h) {
		t.Errorf("UTC, durations by length and accounts by name should match")
	}
	cur := &current{Triggers: []trigger{{Type: 8, Enabled: true, Repetition: &repetition{}}}}
	tidy(cur)
	if !sameTrigger(trigger{Type: 8, Enabled: true}, cur.Triggers[0]) {
		t.Errorf("an empty repetition should be none")
	}
}

func TestDurations(t *testing.T) {
	for s, ok := range map[string]bool{"PT1M": true, "P1D": true, "P1Y2M3DT4H5M6S": true, "pt30s": true, "PT0S": true, "P": false, "PT": false, "P1DT": false,
		"1H": false, "PT1.5H": false, "PT-1M": false, "P1W": false, "": false, "PT99999999999S": false} {
		if _, got := parseDuration(s); got != ok {
			t.Errorf("parseDuration(%q) ok %v", s, got)
		}
	}
	for _, c := range [][2]string{{"PT60M", "PT1H"}, {"P1D", "PT24H"}, {"PT90S", "PT1M30S"}, {"", ""}} {
		if !sameDuration(c[0], c[1]) {
			t.Errorf("%s and %s should be the same", c[0], c[1])
		}
	}
	for _, c := range [][2]string{{"PT1M", "PT2M"}, {"P1M", "P30D"}, {"", "PT0S"}} {
		if sameDuration(c[0], c[1]) {
			t.Errorf("%s and %s should differ", c[0], c[1])
		}
	}
}
