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
	"minzo.dev/plugins/linux/internal/negtest"
)

// fake answers timedatectl show and records every other call, the ones that change the machine.
type fake struct {
	localRTC string
	calls    []string
}

func (f *fake) run(args ...string) (string, error) {
	if args[0] == "show" {
		if args[2] == "LocalRTC" {
			return f.localRTC + "\n", nil
		}
		return "Etc/UTC\n", nil
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	return "", nil
}

// fakeRoot is a machine folder with a few zone files and tables. localtime is "" for none, "file" for a
// copied zone file, else a link target; timezone is the content of /etc/timezone, "-" for none.
func fakeRoot(t *testing.T, dir, localtime, timezone string) string {
	t.Helper()
	zi := filepath.Join(dir, "usr", "share", "zoneinfo")
	files := map[string]string{"UTC": "TZif2 utc", "Etc/UTC": "TZif2 utc", "Asia/Singapore": "TZif2 sg",
		"posix/Asia/Singapore": "TZif2 sg", "zone.tab": "# tz zone descriptions", "Empty": ""}
	for name, data := range files {
		p := filepath.Join(zi, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	etc := filepath.Join(dir, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		t.Fatal(err)
	}
	switch localtime {
	case "":
	case "file":
		os.WriteFile(filepath.Join(etc, "localtime"), []byte("TZif2 utc"), 0o644)
	default:
		if err := os.Symlink(localtime, filepath.Join(etc, "localtime")); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	if timezone != "-" {
		os.WriteFile(filepath.Join(etc, "timezone"), []byte(timezone), 0o644)
	}
	return dir
}

func readState(t *testing.T, root string) (link, tz string) {
	link, _ = os.Readlink(filepath.Join(root, "etc", "localtime"))
	data, err := os.ReadFile(filepath.Join(root, "etc", "timezone"))
	if err != nil {
		data = []byte("-")
	}
	return filepath.ToSlash(link), string(data)
}

const sg = "/usr/share/zoneinfo/Asia/Singapore"

// The tests run on fakes, so timedatectl is on PATH unless a test says otherwise.
func init() { hasTimedatectl = func() bool { return true } }

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, localtime, timezone string
		systemd                   bool
		inputs                    map[string]string
		checkOnly                 bool
		calls                     string
		changed                   bool
		link, tz                  string // after the run; link "" is no link
	}{
		{"relink", "/usr/share/zoneinfo/Etc/UTC", "-", false, nil, false, "", true, sg, "-"},
		{"link is right", sg, "-", false, nil, false, "", false, sg, "-"},
		{"relative link is right", "../usr/share/zoneinfo/Asia/Singapore", "-", false, nil, false, "", false, "../usr/share/zoneinfo/Asia/Singapore", "-"},
		{"posix link differs", "/usr/share/zoneinfo/posix/Asia/Singapore", "-", false, nil, false, "", true, sg, "-"},
		{"link outside zoneinfo", "/opt/zoneinfo/Asia/Singapore", "-", false, nil, false, "", true, sg, "-"},
		{"copied file becomes a link", "file", "Asia/Singapore\n", false, nil, false, "", true, sg, "Asia/Singapore\n"},
		{"missing localtime", "", "-", false, nil, false, "", true, sg, "-"},
		{"stale /etc/timezone", sg, "Etc/UTC\n", false, nil, false, "", true, sg, "Asia/Singapore\n"},
		{"both stale", "/usr/share/zoneinfo/UTC", "UTC\n", false, nil, false, "", true, sg, "Asia/Singapore\n"},
		{"right /etc/timezone without newline", sg, "Asia/Singapore", false, nil, false, "", false, sg, "Asia/Singapore"},
		{"checkOnly changes nothing", "/usr/share/zoneinfo/UTC", "UTC\n", false, nil, true, "", true, "/usr/share/zoneinfo/UTC", "UTC\n"},
		{"systemd sets with timedatectl", "/usr/share/zoneinfo/UTC", "-", true, nil, false, "set-timezone -- Asia/Singapore", true, "/usr/share/zoneinfo/UTC", "-"},
		{"systemd, zone right", sg, "-", true, nil, false, "", false, sg, "-"},
		{"hwclock to local", sg, "-", true, map[string]string{"HWCLOCK": "local"}, false, "set-local-rtc 1", true, sg, "-"},
		{"hwclock UTC kept", sg, "-", true, map[string]string{"HWCLOCK": "utc"}, false, "", false, sg, "-"},
		{"zone and hwclock", "", "-", true, map[string]string{"HWCLOCK": "local"}, false, "set-timezone -- Asia/Singapore|set-local-rtc 1", true, "", "-"},
		{"systemd checkOnly", "", "-", true, map[string]string{"HWCLOCK": "local"}, true, "", true, "", "-"},
		{"UTC alias", "/usr/share/zoneinfo/Etc/UTC", "-", false, map[string]string{"NAME": "UTC"}, false, "", true, "/usr/share/zoneinfo/UTC", "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "Asia/Singapore")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			root := fakeRoot(t, t.TempDir(), tt.localtime, tt.timezone)
			before := negtest.Snapshot(t, root)
			f := &fake{localRTC: "no"}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, root, 0, tt.systemd, f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if link, tz := readState(t, root); link != tt.link || tz != tt.tz {
				t.Errorf("link %q timezone %q, want %q %q", link, tz, tt.link, tt.tz)
			}
			if tt.checkOnly && negtest.Snapshot(t, root) != before {
				t.Error("checkOnly changed the folder")
			}
			if tt.systemd || tt.checkOnly {
				return
			}
			// A second identical run finds nothing to do and leaves no temporary link behind.
			r = &task.Run{}
			if err := run(r, root, 0, false, f.run); err != nil || r.Changed {
				t.Errorf("second run: err %v changed %v", err, r.Changed)
			}
			if m, _ := filepath.Glob(filepath.Join(root, "etc", ".localtime*")); len(m) != 0 {
				t.Errorf("left %q", m)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	boom := errors.New("timedatectl is not on PATH")
	tests := []struct {
		name      string
		inputs    map[string]string
		euid      int
		systemd   bool
		checkOnly bool
		tdc       runner
		want      string
	}{
		{"needs root", nil, 1000, false, false, nil, "needs root"},
		{"needs root, systemd", nil, 1000, true, false, nil, "needs root"},
		{"hwclock without systemd", map[string]string{"HWCLOCK": "UTC"}, 0, false, false, nil, "needs systemd"},
		{"hwclock without systemd, checkOnly", map[string]string{"HWCLOCK": "UTC"}, 0, false, true, nil, "needs systemd"},
		{"timedatectl missing on show", map[string]string{"HWCLOCK": "UTC"}, 0, true, false,
			func(...string) (string, error) { return "", boom }, "not on PATH"},
		{"timedatectl missing on set", nil, 0, true, false,
			func(a ...string) (string, error) {
				if a[0] == "show" {
					return "", nil
				}
				return "", boom
			}, "not on PATH"},
		{"timedatectl not on PATH", nil, 0, true, false, nil, "timedatectl is not on PATH"},
		{"a table, not a zone", map[string]string{"NAME": "zone.tab"}, 0, false, false, nil, "not a zone file"},
		{"an empty file", map[string]string{"NAME": "Empty"}, 0, false, false, nil, "not a zone file"},
		{"a folder", map[string]string{"NAME": "Asia"}, 0, false, false, nil, "not a zone file"},
		{"unknown zone", map[string]string{"NAME": "Mars/Olympus"}, 0, false, false, nil, "tzdata"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "Asia/Singapore")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			root := fakeRoot(t, t.TempDir(), "/usr/share/zoneinfo/UTC", "UTC\n")
			before := negtest.Snapshot(t, root)
			if tt.name == "timedatectl not on PATH" {
				defer func() { hasTimedatectl = func() bool { return true } }()
				hasTimedatectl = func() bool { return false }
			}
			f := &fake{localRTC: "yes"}
			tdc := tt.tdc
			if tdc == nil {
				tdc = f.run
			}
			r := &task.Run{CheckOnly: tt.checkOnly}
			err := run(r, root, tt.euid, tt.systemd, tdc)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
			// Only the failing set ran inside a change; the root and tool checks come before r.Change.
			if r.Changed != (tt.name == "timedatectl missing on set") {
				t.Errorf("changed %v", r.Changed)
			}
			if negtest.Snapshot(t, root) != before {
				t.Error("the folder changed")
			}
		})
	}
}

// checkOnly needs no root rights.
func TestCheckOnlyWithoutRoot(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "Asia/Singapore")
	root := fakeRoot(t, t.TempDir(), "/usr/share/zoneinfo/UTC", "-")
	r := &task.Run{CheckOnly: true}
	if err := run(r, root, 1000, false, (&fake{}).run); err != nil || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}

func TestNoTzdata(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "UTC")
	if err := run(&task.Run{}, t.TempDir(), 0, false, (&fake{}).run); err == nil || !strings.Contains(err.Error(), "tzdata") {
		t.Errorf("err %v", err)
	}
}
