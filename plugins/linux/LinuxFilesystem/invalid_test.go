// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before any tool changes the device; the fake records every changing call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"DEVICE": "/data/img", "FSTYPE": "ext4", "OPTS": "-Ldata", "FORCE": "true", "RESIZEFS": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"device missing", w("DEVICE", ""), "device is required"},
		{"device spaces", w("DEVICE", "   "), "device is required"},
		{"device only a newline", w("DEVICE", "\n"), "device is required"},
		{"device relative", w("DEVICE", "data/img"), "not an absolute path"},
		{"device dot relative", w("DEVICE", "./img"), "not an absolute path"},
		{"device a folder", w("DEVICE", "{wd}"), "{wd} does not exist"},
		{"device root", w("DEVICE", "/"), "not a clean path"},
		{"device dot dot", w("DEVICE", "/data/../dev/sdb"), "not a clean path"},
		{"device trailing slash", w("DEVICE", "/data/img/"), "not a clean path"},
		{"device double slash", w("DEVICE", "//data/img"), "not a clean path"},
		{"device tab inside", w("DEVICE", "/data/\timg"), "control character"},
		{"device does not exist", w("DEVICE", "/data/none"), "does not exist"},
		{"device in proc", w("DEVICE", "/dev/dir"), "points into /proc/self/mem"},
		{"fstype missing", w("FSTYPE", ""), "fstype is required"},
		{"fstype spaces", w("FSTYPE", "  "), "fstype is required"},
		{"fstype unknown", w("FSTYPE", "ntfs"), "input fstype"},
		{"fstype ext2", w("FSTYPE", "ext2"), "input fstype"},
		{"fstype injection", w("FSTYPE", "ext4;echo INJECTED"), "input fstype"},
		{"fstype as option", w("FSTYPE", "-t"), "input fstype"},
		{"opts without dash", w("OPTS", "data"), `opts has "data"`},
		{"opts value apart", w("OPTS", "-L mydisk"), `opts has "mydisk"`},
		{"opts double dash", w("OPTS", "--"), `opts has "--"`},
		{"opts lone dash", w("OPTS", "-"), `opts has "-"`},
		{"opts slash", w("OPTS", "-d/etc"), "input opts"},
		{"opts tab", w("OPTS", "-q\t-F"), "input opts"},
		{"opts newline", w("OPTS", "-q\n-F"), "input opts"},
		{"opts caret", w("OPTS", "-O^has_journal"), "input opts"},
		{"opts star", w("OPTS", "-E*"), "input opts"},
		{"force yes", w("FORCE", "yes"), "input force"},
		{"force 1", w("FORCE", "1"), "input force"},
		{"force injection", w("FORCE", "true;echo INJECTED"), "input force"},
		{"resizefs on", w("RESIZEFS", "on"), "input resizefs"},
		{"resizefs -1", w("RESIZEFS", "-1"), "input resizefs"},
		{"resizefs huge", w("RESIZEFS", strings.Repeat("9", 40)), "input resizefs"},
	}
	cases = append(cases, negtest.Inject("DEVICE", base, "input device")...)
	for _, p := range negtest.Injections {
		want := "input opts"
		if p[0] == "dash" || p[0] == "double dash" {
			continue // -x and --x are plain options, which opts takes
		}
		cases = append(cases, negtest.Case{Name: "OPTS " + p[0], In: w("OPTS", "-q "+p[1]), Want: want})
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := &fake{sig: "TYPE=xfs\n"} // another type, so a valid run with force would format
		m := &machine{root: tree(t, nil), run: f.run, stat: fakeStat}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, m)
			return r.Changed, f.calls, err
		}
	})
}

// The bad inputs on their own pass with good ones beside them: the base case formats.
func TestInvalidBaseIsValid(t *testing.T) {
	runCase(t, tc{name: "base", inputs: map[string]string{"OPTS": "-Ldata", "FORCE": "true", "RESIZEFS": "true"},
		f: fake{sig: "TYPE=xfs\n"}, calls: "mkfs.ext4 -F -Ldata -- /data/img", changed: true})
}

// checkOnly must be true or false too; task.Main reads it, so a bad one fails before run.
func TestCheckOnlyInvalid(t *testing.T) {
	for _, v := range []string{"yes", "1", "-1", "maybe"} {
		t.Setenv("INPUT_CHECKONLY", v)
		if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "input checkOnly") {
			t.Errorf("checkOnly %q: %v", v, err)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("/data/img", "ext4", "", "false", "false", false)
	f.Add("/data/img", "xfs", "-Ldata -f", "true", "true", true)
	f.Add("/dev/sdb", "swap", "", "true", "", false)
	f.Add("/data/big", "ext4", "", "", "true", false)
	f.Add("data/img", "ext4", "", "", "", false)
	f.Add("/data/../dev/sdb", "ext4", "", "", "", false)
	f.Add("/data/img", "ntfs", "", "", "", false)
	f.Add("/data/img", "ext4", "-L mydisk", "", "", false)
	f.Add("/data/img", "ext4", "--", "yes", "", false)
	f.Add("/data/img;echo INJECTED", "ext4", "$(echo INJECTED)", "", "", false)
	f.Add("/data/img", "ext4", "-q\n-F", "", "", false)
	f.Add("/data/img\x00", "ext4", "`x`", "1", "on", false)
	root := tree(f, nil) // read only, so the runs share it
	f.Fuzz(func(t *testing.T, device, fstype, opts, force, resize string, checkOnly bool) {
		task.Out = io.Discard
		for k, v := range map[string]string{"DEVICE": device, "FSTYPE": fstype, "OPTS": opts, "FORCE": force, "RESIZEFS": resize} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, v)
		}
		fk := &fake{sig: "TYPE=btrfs\n"}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, &machine{root: root, run: fk.run, stat: fakeStat})
		if err != nil && len(fk.calls) != 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, c := range fk.calls {
			a := strings.Fields(c)
			if len(a) < 3 || a[len(a)-2] != "--" || !strings.HasPrefix(a[len(a)-1], "/") {
				t.Fatalf("call %q does not end with -- and an absolute path", c)
			}
			for _, o := range a[1 : len(a)-2] {
				if !strings.HasPrefix(o, "-") {
					t.Fatalf("call %q passes %q, not an option", c, o)
				}
			}
		}
	})
}
