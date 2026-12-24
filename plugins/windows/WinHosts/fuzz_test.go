// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// FuzzInputs tries any inputs and any hosts file content: no panic; an error leaves the file and its
// attributes alone; checkOnly agrees with a real run and writes nothing; a second real run changes nothing.
func FuzzInputs(f *testing.F) {
	seeds := []struct{ host, ip, aliases, state, mode, content string }{
		{"app.example.local", "10.0.0.5", "", "", "", stock},
		{"app.example.local", "10.0.0.5", "api\nwww", "present", "add", "10.0.0.5 app.example.local # web\r\n"},
		{"app.example.local", "", "", "absent", "", "10.0.0.5 app.example.local x\n::1 APP.example.local\n"},
		{"mz-a", "fd00::5", "", "present", "set", "fd00:0::5 mz-a\r\n10.0.0.1 mz-a mz-b\r\n"},
		{"mz-a", "10.0.0.1", "", "", "", "10.0.0.1 a\n10.0.0.1 mz-a\r\n\r#\t\r"},
		{"mz-a", "10.0.0.1", "", "", "", "\xEF\xBB\xBF"},
		{"mz-a", "", "", "absent", "", "10.0.0.1 mz-a\r\n"},
		{"mz-a", "10.0.0.1", "", "", "", "\xFF\xFE1\x00"},
		{"", "10.0.0.1", "", "", "", stock},
		{"-x", "10.0.0.1", "", "", "", stock},
		{"x;echo INJECTED", "$(echo INJECTED)", "x`", "present|x", "set&x", stock},
		{"mz-a", "10.0.0.256", "a\x00b", "gone", "replace", stock},
		{"mz-a", "fe80::1%eth0", "", "", "", stock},
		{"mz-a\n10.0.0.66 evil", "10.0.0.1\n", "", "", "", stock},
		{"10.0.0.1", "abc", "_", "", "", stock},
	}
	for _, s := range seeds {
		f.Add(s.host, s.ip, s.aliases, s.state, s.mode, s.content, false)
		f.Add(s.host, s.ip, s.aliases, s.state, s.mode, s.content, true)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, host, ip, aliases, state, mode, content string, checkOnly bool) {
		p := filepath.Join(t.TempDir(), "hosts")
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		in := inputs(map[string]string{"hostname": host, "ip": ip, "aliases": aliases, "state": state, "mode": mode, "file": p})
		same := func(when string) {
			if b, _ := os.ReadFile(p); !bytes.Equal(b, []byte(content)) {
				t.Fatalf("%s: the file changed to %q", when, b)
			}
		}

		a := newFake()
		check := &task.Run{CheckOnly: true}
		checkErr := run(check, a, in, "")
		same("checkOnly")
		if checkErr != nil && check.Changed {
			t.Fatalf("checkOnly failed (%v) but counts as changed", checkErr)
		}
		if checkOnly {
			return
		}
		r := &task.Run{}
		err := run(r, a, in, "")
		if (err == nil) != (checkErr == nil) {
			t.Fatalf("checkOnly error %v, real run error %v", checkErr, err)
		}
		if err != nil {
			same("after an error")
			if r.Changed || len(a.adds) > 0 {
				t.Fatalf("an error (%v) with changed %v, adds %v", err, r.Changed, a.adds)
			}
			return
		}
		if r.Changed != check.Changed {
			t.Fatalf("checkOnly changed %v, real run changed %v", check.Changed, r.Changed)
		}
		after, _ := os.ReadFile(p)
		if r.Changed == bytes.Equal(after, []byte(content)) {
			t.Fatalf("changed %v but the file went from %q to %q", r.Changed, content, after)
		}
		// The file now says what the inputs asked for.
		s, _ := parse(in, "")
		for _, n := range s.names {
			onIP, elsewhere := false, false
			for _, l := range textfile.Parse(after).Lines {
				if e, ok := parseLine(l); ok {
					for _, tk := range e.names {
						if strings.EqualFold(l[tk.start:tk.end], n) {
							onIP, elsewhere = onIP || e.ip == s.ip, elsewhere || e.ip != s.ip
						}
					}
				}
			}
			switch {
			case s.state == "absent" && (onIP || !s.hasIP && elsewhere),
				s.state == "present" && !onIP,
				s.state == "present" && s.mode == "set" && elsewhere:
				t.Fatalf("%s %s: %s on the address %v, on another %v; file %q", s.state, s.mode, n, onIP, elsewhere, after)
			}
		}
		again := &task.Run{}
		if err := run(again, a, in, ""); err != nil || again.Changed {
			b, _ := os.ReadFile(p)
			t.Fatalf("second run: %v, changed %v; file %q became %q", err, again.Changed, after, b)
		}
	})
}
