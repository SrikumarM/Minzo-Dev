// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// machine is a fake: a mountinfo file and an fstab in a temp folder, folders that exist, and every changing call.
type machine struct {
	dir, fstab, mountinfo string
	dirs                  map[string]bool
	calls                 []string
	euid                  int
	fail                  error
	missing               string // a tool that is not on PATH
}

func newMachine(t *testing.T, fstab string, mounts ...string) *machine {
	t.Helper()
	task.Out = io.Discard
	m := &machine{dir: t.TempDir(), dirs: map[string]bool{}}
	m.fstab, m.mountinfo = filepath.Join(m.dir, "fstab"), filepath.Join(m.dir, "mountinfo")
	info := "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n"
	for i, p := range mounts {
		info += strings.Repeat("3", i+1) + " 22 8:17 / " + p + " rw shared:2 - ext4 /dev/sdb1 rw\n"
	}
	if fstab != "" {
		m.write(t, fstab)
	}
	if err := os.WriteFile(m.mountinfo, []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INPUT_FSTAB", m.fstab)
	return m
}

func (m *machine) write(t *testing.T, s string) {
	if err := os.WriteFile(m.fstab, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) read(t *testing.T) string {
	b, err := os.ReadFile(m.fstab)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (m *machine) sys() sys {
	return sys{mountinfo: m.mountinfo, euid: func() int { return m.euid }, has: func(n string) bool { return n != m.missing },
		run: func(name string, args ...string) error {
			m.calls = append(m.calls, name+" "+strings.Join(args, " "))
			return m.fail
		},
		mkdir:  func(p string) error { m.calls = append(m.calls, "mkdir "+p); m.dirs[p] = true; return nil },
		exists: func(p string) bool { return m.dirs[p] }}
}

func (m *machine) run(t *testing.T, checkOnly bool) (bool, error) {
	t.Helper()
	m.calls = nil
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, m.sys())
	return r.Changed, err
}

func setInputs(t *testing.T, kv ...string) {
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
}

const header = "# /etc/fstab: static file system information.\nUUID=abc / ext4 errors=remount-ro 0 1\n"

func TestRun(t *testing.T) {
	data := []string{"PATH", "/mnt/data", "SRC", "/dev/sdb1", "FSTYPE", "ext4"}
	tests := []struct {
		name      string
		inputs    []string
		fstab     string
		mounts    []string
		dirExists bool
		checkOnly bool
		calls     string
		changed   bool
		want      string // the fstab after the run
	}{
		{"mount from nothing", data, header, nil, false, false,
			"mkdir /mnt/data|mount -t ext4 -o defaults -- /dev/sdb1 /mnt/data", true,
			header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n"},
		{"mounted is kept, spacing too", data, header + "/dev/sdb1\t/mnt/data   ext4 defaults\n", []string{"/mnt/data"}, true, false,
			"", false, header + "/dev/sdb1\t/mnt/data   ext4 defaults\n"},
		{"new options remount", append(data, "OPTS", "ro,noatime"), header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n", []string{"/mnt/data"}, true, false,
			"mount -o remount,ro,noatime -- /mnt/data", true, header + "/dev/sdb1 /mnt/data ext4 ro,noatime 0 0\n"},
		{"line there, not mounted", data, "/dev/sdb1 /mnt/data ext4 defaults 0 0\n", nil, true, false,
			"mount -t ext4 -o defaults -- /dev/sdb1 /mnt/data", true, "/dev/sdb1 /mnt/data ext4 defaults 0 0\n"},
		{"checkOnly changes nothing", data, header, nil, false, true, "", true, header},
		{"present adds only the line", append(data, "STATE", "present", "DUMP", "1", "PASSNO", "2"), header, nil, false, false,
			"", true, header + "/dev/sdb1 /mnt/data ext4 defaults 1 2\n"},
		{"present is kept", append(data, "STATE", "present"), header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n", nil, false, false,
			"", false, header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n"},
		{"present replaces and drops duplicates", append(data, "STATE", "present"),
			"/dev/old /mnt/data xfs defaults 0 0\n# keep\n/dev/old2 /mnt/data/ ext4 defaults 0 0\n", nil, false, false,
			"", true, "/dev/sdb1 /mnt/data ext4 defaults 0 0\n# keep\n"},
		{"present makes a missing fstab", append(data, "STATE", "present"), "", nil, false, false,
			"", true, "/dev/sdb1 /mnt/data ext4 defaults 0 0\n"},
		{"spaces are escaped", []string{"PATH", "/mnt/my data", "SRC", "//srv/my share", "FSTYPE", "cifs", "STATE", "present"}, "", nil, false, false,
			"", true, `//srv/my\040share /mnt/my\040data cifs defaults 0 0` + "\n"},
		{"escaped line is kept", []string{"PATH", "/mnt/my data", "SRC", "//srv/my share", "FSTYPE", "cifs"},
			`//srv/my\040share /mnt/my\040data cifs defaults 0 0` + "\n", []string{`/mnt/my\040data`}, true, false,
			"", false, `//srv/my\040share /mnt/my\040data cifs defaults 0 0` + "\n"},
		{"nfs source", []string{"PATH", "/srv/nfs", "SRC", "files:/export", "FSTYPE", "nfs", "OPTS", "rw,soft"}, "", nil, true, false,
			"mount -t nfs -o rw,soft -- files:/export /srv/nfs", true, "files:/export /srv/nfs nfs rw,soft 0 0\n"},
		{"unmount keeps the line", []string{"PATH", "/mnt/data", "STATE", "unmounted"}, header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n", []string{"/mnt/data"}, true, false,
			"umount -- /mnt/data", true, header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n"},
		{"unmounted is kept", []string{"PATH", "/mnt/data", "STATE", "unmounted"}, header, nil, true, false, "", false, header},
		{"absent unmounts and removes", []string{"PATH", "/mnt/data", "STATE", "absent"}, header + "/dev/sdb1 /mnt/data ext4 defaults 0 0\n", []string{"/mnt/data"}, true, false,
			"umount -- /mnt/data", true, header},
		{"absent is kept", []string{"PATH", "/mnt/data", "STATE", "absent"}, header, nil, false, false, "", false, header},
		{"absent leaves a missing fstab missing", []string{"PATH", "/mnt/data", "STATE", "absent"}, "", nil, false, false, "", false, ""},
		{"remount always", []string{"PATH", "/mnt/data", "STATE", "remounted"}, header, []string{"/mnt/data"}, true, false,
			"mount -o remount -- /mnt/data", true, header},
		{"remount with options", []string{"PATH", "/mnt/data/", "STATE", "remounted", "OPTS", "ro"}, header, []string{"/mnt/data"}, true, false,
			"mount -o remount,ro -- /mnt/data", true, header},
		{"remount checkOnly", []string{"PATH", "/mnt/data", "STATE", "remounted"}, header, []string{"/mnt/data"}, true, true, "", true, header},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMachine(t, tt.fstab, tt.mounts...)
			setInputs(t, tt.inputs...)
			if tt.dirExists {
				m.dirs[filepath.ToSlash(strings.TrimSuffix(tt.inputs[1], "/"))] = true
			}
			changed, err := m.run(t, tt.checkOnly)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(m.calls, "|"); got != tt.calls || changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, changed, tt.calls, tt.changed)
			}
			if got := m.read(t); got != tt.want {
				t.Errorf("fstab\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// A second identical run after a real one changes nothing.
func TestSecondRun(t *testing.T) {
	m := newMachine(t, header)
	setInputs(t, "PATH", "/mnt/data", "SRC", "UUID=1234-ABCD", "FSTYPE", "vfat", "OPTS", "noauto,user")
	if changed, err := m.run(t, false); err != nil || !changed {
		t.Fatalf("first run: changed %v, %v", changed, err)
	}
	m2 := newMachine(t, m.read(t), "/mnt/data")
	m2.dirs["/mnt/data"] = true
	if changed, err := m2.run(t, false); err != nil || changed || len(m2.calls) != 0 {
		t.Errorf("second run: changed %v, calls %q, %v", changed, m2.calls, err)
	}
}

func TestRunErrors(t *testing.T) {
	t.Run("remount of an unmounted path", func(t *testing.T) {
		m := newMachine(t, header)
		setInputs(t, "PATH", "/mnt/data", "STATE", "remounted")
		for _, checkOnly := range []bool{false, true} {
			if _, err := m.run(t, checkOnly); err == nil || !strings.Contains(err.Error(), "not mounted") || len(m.calls) != 0 {
				t.Errorf("err %v, calls %q", err, m.calls)
			}
		}
	})
	t.Run("not root", func(t *testing.T) {
		m := newMachine(t, header, "/mnt/data")
		m.euid = 1000
		setInputs(t, "PATH", "/mnt/data", "STATE", "unmounted")
		// The root check runs before r.Change, so nothing is reported as changed.
		if changed, err := m.run(t, false); err == nil || !strings.Contains(err.Error(), "needs root") || len(m.calls) != 0 || changed {
			t.Errorf("err %v, calls %q, changed %v", err, m.calls, changed)
		}
		if changed, err := m.run(t, true); err != nil || !changed { // checkOnly needs no root
			t.Errorf("checkOnly: changed %v, %v", changed, err)
		}
	})
	t.Run("missing tool", func(t *testing.T) {
		m := newMachine(t, header)
		m.dirs["/mnt/data"] = true
		m.fail = errors.New("mount is not on PATH")
		setInputs(t, "PATH", "/mnt/data", "SRC", "/dev/sdb1", "FSTYPE", "ext4")
		if _, err := m.run(t, false); err == nil || !strings.Contains(err.Error(), "mount is not on PATH") {
			t.Errorf("err %v", err)
		}
	})
	// A missing tool is found before r.Change: nothing ran, and nothing is reported as changed.
	t.Run("missing tool before the change", func(t *testing.T) {
		m := newMachine(t, header, "/mnt/data")
		m.missing = "umount"
		setInputs(t, "PATH", "/mnt/data", "STATE", "unmounted")
		if changed, err := m.run(t, false); err == nil || !strings.Contains(err.Error(), "umount is not on PATH") || changed || len(m.calls) != 0 {
			t.Errorf("err %v, changed %v, calls %q", err, changed, m.calls)
		}
	})
	t.Run("unreadable mountinfo", func(t *testing.T) {
		m := newMachine(t, header)
		m.mountinfo = filepath.Join(m.dir, "none")
		setInputs(t, "PATH", "/mnt/data", "STATE", "unmounted")
		if _, err := m.run(t, false); err == nil || !strings.Contains(err.Error(), "current mounts") {
			t.Errorf("err %v", err)
		}
	})
	t.Run("fstab is a folder", func(t *testing.T) {
		m := newMachine(t, "")
		setInputs(t, "PATH", "/mnt/data", "STATE", "absent", "FSTAB", m.dir)
		if _, err := m.run(t, false); err == nil || !strings.Contains(err.Error(), "input fstab") {
			t.Errorf("err %v", err)
		}
	})
}

func TestParse(t *testing.T) {
	if e, ok := parseLine("LABEL=x /a ext4"); !ok || e != (entry{"LABEL=x", "/a", "ext4", "defaults", "0", "0"}) {
		t.Errorf("short line: %v %v", e, ok)
	}
	for _, l := range []string{"", "   ", "# /dev/x /a ext4", "#/dev/x /a", "single"} {
		if _, ok := parseLine(l); ok {
			t.Errorf("%q parsed as a line", l)
		}
	}
	if got := unescape(`a\040b\011c\134d\777`); got != "a b\tc\\d\\777" {
		t.Errorf("unescape %q", got)
	}
	d := textfile.Parse([]byte("x /b ext4 defaults 0 0\n"))
	if setLine(d, "/a", nil) || len(d.Lines) != 1 {
		t.Errorf("removing a missing line edited %q", d.Lines)
	}
}
