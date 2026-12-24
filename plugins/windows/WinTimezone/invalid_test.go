// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func invalidCases() []checktest.Case {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "UTC\nSingapore Standard Time"}, "the input name"},
		{"name with a carriage return", map[string]string{"name": "UT\rC"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Pacific\tStandard Time"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("U", 129)}, "the input name"},
		{"display name", map[string]string{"name": "(UTC+08:00) Kuala Lumpur, Singapore"}, "not its display name"},
		{"IANA name", map[string]string{"name": "Asia/Singapore"}, "the input name"},
		{"offset with colon", map[string]string{"name": "UTC+08:00"}, "the input name"},
		{"unknown id", map[string]string{"name": "Mars Standard Time"}, "no time zone with that id"},
		{"abbreviation", map[string]string{"name": "SGT"}, "no time zone with that id"},
		{"number", map[string]string{"name": "8"}, "no time zone with that id"},
		{"bool-like", map[string]string{"name": "yes"}, "no time zone with that id"},
		{"negative number", map[string]string{"name": "-1"}, "the input name"},
		{"huge number", map[string]string{"name": "99999999999999999999"}, "no time zone with that id"},
		{"double space", map[string]string{"name": "Singapore  Standard Time"}, "no time zone with that id"},
		{"only the suffix", map[string]string{"name": "_dstoff"}, "the input name"},
		{"suffix twice", map[string]string{"name": "Pacific Standard Time_dstoff_dstoff"}, "the input name"},
		{"space before suffix", map[string]string{"name": "Pacific Standard Time _dstoff"}, "the input name"},
		{"other suffix", map[string]string{"name": "Pacific Standard Time_dston"}, "the input name"},
		{"underscore inside", map[string]string{"name": "Pacific_Standard_Time"}, "the input name"},
		{"dstoff on a zone without DST", map[string]string{"name": "UTC_dstoff"}, "no daylight saving time"},
		{"dstoff on Singapore", map[string]string{"name": "singapore standard time_dstoff"}, "no daylight saving time"},
		{"starts with a dash", map[string]string{"name": "-UTC"}, "the input name"},
		{"starts with a slash", map[string]string{"name": "/s UTC"}, "the input name"},
		{"switch smuggled", map[string]string{"name": "UTC /s Pacific"}, "the input name"},
		{"starts with a dot", map[string]string{"name": ".UTC"}, "the input name"},
		{"relative path", map[string]string{"name": `..\..\Windows`}, "the input name"},
		{"root", map[string]string{"name": `C:\`}, "the input name"},
		{"registry path", map[string]string{"name": `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Time Zones\UTC`}, "the input name"},
		{"semicolon", map[string]string{"name": "x;echo INJECTED"}, "the input name"},
		{"command substitution", map[string]string{"name": "$(echo INJECTED)"}, "the input name"},
		{"backtick", map[string]string{"name": "UTC`"}, "the input name"},
		{"double quote", map[string]string{"name": `UTC" /s "Pacific Standard Time`}, "the input name"},
		{"single quote", map[string]string{"name": "UTC'"}, "the input name"},
		{"pipe", map[string]string{"name": "UTC|echo INJECTED"}, "the input name"},
		{"ampersand", map[string]string{"name": "UTC&echo INJECTED"}, "the input name"},
		{"percent variable", map[string]string{"name": "%COMSPEC%"}, "the input name"},
		{"non-ASCII", map[string]string{"name": "Singapore Stándard Time"}, "the input name"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "injection " + p, Inputs: map[string]string{"name": p}, Want: "the input name"})
	}
	return cases
}

// TestInvalidInputs: every bad name fails naming the input, in a real run and in checkOnly, and tzutil /s is never called.
func TestInvalidInputs(t *testing.T) {
	checktest.Run(t, invalidCases(), func(r *task.Run) ([]string, error) {
		f := &fake{cur: "Pacific Standard Time"}
		err := run(r, f)
		return f.calls, err
	})
}

// FuzzInputs: any name either succeeds or fails; it never panics, and after an error nothing was set.
// A success sets only an id from the zone list, with or without _dstoff.
func FuzzInputs(f *testing.F) {
	f.Add("Singapore Standard Time", "false")
	f.Add("pacific standard time_dstoff", "true")
	for _, c := range invalidCases() {
		f.Add(c.Inputs["name"], "false")
	}
	f.Add("UTC\x00x", "false")
	f.Fuzz(func(t *testing.T, name, checkOnly string) {
		task.Out = discard{}
		if strings.ContainsRune(name, 0) {
			// An environment variable cannot hold NUL, so no run sees one; the check refuses it anyway.
			if _, _, err := parseName(strings.TrimSpace(name)); err == nil {
				t.Fatalf("name %q with NUL passed the check", name)
			}
			return
		}
		t.Setenv("INPUT_NAME", name)
		fk := &fake{cur: "UTC"}
		r := &task.Run{CheckOnly: checkOnly == "true"}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("name %q: error %v after calls %q", name, err, fk.calls)
		}
		if r.CheckOnly && len(fk.calls) > 0 {
			t.Fatalf("name %q: checkOnly called %q", name, fk.calls)
		}
		for _, c := range fk.calls {
			id := strings.TrimSuffix(strings.TrimPrefix(c, "set "), dstOff)
			if _, ok := find(fakeZones, id); !ok || strings.ContainsAny(c, "\x00\r\n\"") {
				t.Fatalf("name %q: set %q, not a listed zone", name, c)
			}
		}
	})
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
