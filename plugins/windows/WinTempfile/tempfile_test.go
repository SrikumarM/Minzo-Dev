// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// recorder is the real file system with TEMP set to temp; it records every Create and can make it fail.
type recorder struct {
	osSystem
	temp      string
	creates   []string
	createErr error
}

func (r *recorder) TempDir() string { return r.temp }

func (r *recorder) Create(dir, pattern string, folder bool) (string, error) {
	r.creates = append(r.creates, dir+" "+pattern)
	if r.createErr != nil {
		return "", r.createErr
	}
	return r.osSystem.Create(dir, pattern, folder)
}

// runWith runs the task with the inputs set and returns the run, the error and the outputs.
func runWith(t *testing.T, sys system, inputs map[string]string) (*task.Run, error, map[string]string) {
	t.Helper()
	for _, k := range []string{"state", "path", "prefix", "suffix"} {
		t.Setenv("INPUT_"+task.EnvName(k), inputs[k])
	}
	var buf bytes.Buffer
	task.Out = &buf
	t.Cleanup(func() { task.Out = os.Stdout })
	r := &task.Run{CheckOnly: inputs["checkOnly"] == "true"}
	err := run(r, sys)
	out := map[string]string{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			out[name] = value
		}
	}
	return r, err, out
}

func TestCreate(t *testing.T) {
	for _, tc := range []struct {
		name           string
		inputs         map[string]string
		start, end     string
		folder, inTemp bool
	}{
		{"default file in TEMP", map[string]string{}, "mz.", "", false, true},
		{"folder in TEMP", map[string]string{"state": "directory"}, "mz.", "", true, true},
		{"State in capitals", map[string]string{"state": "FILE"}, "mz.", "", false, true},
		{"prefix and suffix in a folder", map[string]string{"prefix": "build-", "suffix": ".log"}, "build-", ".log", false, false},
		{"leading dash and spaces inside", map[string]string{"prefix": "-my tmp.", "suffix": "_x y.txt"}, "-my tmp.", "_x y.txt", false, false},
		{"folder with a suffix", map[string]string{"state": "directory", "suffix": "_work"}, "mz.", "_work", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp, dir := t.TempDir(), t.TempDir()
			if !tc.inTemp {
				tc.inputs["path"] = dir
			} else {
				dir = temp
			}
			rec := &recorder{temp: temp}
			r, err, out := runWith(t, rec, tc.inputs)
			if err != nil {
				t.Fatal(err)
			}
			p := out["path"]
			name := filepath.Base(p)
			if !r.Changed || filepath.Dir(p) != dir || !strings.HasPrefix(name, tc.start) || !strings.HasSuffix(name, tc.end) || len(name) <= len(tc.start+tc.end) {
				t.Fatalf("changed %v, path %q; want a new %s…%s in %s", r.Changed, p, tc.start, tc.end, dir)
			}
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() != tc.folder || (!tc.folder && fi.Size() != 0) {
				t.Fatalf("%s: %v %v", p, fi, err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 1 {
				t.Errorf("%d entries in %s, want only the new one", len(entries), dir)
			}
			// A second run makes another name: a temporary file is never "already there".
			_, err, out2 := runWith(t, rec, tc.inputs)
			if err != nil || out2["path"] == p || out2["path"] == "" {
				t.Errorf("second run: %v, path %q after %q", err, out2["path"], p)
			}
		})
	}
}

func TestCheckOnly(t *testing.T) {
	dir := t.TempDir()
	before := checktest.Snapshot(dir)
	rec := &recorder{temp: dir}
	r, err, out := runWith(t, rec, map[string]string{"state": "directory", "checkOnly": "true"})
	if err != nil || !r.Changed || len(rec.creates) != 0 || out["path"] != "" {
		t.Fatalf("checkOnly: %v, changed %v, creates %q, path %q", err, r.Changed, rec.creates, out["path"])
	}
	if _, ok := out["path"]; !ok {
		t.Error("checkOnly does not set path, so a later step would read the literal $(step.path)")
	}
	if checktest.Snapshot(dir) != before {
		t.Error("checkOnly changed the folder")
	}
	// checkOnly checks the folder as a real run would.
	r, err, _ = runWith(t, rec, map[string]string{"path": filepath.Join(dir, "gone"), "checkOnly": "true"})
	if err == nil || !strings.Contains(err.Error(), "does not exist") || r.Changed {
		t.Errorf("checkOnly, missing folder: %v, changed %v", err, r.Changed)
	}
}

func TestFolderProblems(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o644)
	for name, c := range map[string]struct{ path, want string }{
		"missing":      {filepath.Join(dir, "gone"), "does not exist"},
		"not a folder": {file, "is not a folder"},
	} {
		rec := &recorder{temp: dir}
		r, err, _ := runWith(t, rec, map[string]string{"path": c.path})
		if err == nil || !strings.Contains(err.Error(), c.want) || r.Changed || len(rec.creates) != 0 {
			t.Errorf("%s: %v, changed %v, creates %q", name, err, r.Changed, rec.creates)
		}
	}
	rec := &recorder{temp: filepath.Join(dir, "no-temp")}
	if _, err, _ := runWith(t, rec, map[string]string{}); err == nil || !strings.Contains(err.Error(), "leave the input path empty") {
		t.Errorf("missing TEMP: %v", err)
	}
}

func TestCreateFails(t *testing.T) {
	rec := &recorder{temp: t.TempDir(), createErr: errors.New("access is denied")}
	r, err, out := runWith(t, rec, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "access is denied") || !r.Changed || out["path"] != "" {
		t.Errorf("a failed create: %v, changed %v, outputs %q", err, r.Changed, out)
	}
}
