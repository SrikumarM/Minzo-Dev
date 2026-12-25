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
)

// fake is crontab with one user's crontab in memory; writes records every install.
type fake struct {
	text   string
	none   bool  // the user has no crontab yet
	err    error // returned by every call
	writes []string
}

func (f *fake) run(stdin string, args ...string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if args[0] == "-l" {
		if f.none {
			return "", errors.New("crontab -l -u root: no crontab for root")
		}
		return f.text, nil
	}
	f.writes = append(f.writes, strings.Join(args, " ")+"|"+stdin)
	f.text, f.none = stdin, false
	return "", nil
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

const others = "MAILTO=me\r\n# keep\tthis\n*/5 * * * * other  job\n"

func TestCrontab(t *testing.T) {
	task.Out = io.Discard
	job := map[string]string{"NAME": "backup", "JOB": "/bin/backup", "MINUTE": "0", "HOUR": "2"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range job {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	entry := "# minzo: backup\n0 2 * * * /bin/backup\n"
	tests := []struct {
		name      string
		in        map[string]string
		old       string
		none      bool
		checkOnly bool
		want      string // the crontab after the run; changed is want != old
	}{
		{"add to no crontab", job, "", true, false, entry},
		{"add after the rest", job, others, false, false, others + entry},
		{"already there", job, others + entry, false, false, others + entry},
		{"checkOnly changes nothing", job, others, false, true, others},
		{"update keeps the rest", with("HOUR", "3"), others + entry + "@reboot x\n", false, false,
			others + "# minzo: backup\n0 3 * * * /bin/backup\n@reboot x\n"},
		{"last line without newline", job, "@reboot x", false, false, "@reboot x\n" + entry},
		{"absent removes only the entry", with("STATE", "absent"), "a\n" + entry + "b\n", false, false, "a\nb\n"},
		{"absent and missing", with("STATE", "absent", "JOB", ""), others, false, false, others},
		{"absent on no crontab", with("STATE", "absent"), "", true, false, ""},
		{"disabled", with("DISABLED", "true"), "", true, false, "# minzo: backup\n#0 2 * * * /bin/backup\n"},
		{"enable again", job, "# minzo: backup\n#0 2 * * * /bin/backup\n", false, false, entry},
		{"special", with("MINUTE", "", "HOUR", "", "SPECIAL", "Daily"), "", true, false, "# minzo: backup\n@daily /bin/backup\n"},
		{"env goes on top", map[string]string{"NAME": "MAILTO", "JOB": "ops@example.com", "ENV": "true"}, others, false, false,
			"# minzo: MAILTO\nMAILTO=ops@example.com\n" + others},
		{"a duplicate entry is dropped", job, entry + "x\n" + entry, false, false, entry + "x\n"},
		{"a marker without its line", job, "# minzo: backup\n# minzo: other\nz\n", false, false, entry + "# minzo: other\nz\n"},
		{"other entries are not touched", job, "# minzo: backup2\n1 1 * * * y\n", false, false, "# minzo: backup2\n1 1 * * * y\n" + entry},
		{"names and steps", with("MINUTE", "*/15", "HOUR", "8-18/2", "MONTH", "jan,jul", "WEEKDAY", "MON-fri"), "", true, false,
			"# minzo: backup\n*/15 8-18/2 * jan,jul MON-fri /bin/backup\n"},
		{"env after a variable", envVar("INSERTAFTER", "MAILTO"), others, false, false,
			"MAILTO=me\r\n# minzo: PATH\nPATH=/usr/bin\n# keep\tthis\n*/5 * * * * other  job\n"},
		{"env before a variable", envVar("INSERTBEFORE", "MAILTO"), others, false, false, "# minzo: PATH\nPATH=/usr/bin\n" + others},
		{"env before an entry goes above its marker", envVar("INSERTBEFORE", "MAILTO"), "x\n# minzo: MAILTO\nMAILTO=me\n", false, false,
			"x\n# minzo: PATH\nPATH=/usr/bin\n# minzo: MAILTO\nMAILTO=me\n"},
		{"env after a last line without newline", envVar("INSERTAFTER", "MAILTO"), "MAILTO = me", false, false,
			"MAILTO = me\n# minzo: PATH\nPATH=/usr/bin\n"},
		{"env already there stays in place", envVar("INSERTAFTER", "MAILTO"), "# minzo: PATH\nPATH=/bin\nMAILTO=me\n", false, false,
			"# minzo: PATH\nPATH=/usr/bin\nMAILTO=me\n"},
		{"env after, checkOnly", envVar("INSERTAFTER", "MAILTO"), others, false, true, others},
		{"shell syntax in the job is written as is", with("JOB", `cd /x && ./a "b" | c; $(d)`), "", true, false,
			"# minzo: backup\n0 2 * * * cd /x && ./a \"b\" | c; $(d)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := &fake{text: tt.old, none: tt.none}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, system{crontab: f.run}); err != nil {
				t.Fatal(err)
			}
			changed := tt.want != tt.old || tt.checkOnly
			if f.text != tt.want || r.Changed != changed {
				t.Errorf("crontab %q changed %v, want %q %v", f.text, r.Changed, tt.want, changed)
			}
			if len(f.writes) > 0 && !strings.HasPrefix(f.writes[0], "-u root -|") {
				t.Errorf("write %q", f.writes[0])
			}
			if tt.checkOnly || !changed {
				if len(f.writes) != 0 {
					t.Errorf("writes %q, want none", f.writes)
				}
				return
			}
			// A second run with the same inputs changes nothing.
			r = &task.Run{}
			f.writes = nil
			if err := run(r, system{crontab: f.run}); err != nil || r.Changed || len(f.writes) != 0 {
				t.Errorf("second run: err %v changed %v writes %q", err, r.Changed, f.writes)
			}
		})
	}
}

// envVar is the variable PATH=/usr/bin with the pairs kv over it.
func envVar(kv ...string) map[string]string {
	m := map[string]string{"NAME": "PATH", "JOB": "/usr/bin", "ENV": "true"}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func TestInsertNextToMissingVariable(t *testing.T) {
	task.Out = io.Discard
	for _, in := range []string{"INSERTAFTER", "INSERTBEFORE"} {
		t.Run(in, func(t *testing.T) {
			setInputs(t, envVar(in, "MAILTO"))
			f := &fake{text: "#MAILTO=commented\nMAILTOX=1\n"}
			r := &task.Run{}
			if err := run(r, system{crontab: f.run}); err == nil || !strings.Contains(err.Error(), "MAILTO") || r.Changed || len(f.writes) != 0 {
				t.Errorf("err %v changed %v writes %q", err, r.Changed, f.writes)
			}
		})
	}
}

func TestBackup(t *testing.T) {
	var log strings.Builder
	task.Out = &log
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	setInputs(t, map[string]string{"NAME": "a", "JOB": "b", "BACKUP": "true"})

	// No crontab yet: nothing to back up.
	f := &fake{none: true}
	if err := run(&task.Run{}, system{crontab: f.run}); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(tmp); len(files) != 0 {
		t.Errorf("backed up an empty crontab: %v", files)
	}
	// checkOnly writes no backup.
	f.text = others
	if err := run(&task.Run{CheckOnly: true}, system{crontab: f.run}); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(tmp); len(files) != 0 {
		t.Errorf("checkOnly backed up: %v", files)
	}
	t.Setenv("INPUT_JOB", "c")
	if err := run(&task.Run{}, system{crontab: f.run}); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(tmp)
	if len(files) != 1 || !strings.HasPrefix(files[0].Name(), "crontab-root-") {
		t.Fatalf("backups %v", files)
	}
	bak := filepath.Join(tmp, files[0].Name())
	data, _ := os.ReadFile(bak)
	fi, _ := os.Stat(bak)
	if string(data) != others || fi.Mode().Perm() != 0o600 {
		t.Errorf("backup %q mode %v", data, fi.Mode())
	}
	if !strings.Contains(log.String(), "variable=backupFile;isOutput=true]"+bak) {
		t.Errorf("no backupFile output in %q", log.String())
	}
	// Nothing to change: no new backup.
	if err := run(&task.Run{}, system{crontab: f.run}); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(tmp); len(files) != 1 {
		t.Errorf("backups %v after a run without change", files)
	}

	// In a cron.d file the copy goes beside it, ending in ~.
	root := t.TempDir()
	dir := filepath.Join(root, "etc", "cron.d")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "myapp"), []byte("SHELL=/bin/sh\n"), 0o644)
	t.Setenv("INPUT_CRONFILE", "myapp")
	if err := run(&task.Run{}, system{crontab: f.run, root: root}); err != nil {
		t.Fatal(err)
	}
	copies, _ := filepath.Glob(filepath.Join(dir, "myapp.*~"))
	if len(copies) != 1 {
		t.Fatalf("copies %v", copies)
	}
	if data, _ := os.ReadFile(copies[0]); string(data) != "SHELL=/bin/sh\n" {
		t.Errorf("copy %q", data)
	}
}

func TestCrontabRights(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "a", "JOB": "b", "USER": "app"})
	f := &fake{none: true}
	err := run(&task.Run{CheckOnly: true}, system{crontab: f.run, euid: 1000, self: "minzo"})
	if err == nil || !strings.Contains(err.Error(), "needs root") || len(f.writes) != 0 {
		t.Errorf("err %v writes %q", err, f.writes)
	}
	// The agent's own crontab needs no root.
	if err := run(&task.Run{}, system{crontab: f.run, euid: 1000, self: "app"}); err != nil || len(f.writes) != 1 {
		t.Errorf("own crontab: err %v writes %q", err, f.writes)
	}
}

func TestCrontabErrors(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "a", "JOB": "b", "USER": "nouser"})
	for _, msg := range []string{"crontab is not on PATH", "crontab -l -u nouser: user `nouser' unknown", "Permission denied"} {
		f := &fake{err: errors.New(msg)}
		if err := run(&task.Run{}, system{crontab: f.run}); err == nil || err.Error() != msg {
			t.Errorf("err %v, want %q", err, msg)
		}
	}
	// BusyBox says no crontab like this.
	f := &fake{}
	busy := func(stdin string, args ...string) (string, error) {
		if args[0] == "-l" {
			return "", errors.New("crontab -l -u nouser: crontab: can't open 'nouser': No such file or directory")
		}
		return f.run(stdin, args...)
	}
	if err := run(&task.Run{}, system{crontab: busy}); err != nil || f.text != "# minzo: a\n* * * * * b\n" {
		t.Errorf("busybox: err %v text %q", err, f.text)
	}
}

func TestCronFile(t *testing.T) {
	task.Out = io.Discard
	root := t.TempDir()
	dir := filepath.Join(root, "etc", "cron.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "myapp")
	setInputs(t, map[string]string{"NAME": "sync", "JOB": "/opt/sync", "MINUTE": "*/10", "USER": "app", "CRONFILE": "myapp"})
	noCrontab := func(string, ...string) (string, error) { t.Fatal("crontab ran"); return "", nil }
	s := system{crontab: noCrontab, root: root}

	r := &task.Run{CheckOnly: true}
	if err := run(r, s); err != nil || !r.Changed {
		t.Fatalf("checkOnly: err %v changed %v", err, r.Changed)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("checkOnly made the file: %v", err)
	}
	// Without root a checkOnly run still works, a real one fails.
	if err := run(&task.Run{CheckOnly: true}, system{crontab: noCrontab, root: root, euid: 1000}); err != nil {
		t.Errorf("checkOnly without root: %v", err)
	}
	if err := run(&task.Run{}, system{crontab: noCrontab, root: root, euid: 1000}); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("without root: %v", err)
	}

	for i, want := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, s); err != nil || r.Changed != want {
			t.Fatalf("run %d: err %v changed %v", i, err, r.Changed)
		}
	}
	data, _ := os.ReadFile(path)
	if got := string(data); got != "# minzo: sync\n*/10 * * * * app /opt/sync\n" {
		t.Errorf("file %q", got)
	}

	// Other lines stay; removing the last entry removes the file.
	os.WriteFile(path, []byte("SHELL=/bin/sh\n"+string(data)), 0o644)
	t.Setenv("INPUT_STATE", "absent")
	if err := run(&task.Run{}, s); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "SHELL=/bin/sh\n" {
		t.Errorf("file %q", data)
	}
	os.WriteFile(path, []byte("# minzo: sync\nx\n"), 0o644)
	if err := run(&task.Run{}, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the empty file is still there: %v", err)
	}
}

func TestTimeFields(t *testing.T) {
	ok := map[string][]string{
		"minute":  {"*", "0", "59", "*/1", "*/59", "0-59", "0-59/15", "1,2,3", "1-5,10-20/5,*/7", "05"},
		"hour":    {"23", "0-23/2"},
		"day":     {"1", "31", "1-15"},
		"month":   {"12", "jan", "DEC", "jan-jun", "1,feb"},
		"weekday": {"0", "7", "sun", "mon-fri", "Sat", "0-6/2"},
	}
	bad := map[string][]string{
		"minute":  {"", "60", "-1", "+1", "a", "*/0", "*/60", "1/5", "5-1", "1,,2", ",", "1-", "-", "*-5", "1 2", "100", "**", "1-5/", "/5"},
		"hour":    {"24"},
		"day":     {"0", "32"},
		"month":   {"0", "13", "jan/2", "foo", "dec-jan"},
		"weekday": {"8", "mo", "sunday"},
	}
	for _, f := range timeFields {
		for _, v := range ok[f.input] {
			if err := f.check(v); err != nil {
				t.Errorf("%s %q: %v", f.input, v, err)
			}
		}
		for _, v := range bad[f.input] {
			if err := f.check(v); err == nil || !strings.Contains(err.Error(), "input "+f.input) {
				t.Errorf("%s %q: err %v", f.input, v, err)
			}
		}
	}
}
