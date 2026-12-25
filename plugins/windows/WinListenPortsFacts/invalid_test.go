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

// TestInvalidInputs: every bad input fails before the tables or any process are read, and writes no result file.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"dateFormat": "%c", "tcpFilter": "Listen"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"dateFormat lone percent", with("dateFormat", "%Y-%"), "the input dateFormat"},
		{"dateFormat only percent", with("dateFormat", "%"), "the input dateFormat"},
		{"dateFormat unknown code", with("dateFormat", "%Q"), "the input dateFormat"},
		{"dateFormat newline", with("dateFormat", "%Y\n%m"), "the input dateFormat"},
		{"dateFormat tab", with("dateFormat", "%Y\t%m"), "the input dateFormat"},
		{"dateFormat too long", with("dateFormat", strings.Repeat("x", 201)), "the input dateFormat"},
		{"dateFormat injection with a code", with("dateFormat", "%$(echo INJECTED)"), "the input dateFormat"},
		{"tcpFilter unknown", with("tcpFilter", "Listening"), "the input tcpFilter"},
		{"tcpFilter number", with("tcpFilter", "2"), "the input tcpFilter"},
		{"tcpFilter good then bad", with("tcpFilter", "Listen,nope"), "the input tcpFilter"},
		{"tcpFilter wildcard", with("tcpFilter", "*"), "the input tcpFilter"},
		{"tcpFilter leading dash", with("tcpFilter", "-Listen"), "the input tcpFilter"},
		{"bad format and filter", with("dateFormat", "%", "tcpFilter", "x"), "the input dateFormat"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "tcpFilter injection " + p, Inputs: with("tcpFilter", p), Want: "the input tcpFilter"})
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

// TestFormatTextIsData: text and shell syntax in dateFormat without a % code are only copied into stime.
func TestFormatTextIsData(t *testing.T) {
	for _, p := range checktest.Injections {
		if strings.Contains(p, "%") {
			continue
		}
		err, _, _, res := capture(t, newFake(), map[string]string{"dateFormat": p})
		if err != nil || res["tcpListen"][0].Stime != p {
			t.Errorf("%q: err %v, stime %q", p, err, res["tcpListen"][0].Stime)
		}
	}
}

// FuzzInputs: any inputs succeed or fail, never panic, and a failed input check means nothing was read.
func FuzzInputs(f *testing.F) {
	f.Add("%c", "Listen")
	f.Add("", "")
	f.Add("%Y-%m-%d %H:%M:%S %% %s", "Established,TimeWait\nListen")
	f.Add("%", "nope")
	f.Add("%Q", "*")
	f.Add("x;echo INJECTED", "$(echo INJECTED)")
	f.Add("%Y\n", "-Listen")
	f.Add(strings.Repeat("%c", 101), "listen")
	f.Fuzz(func(t *testing.T, format, filter string) {
		if strings.ContainsRune(format+filter, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_DATEFORMAT", format)
		t.Setenv("INPUT_TCPFILTER", filter)
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after reads %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
