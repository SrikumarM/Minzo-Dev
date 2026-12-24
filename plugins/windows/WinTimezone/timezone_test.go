// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine with a few zones; Set changes cur unless it is told to fail or to be ignored.
type fake struct {
	cur              string
	calls            []string
	zonesErr, curErr error
	setErr           error
	ignoreSet        bool
}

var fakeZones = []zone{{"UTC", false}, {"Singapore Standard Time", false}, {"Pacific Standard Time", true},
	{"W. Europe Standard Time", true}, {"Central Standard Time (Mexico)", false}, {"UTC+12", false}, {"UTC-02", false}}

func (f *fake) Zones() ([]zone, error)   { return fakeZones, f.zonesErr }
func (f *fake) Current() (string, error) { return f.cur, f.curErr }
func (f *fake) Set(id string) error {
	f.calls = append(f.calls, "set "+id)
	if f.setErr != nil {
		return f.setErr
	}
	if !f.ignoreSet {
		f.cur = id
	}
	return nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, cur, input string
		checkOnly        bool
		calls            string
		changed          bool
		after            string
	}{
		{"already set", "UTC", "UTC", false, "", false, "UTC"},
		{"already set, other case", "Singapore Standard Time", "singapore standard TIME", false, "", false, "Singapore Standard Time"},
		{"tzutil prints other case", "pacific standard time", "Pacific Standard Time", false, "", false, "pacific standard time"},
		{"change", "UTC", "Singapore Standard Time", false, "set Singapore Standard Time", true, "Singapore Standard Time"},
		{"id written as Windows writes it", "UTC", "w. europe standard time", false, "set W. Europe Standard Time", true, "W. Europe Standard Time"},
		{"parentheses", "UTC", "Central Standard Time (Mexico)", false, "set Central Standard Time (Mexico)", true, "Central Standard Time (Mexico)"},
		{"plus sign", "UTC", "UTC+12", false, "set UTC+12", true, "UTC+12"},
		{"dstoff kept apart: turn it off", "Pacific Standard Time", "Pacific Standard Time_dstoff", false, "set Pacific Standard Time_dstoff", true, "Pacific Standard Time_dstoff"},
		{"dstoff kept apart: turn it on", "Pacific Standard Time_dstoff", "Pacific Standard Time", false, "set Pacific Standard Time", true, "Pacific Standard Time"},
		{"dstoff already off", "Pacific Standard Time_dstoff", "pacific standard time_DSTOFF", false, "", false, "Pacific Standard Time_dstoff"},
		{"no-DST zone with dstoff left on by someone", "UTC_dstoff", "UTC", false, "set UTC", true, "UTC"},
		{"checkOnly changes nothing", "UTC", "Singapore Standard Time", true, "", true, "UTC"},
		{"checkOnly in the desired state", "UTC", "UTC", true, "", false, "UTC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", tt.input)
			f := &fake{cur: tt.cur}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed || f.cur != tt.after {
				t.Errorf("calls %q changed %v now %q, want %q %v %q", got, r.Changed, f.cur, tt.calls, tt.changed, tt.after)
			}
			// A second identical run finds nothing to change.
			if !tt.checkOnly {
				f.calls = nil
				r2 := &task.Run{}
				if err := run(r2, f); err != nil || r2.Changed || len(f.calls) > 0 {
					t.Errorf("second run: err %v changed %v calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestOutputs(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	t.Cleanup(func() { task.Out = io.Discard })
	t.Setenv("INPUT_NAME", "Singapore Standard Time")
	if err := run(&task.Run{CheckOnly: true}, &fake{cur: "UTC"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Time zone: UTC", "variable=previous;isOutput=true]UTC", "Would set the time zone from UTC to Singapore Standard Time (checkOnly)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("output %q lacks %q", b.String(), want)
		}
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	boom := errors.New("boom")
	tests := []struct {
		name string
		f    *fake
		want string
	}{
		{"zones unreadable", &fake{cur: "UTC", zonesErr: boom}, "boom"},
		{"current unreadable", &fake{curErr: boom}, "boom"},
		{"tzutil fails", &fake{cur: "UTC", setErr: errors.New("tzutil /s: exit status 5 (changing the time zone needs an agent running as administrator)")}, "needs an agent running as administrator"},
		{"tzutil does nothing", &fake{cur: "UTC", ignoreSet: true}, "the time zone is now UTC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "Singapore Standard Time")
			err := run(&task.Run{}, tt.f)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
		})
	}
}

func TestParseName(t *testing.T) {
	// NUL cannot reach the task through the environment, but the check refuses it as well.
	if _, _, err := parseName("UTC\x00x"); err == nil || !strings.Contains(err.Error(), "the input name") {
		t.Errorf("NUL: %v", err)
	}
	for in, want := range map[string]struct {
		base string
		off  bool
	}{
		"UTC": {"UTC", false}, "UTC_dstoff": {"UTC", true}, "UTC_DstOff": {"UTC", true},
		"Pacific Standard Time_dstoff": {"Pacific Standard Time", true}, "UTC-11": {"UTC-11", false},
		"Cen. Australia Standard Time": {"Cen. Australia Standard Time", false},
	} {
		base, off, err := parseName(in)
		if err != nil || base != want.base || off != want.off {
			t.Errorf("parseName(%q) = %q %v %v", in, base, off, err)
		}
	}
}
