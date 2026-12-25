// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before anything is read, so the fake records no call, not even
// the role check, and no result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	z := func(kv ...string) map[string]string {
		m := map[string]string{"zone": "corp.test"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"zone missing", map[string]string{}, "the input zone is required"},
		{"zone spaces", z("zone", "   "), "the input zone is required"},
		{"zone newlines only", z("zone", "\n\r\n"), "the input zone is required"},
		{"zone leading dash", z("zone", "-corp.test"), "the input zone"},
		{"zone label leading dash", z("zone", "corp.-test"), "the input zone"},
		{"zone empty label", z("zone", "corp..test"), "the input zone"},
		{"zone dot only", z("zone", "."), "the input zone"},
		{"zone space", z("zone", "corp test"), "the input zone"},
		{"zone wildcard", z("zone", "*.corp.test"), "the input zone"},
		{"zone label too long", z("zone", strings.Repeat("a", 64)+".test"), "the input zone"},
		{"zone too long", z("zone", strings.Repeat("abcdefgh.", 29)+"test"), "the input zone"},
		{"zone newline", z("zone", "corp\ntest"), "the input zone"},
		{"zone path", z("zone", `..\corp`), "the input zone"},
		{"name leading dash", z("name", "-www"), "the input name"},
		{"name space", z("name", "w w"), "the input name"},
		{"name tab", z("name", "w\tw"), "the input name"},
		{"name wildcard not first", z("name", "a.*"), "the input name"},
		{"name at with more", z("name", "@.www"), "the input name"},
		{"name empty label", z("name", "a..b"), "the input name"},
		{"type unknown", z("type", "AXFR"), "the input type"},
		{"type lower spelled out", z("type", "mail"), "the input type"},
		{"type injection", z("type", "A;echo INJECTED"), "the input type"},
		{"type leading dash", z("type", "-A"), "the input type"},
		{"zoneScope leading dash", z("zoneScope", "-x"), "the input zoneScope"},
		{"zoneScope leading dot", z("zoneScope", ".x"), "the input zoneScope"},
		{"zoneScope space", z("zoneScope", "a b"), "the input zoneScope"},
		{"zoneScope newline", z("zoneScope", "a\nb"), "the input zoneScope"},
		{"zoneScope too long", z("zoneScope", strings.Repeat("s", 256)), "the input zoneScope"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "zone " + s, Inputs: z("zone", s), Want: "the input zone"},
			checktest.Case{Name: "name " + s, Inputs: z("name", s), Want: "the input name"},
			checktest.Case{Name: "type " + s, Inputs: z("type", s), Want: "the input type"},
			checktest.Case{Name: "zoneScope " + s, Inputs: z("zoneScope", s), Want: "the input zoneScope"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// FuzzInputs: any inputs either succeed or fail; failing inputs mean no read at all, not even the role check.
func FuzzInputs(f *testing.F) {
	f.Add("corp.test", "", "", "")
	f.Add("corp.test.", "www.corp.test", "A", "europe")
	f.Add("10.in-addr.arpa", "@", "ptr", "")
	f.Add("corp.test", "*.app", "SRV", "")
	f.Add("", "", "", "")
	f.Add("-corp", "a..b", "AXFR", ".x")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`", "a\nb")
	f.Fuzz(func(t *testing.T, zone, name, typ, scope string) {
		in := map[string]string{"zone": zone, "name": name, "type": typ, "zoneScope": scope}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		setInputs(t, in)
		q, verr := readInputs()
		fk := newFake()
		fk.zones[strings.ToLower(q.Zone)] = nil // every valid zone exists, so valid inputs succeed
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
