// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before anything is mounted, unmounted, made or written.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "/mnt/data", "SRC": "/dev/sdb1", "FSTYPE": "ext4", "OPTS": "defaults",
		"DUMP": "0", "PASSNO": "0", "STATE": "mounted", "FSTAB": "{dir}/fstab"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"path missing", w("PATH", ""), "path is required"},
		{"path spaces", w("PATH", "   "), "path is required"},
		{"path only a newline", w("PATH", "\n"), "path is required"},
		{"path relative", w("PATH", "mnt/data"), "input path"},
		{"path dot", w("PATH", "./data"), "input path"},
		{"path dotdot", w("PATH", "/mnt/../etc"), "input path"},
		{"path root", w("PATH", "/"), "root folder"},
		{"path double root", w("PATH", "//"), "root folder"},
		{"path root dot", w("PATH", "/."), "root folder"},
		{"path backslash", w("PATH", `/mnt\data`), "input path"},
		{"path tab", w("PATH", "/mnt/a\tb"), "input path"},
		{"path windows", w("PATH", `C:\mnt`), "input path"},
		{"src missing for mounted", w("SRC", ""), "src is required"},
		{"src missing for present", w("SRC", " ", "STATE", "present"), "src is required"},
		{"src comment", w("SRC", "#/dev/sdb1"), "input src"},
		{"src backslash", w("SRC", `\\srv\share`), "input src"},
		{"src tab", w("SRC", "/dev/a\tb"), "input src"},
		{"fstype missing", w("FSTYPE", ""), "fstype is required"},
		{"fstype upper", w("FSTYPE", "EXT4"), "input fstype"},
		{"fstype space", w("FSTYPE", "ext 4"), "input fstype"},
		{"fstype too long", w("FSTYPE", strings.Repeat("a", 33)), "input fstype"},
		{"opts space", w("OPTS", "ro, noatime"), "input opts"},
		{"opts leading comma", w("OPTS", ",ro"), "input opts"},
		{"opts quoted", w("OPTS", `context="a"`), "input opts"},
		{"dump abc", w("DUMP", "abc"), "input dump"},
		{"dump -1", w("DUMP", "-1"), "input dump"},
		{"dump 2", w("DUMP", "2"), "input dump"},
		{"dump huge", w("DUMP", "99999999999999999999"), "input dump"},
		{"passno 3", w("PASSNO", "3"), "input passno"},
		{"passno -1", w("PASSNO", "-1"), "input passno"},
		{"passno float", w("PASSNO", "1.5"), "input passno"},
		{"state unknown", w("STATE", "mount"), "input state"},
		{"state injection", w("STATE", "absent;echo INJECTED"), "input state"},
		{"checkOnly yes", w("CHECKONLY", "yes"), "input checkOnly"},
		{"fstab relative", w("FSTAB", "fstab"), "input fstab"},
		{"fstab dotdot", w("FSTAB", "{dir}/../fstab"), "input fstab"},
		{"fstab folder", w("FSTAB", "{dir}"), "input fstab"},
		{"unmount checks src too", w("STATE", "unmounted", "SRC", "x;echo INJECTED"), "input src"},
		{"remount of a path not mounted", w("STATE", "remounted"), "not mounted"},
	}
	for _, in := range []string{"PATH", "SRC", "FSTYPE", "OPTS"} {
		for _, c := range negtest.Inject(in, base, "input "+strings.ToLower(in)) {
			if in == "PATH" {
				c.In[in] = "/mnt/" + c.In[in] // keep it absolute, so the bad character is what fails
			}
			if c.Name == "PATH dash" || c.Name == "PATH double dash" {
				continue // /mnt/-x is a fine folder name: the path is absolute, so it is never an option
			}
			cases = append(cases, c)
		}
	}
	for _, in := range []string{"DUMP", "PASSNO", "STATE", "CHECKONLY"} {
		cases = append(cases, negtest.Inject(in, base, "input "+map[string]string{"DUMP": "dump", "PASSNO": "passno",
			"STATE": "state", "CHECKONLY": "checkOnly"}[in])...)
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		m := &machine{dir: dir, dirs: map[string]bool{}, mountinfo: filepath.Join(dir, "mountinfo")}
		if err := os.WriteFile(filepath.Join(dir, "fstab"), []byte(header), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(m.mountinfo, []byte("22 1 8:1 / / rw - ext4 /dev/sda1 rw\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			var err error
			if os.Getenv("INPUT_CHECKONLY") != "" { // as task.Main reads it
				if _, _, err = task.Bool("checkOnly"); err != nil {
					return false, m.calls, err
				}
			}
			err = run(r, m.sys())
			return r.Changed, m.calls, err
		}
	})
}

// FuzzInputs: no input panics, and an input that fails changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("/mnt/data", "/dev/sdb1", "ext4", "defaults", "0", "0", "mounted")
	f.Add("/mnt/my data", "//srv/my share", "cifs", "ro", "1", "2", "present")
	f.Add("/mnt/data", "", "", "", "", "", "absent")
	f.Add("/mnt/data", "", "", "", "", "", "remounted")
	f.Add("/", "x;echo INJECTED", "EXT4", " ro", "-1", "abc", "nope")
	f.Add("/mnt/../etc", "$(echo INJECTED)", "`x`", "a|b", "99999999999999999999", "3", "unmounted")
	f.Add("mnt", "-x", "--x", "x'y", "1.5", "", "present")
	f.Add("/mnt/a\nb", "#c", "a&&b", `x"y`, "", "", "mounted")
	f.Fuzz(func(t *testing.T, p, src, fstype, opts, dump, passno, state string) {
		for _, v := range []string{p, src, fstype, opts, dump, passno, state} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		m := newMachine(t, header, "/mnt/data")
		setInputs(t, "PATH", p, "SRC", src, "FSTYPE", fstype, "OPTS", opts, "DUMP", dump, "PASSNO", passno, "STATE", state)
		before := m.read(t)
		if _, err := m.run(t, false); err != nil {
			if len(m.calls) != 0 || !bytes.Equal([]byte(m.read(t)), []byte(before)) {
				t.Errorf("failed with %v after calls %q or an fstab edit", err, m.calls)
			}
			return
		}
		// The same inputs again in checkOnly succeed and leave the fstab as the real run wrote it.
		after := m.read(t)
		if _, err := m.run(t, true); err != nil || len(m.calls) != 0 || m.read(t) != after {
			t.Errorf("checkOnly rerun: %v, calls %q, fstab changed %v", err, m.calls, m.read(t) != after)
		}
	})
}
