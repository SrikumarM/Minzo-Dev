// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

const existing = "MAILTO=me\n# minzo: backup\n0 1 * * * /bin/old\n"

// prepare is a crontab holding existing and a /etc/cron.d holding a file myapp, under dir.
func prepare(t *testing.T, dir string) (string, negtest.Try) {
	if err := os.MkdirAll(filepath.Join(dir, "etc", "cron.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "etc", "cron.d", "myapp"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fake{text: existing}
	return dir, func(checkOnly bool) (bool, []string, error) {
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, system{crontab: f.run, root: dir})
		return r.Changed, f.writes, err
	}
}

// Every bad input fails before crontab installs anything or a file changes.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "backup", "JOB": "/bin/backup", "MINUTE": "0", "HOUR": "2", "USER": "root"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	inFile := w("CRONFILE", "myapp")
	envVar := negtest.With(base, "ENV", "true", "NAME", "PATH", "MINUTE", "", "HOUR", "")
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name too long", w("NAME", strings.Repeat("a", 101)), "input name"},
		{"name with a slash", w("NAME", "a/b"), "input name"},
		{"name with a tab", w("NAME", "a\tb"), "input name"},
		{"env name with a space", w("ENV", "true", "MINUTE", "", "HOUR", "", "NAME", "my var"), "input name"},
		{"env name with a digit first", w("ENV", "true", "MINUTE", "", "HOUR", "", "NAME", "1X"), "input name"},
		{"job missing", w("JOB", ""), "input job is required"},
		{"job spaces", w("JOB", "  \t "), "input job is required"},
		{"job only a newline", w("JOB", "\n"), "input job is required"},
		{"job with a newline", w("JOB", "x\necho INJECTED"), "input job"},
		{"job with a carriage return", w("JOB", "x\recho INJECTED"), "input job"},
		{"job with a newline in a file", negtest.With(inFile, "JOB", "x\n* * * * * root echo INJECTED"), "input job"},
		{"minute abc", w("MINUTE", "abc"), "input minute"},
		{"minute -1", w("MINUTE", "-1"), "input minute"},
		{"minute huge", w("MINUTE", "99999999999999999999"), "input minute"},
		{"minute 60", w("MINUTE", "60"), "input minute"},
		{"minute with a space", w("MINUTE", "1 2"), "input minute"},
		{"minute step 0", w("MINUTE", "*/0"), "input minute"},
		{"hour 24", w("HOUR", "24"), "input hour"},
		{"day 0", w("DAY", "0"), "input day"},
		{"day 32", w("DAY", "32"), "input day"},
		{"month 13", w("MONTH", "13"), "input month"},
		{"month name unknown", w("MONTH", "janu"), "input month"},
		{"weekday 8", w("WEEKDAY", "8"), "input weekday"},
		{"weekday backwards", w("WEEKDAY", "fri-mon"), "input weekday"},
		{"special unknown", w("MINUTE", "", "HOUR", "", "SPECIAL", "often"), "input special"},
		{"special with an @", w("MINUTE", "", "HOUR", "", "SPECIAL", "@daily"), "input special"},
		{"special and minute", w("SPECIAL", "daily"), "input minute"},
		{"special and weekday", w("MINUTE", "", "HOUR", "", "WEEKDAY", "1", "SPECIAL", "daily"), "input weekday"},
		{"env and minute", w("ENV", "true", "NAME", "MAILTO"), "input minute"},
		{"env and special", w("ENV", "true", "NAME", "MAILTO", "MINUTE", "", "HOUR", "", "SPECIAL", "daily"), "input special"},
		{"env yes", w("ENV", "yes"), "input env"},
		{"disabled yes", w("DISABLED", "yes"), "input disabled"},
		{"disabled 1", w("DISABLED", "1"), "input disabled"},
		{"state unknown", w("STATE", "deleted"), "input state"},
		{"state injection", w("STATE", "absent;echo INJECTED"), "input state"},
		{"user with a slash", w("USER", "../root"), "input user"},
		{"user too long", w("USER", strings.Repeat("u", 33)), "input user"},
		{"user with a space", w("USER", "a b"), "input user"},
		{"cronFile relative path", negtest.With(inFile, "CRONFILE", "../../etc/passwd"), "input cronFile"},
		{"cronFile absolute path", negtest.With(inFile, "CRONFILE", "/etc/passwd"), "input cronFile"},
		{"cronFile root", negtest.With(inFile, "CRONFILE", "/"), "input cronFile"},
		{"cronFile dot dot", negtest.With(inFile, "CRONFILE", ".."), "input cronFile"},
		{"cronFile hidden", negtest.With(inFile, "CRONFILE", ".x"), "input cronFile"},
		{"cronFile with a dot", negtest.With(inFile, "CRONFILE", "app.sh"), "input cronFile"},
		{"cronFile folder", negtest.With(inFile, "CRONFILE", "a/b"), "input cronFile"},
		{"cronFile too long", negtest.With(inFile, "CRONFILE", strings.Repeat("f", 65)), "input cronFile"},
		{"bad minute in a file", negtest.With(inFile, "MINUTE", "x"), "input minute"},
		{"backup yes", w("BACKUP", "yes"), "input backup"},
		{"insertAfter without env", w("INSERTAFTER", "MAILTO"), "input insertAfter"},
		{"insertBefore without env", w("INSERTBEFORE", "MAILTO"), "input insertBefore"},
		{"insertAfter a regex", negtest.With(envVar, "INSERTAFTER", ".*"), "input insertAfter"},
		{"insertBefore with a space", negtest.With(envVar, "INSERTBEFORE", "MAIL TO"), "input insertBefore"},
		{"insertAfter and insertBefore", negtest.With(envVar, "INSERTAFTER", "MAILTO", "INSERTBEFORE", "MAILTO"), "insertAfter or insertBefore"},
		{"insertAfter a missing variable", negtest.With(envVar, "INSERTAFTER", "NOPE"), "NOPE"},
		{"insertBefore a missing variable in a file", negtest.With(envVar, "INSERTBEFORE", "NOPE", "CRONFILE", "myapp"), "NOPE"},
	}
	for _, in := range []struct{ name, want string }{{"NAME", "input name"}, {"MINUTE", "input minute"},
		{"WEEKDAY", "input weekday"}, {"USER", "input user"}, {"CRONFILE", "input cronFile"}, {"SPECIAL", "input special"}} {
		cases = append(cases, negtest.Inject(in.name, base, in.want)...)
	}
	for _, in := range []string{"INSERTAFTER", "INSERTBEFORE"} {
		cases = append(cases, negtest.Inject(in, envVar, "input insert")...)
	}
	negtest.Run(t, cases, prepare)
}

// FuzzInputs: no panic; a failed run changes nothing; a run that worked changes nothing when run again.
func FuzzInputs(f *testing.F) {
	f.Add("backup", "/bin/backup", "0", "*", "", "root", "", "", "", "")
	f.Add("backup", "/bin/backup", "", "", "daily", "app", "myapp", "", "true", "")
	f.Add("MAILTO", "ops@example.com", "", "", "", "root", "", "true", "", "")
	f.Add("backup", "", "", "", "", "root", "myapp", "", "", "absent")
	f.Add("x;echo INJECTED", "x\necho INJECTED", "$(echo)", "`x`", "often", "-u", "../x", "yes", "1", "gone")
	f.Add("-x", "a", "*/0", "fri-mon", "daily", "a b", "/", "", "", "")
	f.Add("a", "b", "60", "8", "", "root", "..", "", "", "")
	f.Add("a", "b", "1-5/2,*/7", "MON-fri", "", "root", "a.b", "false", "false", "present")
	f.Fuzz(func(t *testing.T, name, job, minute, weekday, special, user, cronFile, env, disabled, state string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "JOB": job, "MINUTE": minute, "WEEKDAY": weekday, "SPECIAL": special,
			"USER": user, "CRONFILE": cronFile, "ENV": env, "DISABLED": disabled, "STATE": state}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		dir := t.TempDir()
		_, try := prepare(t, dir)
		before := negtest.Snapshot(t, dir)
		changed, writes, err := try(false)
		if err != nil {
			if changed || len(writes) != 0 || negtest.Snapshot(t, dir) != before {
				t.Fatalf("failed with %v but changed something: %q", err, writes)
			}
			return
		}
		if changed, writes2, err := try(false); err != nil || changed || len(writes2) != len(writes) {
			t.Fatalf("second run: err %v changed %v writes %q", err, changed, writes2)
		}
	})
}
