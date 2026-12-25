// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// fileStep is a step of task name@1 with inputs that runs after a failed step too; tasks_test.go
// has taskStep, but only off Windows.
func fileStep(name string, inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": name, "version": "1.0.0"}, "displayName", name, "condition", "always()")
}

// sourcesOf is the sources folder of a job run in work by fakeMessage.
func sourcesOf(work string) string { return filepath.Join(work, "12", "s") }

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestFileCopy covers AE1 and R3: a ! line drops source maps, and a flatten collision keeps the
// first file in sorted order with OverWrite false and the last with OverWrite true.
func TestFileCopy(t *testing.T) {
	for _, c := range []struct {
		overwrite string
		want      string
	}{{"false", "from a"}, {"true", "from b"}} {
		work := t.TempDir()
		src, dst := filepath.Join(work, "src"), filepath.Join(work, "dst")
		writeTree(t, src, map[string]string{"app.js": "app", "app.js.map": "map", "a/x.txt": "from a", "b/x.txt": "from b"})
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(
			fileStep("FileCopy", map[string]string{"SourceFolder": src, "Contents": "**\n!**/*.map", "TargetFolder": dst}),
			fileStep("FileCopy", map[string]string{"SourceFolder": src, "Contents": "**/x.txt", "TargetFolder": filepath.Join(dst, "flat"),
				"flattenFolders": "true", "OverWrite": c.overwrite})))
		wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
		if got := tree(t, dst); !slices.Equal(got, []string{"a/", "a/x.txt", "app.js", "b/", "b/x.txt", "flat/", "flat/x.txt"}) {
			t.Fatalf("tree %q", got)
		}
		if got := readFile(t, filepath.Join(dst, "flat", "x.txt")); got != c.want {
			t.Fatalf("OverWrite %s: %q, want %q", c.overwrite, got, c.want)
		}
		if c.overwrite == "false" && !slices.ContainsFunc(f.stepOutput(t, 2), func(l string) bool { return strings.Contains(l, "Skipped") }) {
			t.Fatalf("no skip logged: %q", f.stepOutput(t, 2))
		}
	}
}

// TestFileCopyIntoSource covers KTD2: a target inside the source copies each file once.
func TestFileCopyIntoSource(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "src")
	writeTree(t, src, map[string]string{"a.txt": "a", "d/b.txt": "b"})
	f := &fakeReports{}
	step := map[string]string{"SourceFolder": src, "TargetFolder": filepath.Join(src, "out")}
	// The second run cleans out/, which holds matches of the first run's copies.
	clean := map[string]string{"SourceFolder": src, "TargetFolder": filepath.Join(src, "out"), "CleanTargetFolder": "true"}
	runInWork(t, f, work, fakeMessage(fileStep("FileCopy", step), fileStep("FileCopy", clean)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := tree(t, src); !slices.Equal(got, []string{"a.txt", "d/", "d/b.txt", "out/", "out/a.txt", "out/d/", "out/d/b.txt"}) {
		t.Fatalf("tree %q", got)
	}
}

// TestFileCopyOntoItself: a target that is the source keeps the files, also with OverWrite.
func TestFileCopyOntoItself(t *testing.T) {
	work := t.TempDir()
	writeTree(t, work, map[string]string{"src/a.txt": "a"})
	src := filepath.Join(work, "src")
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("FileCopy", map[string]string{"SourceFolder": src, "TargetFolder": src, "OverWrite": "true"})))
	wantResults(t, f, protocol.Succeeded)
	if got := readFile(t, filepath.Join(src, "a.txt")); got != "a" {
		t.Fatalf("a.txt %q", got)
	}
}

// TestFileCopyOptions covers failOnEmpty, the default source folder, CleanTargetFolder,
// preserveTimestamp and a read-only target, which is overwritten.
func TestFileCopyOptions(t *testing.T) {
	work := t.TempDir()
	dst, dst2 := filepath.Join(work, "dst"), filepath.Join(work, "dst2")
	writeTree(t, sourcesOf(work), map[string]string{"a.txt": "new", "ro.txt": "new"})
	writeTree(t, dst, map[string]string{"old.txt": ""})
	writeTree(t, dst2, map[string]string{"ro.txt": "old"})
	for _, p := range []string{filepath.Join(dst, "old.txt"), filepath.Join(dst2, "ro.txt")} {
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(sourcesOf(work), "a.txt"), time.Unix(1e9, 0), time.Unix(1e9, 0)); err != nil {
		t.Fatal(err)
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		fileStep("FileCopy", map[string]string{"Contents": "*.none", "TargetFolder": dst}),
		fileStep("FileCopy", map[string]string{"Contents": "*.none", "TargetFolder": dst, "failOnEmpty": "true"}),
		fileStep("FileCopy", map[string]string{"Contents": "a.txt", "TargetFolder": dst, "CleanTargetFolder": "true", "preserveTimestamp": "true"}),
		fileStep("FileCopy", map[string]string{"Contents": "ro.txt", "TargetFolder": dst2, "OverWrite": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Succeeded)
	if got := tree(t, dst); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("tree %q", got)
	}
	if fi, err := os.Stat(filepath.Join(dst, "a.txt")); err != nil || !fi.ModTime().Equal(time.Unix(1e9, 0)) {
		t.Fatalf("timestamp %v: %v", fi, err)
	}
	if runtime.GOOS == "windows" { // root on Linux writes any file, so only Windows proves it
		if got := readFile(t, filepath.Join(dst2, "ro.txt")); got != "new" {
			t.Fatalf("read-only target %q", got)
		}
	}
}

// TestCleanFolderGuard covers KTD3: CleanTargetFolder refuses a root, the workspace and the
// sources folder.
func TestCleanFolderGuard(t *testing.T) {
	work := t.TempDir()
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = filepath.VolumeName(work) + `\`
	}
	f := &fakeReports{}
	steps := []map[string]any{}
	for _, d := range []string{root, `$(Pipeline.Workspace)`, `$(Build.SourcesDirectory)`} {
		steps = append(steps, fileStep("FileCopy", map[string]string{"SourceFolder": work, "Contents": "x", "TargetFolder": d, "CleanTargetFolder": "true"}))
	}
	writeTree(t, work, map[string]string{"x": ""})
	runInWork(t, f, work, fakeMessage(steps...))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Failed)
	wantIssue(t, f, 3, "will not empty")
	if _, err := os.Stat(filepath.Join(work, "x")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if !isRoot(`\\srv\share`) || !isRoot(`\\srv\share\`) {
			t.Fatal("a share root is not a root")
		}
	}
}

// TestFileDelete covers R4 and KTD2: no match succeeds with a log line, a folder match removes
// its tree, a link goes and its target stays, dot files need RemoveDotFiles, and
// RemoveSourceFolder removes the folder.
func TestFileDelete(t *testing.T) {
	work := t.TempDir()
	src, keep := filepath.Join(work, "src"), filepath.Join(work, "keep")
	writeTree(t, src, map[string]string{"TestResults/r.xml": "", "a.log": "", "b.txt": "", ".cache/x": "", "d/.e": ""})
	writeTree(t, keep, map[string]string{"k.txt": ""})
	links := os.Symlink(keep, filepath.Join(src, "link")) == nil
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		fileStep("FileDelete", map[string]string{"SourceFolder": src, "Contents": "*.none"}),
		fileStep("FileDelete", map[string]string{"SourceFolder": src, "Contents": "**/TestResults\n**/*.log\nlink\n**/.e"}),
		fileStep("FileDelete", map[string]string{"SourceFolder": src, "Contents": "*"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !slices.ContainsFunc(f.stepOutput(t, 1), func(l string) bool { return strings.Contains(l, "No items matched") }) {
		t.Fatalf("lines %q", f.stepOutput(t, 1))
	}
	if got := tree(t, src); !slices.Equal(got, []string{".cache/", ".cache/x"}) {
		t.Fatalf("tree %q", got)
	}
	if got := tree(t, keep); !slices.Equal(got, []string{"k.txt"}) {
		t.Fatalf("link target %q (links %v)", got, links)
	}
	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("FileDelete", map[string]string{"SourceFolder": src, "Contents": "*", "RemoveDotFiles": "true", "RemoveSourceFolder": "true"})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, src); got != nil {
		t.Fatalf("tree %q", got)
	}
}

// namedStep is fileStep with the step name, which a step needs for outputs.
func namedStep(task, name string, inputs map[string]string) map[string]any {
	return installStep(task, inputs, "name", name, "condition", "always()")
}

// TestFileCopySameContent: with OverWrite, a target of the same size and content is left as it
// is, time included, and a target that differs in content or size is replaced; changed is true
// only when a file was written, and the counts are logged. OverWrite false keeps every existing
// target as before.
func TestFileCopySameContent(t *testing.T) {
	work := t.TempDir()
	src, dst := filepath.Join(work, "src"), filepath.Join(work, "dst")
	writeTree(t, src, map[string]string{"same.txt": "same", "content.txt": "new-content", "size.txt": "x"})
	writeTree(t, dst, map[string]string{"same.txt": "same", "content.txt": "old-content", "size.txt": "longer"})
	old := time.Unix(1e9, 0)
	if err := os.Chtimes(filepath.Join(dst, "same.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	in := map[string]string{"SourceFolder": src, "TargetFolder": dst, "OverWrite": "true"}
	f := &fakeReports{}
	req := runInWork(t, f, work, fakeMessage(
		namedStep("FileCopy", "first", in),
		namedStep("FileCopy", "again", in),
		namedStep("FileCopy", "keep", map[string]string{"SourceFolder": src, "TargetFolder": dst}),
		namedStep("FileCopy", "none", map[string]string{"SourceFolder": src, "Contents": "*.none", "TargetFolder": dst}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if fi, err := os.Stat(filepath.Join(dst, "same.txt")); err != nil || !fi.ModTime().Equal(old) {
		t.Fatalf("the same file was rewritten: %v %v", fi, err)
	}
	for _, p := range []string{"content.txt", "size.txt"} {
		if got, want := readFile(t, filepath.Join(dst, p)), readFile(t, filepath.Join(src, p)); got != want {
			t.Errorf("%s is %q, want %q", p, got, want)
		}
	}
	out := outputsOf(t, req)
	for step, want := range map[string]string{"first": "true", "again": "false", "keep": "false", "none": "false"} {
		if out[step+".changed"] != want {
			t.Errorf("%s.changed = %q, want %q (outputs %v)", step, out[step+".changed"], want, out)
		}
	}
	for seq, want := range map[int]string{1: "Copied 2 files to " + dst + ", skipped 1 with the same content and 0 that exist",
		2: "Copied 0 files to " + dst + ", skipped 3 with the same content and 0 that exist",
		3: "Copied 0 files to " + dst + ", skipped 0 with the same content and 3 that exist"} {
		if !hasLine(t, f, seq, want) {
			t.Errorf("step %d has no %q: %q", seq, want, f.stepOutput(t, seq))
		}
	}
}

// TestFileDeleteChanged: changed is true only when something was deleted; a RemoveSourceFolder
// whose folder is gone deletes nothing.
func TestFileDeleteChanged(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "src")
	writeTree(t, src, map[string]string{"a.log": ""})
	f := &fakeReports{}
	req := runInWork(t, f, work, fakeMessage(
		namedStep("FileDelete", "none", map[string]string{"SourceFolder": src, "Contents": "*.none"}),
		namedStep("FileDelete", "some", map[string]string{"SourceFolder": src, "Contents": "*.log"}),
		namedStep("FileDelete", "folder", map[string]string{"SourceFolder": src, "Contents": "*.none", "RemoveSourceFolder": "true"}),
		namedStep("FileDelete", "gone", map[string]string{"SourceFolder": src, "Contents": "*.none", "RemoveSourceFolder": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	out := outputsOf(t, req)
	for step, want := range map[string]string{"none": "false", "some": "true", "folder": "true", "gone": "false"} {
		if out[step+".changed"] != want {
			t.Errorf("%s.changed = %q, want %q (outputs %v)", step, out[step+".changed"], want, out)
		}
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("the source folder is still there: %v", err)
	}
}
