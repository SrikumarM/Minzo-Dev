// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/protocol"
)

// runFileCopy copies the files under SourceFolder that Contents matches into TargetFolder
// (R1 to R3, KTD2). Every match is found before the first write, so a target inside the source
// is not copied again, and matches go in sorted order, so with flattenFolders the first of two
// files of one name is kept unless OverWrite lets the later one win. With OverWrite, a target
// file of the same size and SHA-256 as its source is left as it is. The output changed is true
// when the task wrote, emptied or created anything.
func runFileCopy(ctx context.Context, s *stepRun) (string, error) {
	s.setOutput("changed", "false")
	src := sourceFolder(s)
	target, err := inputPath(s, "TargetFolder")
	if err != nil {
		return "", err
	}
	retries, err := wholeInput(s, "retryCount", 0)
	if err != nil {
		return "", err
	}
	delay, err := wholeInput(s, "delayBetweenRetries", 1000)
	if err != nil {
		return "", err
	}
	matches, err := globFind(src, inputOr(s, "Contents", "**"), false, true)
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		if boolInput(s, "failOnEmpty", false) {
			return "", fmt.Errorf("no file under %s matches 'Contents', and failOnEmpty is set", src)
		}
		s.log("No files matched under " + src + ", so nothing was copied")
		return protocol.Succeeded, nil
	}
	// A pattern such as ../** can match outside SourceFolder; refuse before the clean or any copy.
	for _, p := range matches {
		if rel, err := filepath.Rel(src, p); err != nil || !filepath.IsLocal(rel) {
			return "", fmt.Errorf("the file %s is outside SourceFolder %s", p, src)
		}
	}
	if boolInput(s, "CleanTargetFolder", false) {
		// Only a target that exists and is empty stays as it was.
		if entries, err := os.ReadDir(target); err != nil || len(entries) > 0 {
			s.setOutput("changed", "true")
		}
		if err := cleanFolder(s, target); err != nil {
			return "", err
		}
		// A TargetFolder inside SourceFolder held matches the clean just removed.
		matches = slices.DeleteFunc(matches, func(p string) bool {
			rel, err := filepath.Rel(target, p)
			return err == nil && filepath.IsLocal(rel)
		})
	}
	overwrite, flatten, keepTime := boolInput(s, "OverWrite", false), boolInput(s, "flattenFolders", false), boolInput(s, "preserveTimestamp", false)
	copied, same, kept := 0, 0, 0
	for _, p := range matches {
		fi, err := os.Stat(p)
		if err != nil {
			return "", err
		}
		if fi.IsDir() { // a folder link, which is not followed
			continue
		}
		rel, _ := filepath.Rel(src, p) // inside src, checked above
		if flatten {
			rel = filepath.Base(rel)
		}
		dst := filepath.Join(target, rel)
		if old, err := os.Lstat(dst); err == nil {
			if !overwrite {
				s.log("Skipped " + p + ": " + dst + " already exists and OverWrite is not set")
				kept++
				continue
			}
			if old.Mode().IsRegular() && old.Size() == fi.Size() && sameContent(p, dst) {
				s.log("Skipped " + p + ": " + dst + " has the same content")
				same++
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			if !boolInput(s, "ignoreMakeDirErrors", false) {
				return "", err
			}
			s.log("Could not create the folder " + filepath.Dir(dst) + ": " + err.Error())
		}
		for attempt := 0; ; attempt++ {
			if err = copyFile(ctx, p, dst, fi, keepTime); err == nil || attempt >= retries || ctx.Err() != nil {
				break
			}
			s.log(fmt.Sprintf("Copying %s failed, trying again in %d ms: %v", p, delay, err))
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(delay) * time.Millisecond):
			}
		}
		if err != nil {
			return "", fmt.Errorf("copy %s to %s: %w", p, dst, err)
		}
		s.log("Copied " + p + " to " + dst)
		s.setOutput("changed", "true")
		copied++
	}
	s.log(fmt.Sprintf("Copied %d files to %s, skipped %d with the same content and %d that exist because OverWrite is not set", copied, target, same, kept))
	return protocol.Succeeded, nil
}

// sameContent reports whether the files a and b have the same SHA-256; a file that cannot be
// read counts as different, so it is copied and the copy reports the error.
func sameContent(a, b string) bool {
	ha, err := fileSHA256(a)
	if err != nil {
		return false
	}
	hb, err := fileSHA256(b)
	return err == nil && ha == hb
}

// copyFile copies the file src, of info fi, to dst. An existing dst is removed first, its
// read-only bit cleared, so a read-only target is replaced on Windows too (KTD2). A dst that is src
// itself stays as it is.
func copyFile(ctx context.Context, src, dst string, fi fs.FileInfo, keepTime bool) error {
	if old, err := os.Lstat(dst); err == nil {
		if old.IsDir() {
			return fmt.Errorf("%s is a folder", dst)
		}
		if to, err := os.Stat(dst); err == nil && os.SameFile(fi, to) {
			return nil
		}
		if err := removeAll(dst); err != nil {
			return err
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, in})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && keepTime {
		err = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	}
	return err
}

// runFileDelete deletes the files and folders under SourceFolder that Contents matches, and
// with RemoveSourceFolder the folder itself (R4, KTD2). A link is removed, never its target.
func runFileDelete(_ context.Context, s *stepRun) (string, error) {
	src := sourceFolder(s)
	matches, err := globFind(src, inputOr(s, "Contents", "myFileShare"), true, boolInput(s, "RemoveDotFiles", false))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		s.log("No items matched under " + src + ", so nothing was deleted")
	}
	s.setOutput("changed", strconv.FormatBool(len(matches) > 0))
	for _, p := range matches {
		if err := removeAll(p); err != nil {
			return "", fmt.Errorf("delete %s: %w", p, err)
		}
		s.log("Deleted " + p)
	}
	if _, err := os.Lstat(src); err == nil && boolInput(s, "RemoveSourceFolder", false) {
		s.setOutput("changed", "true")
		if err := removeAll(src); err != nil {
			return "", fmt.Errorf("delete %s: %w", src, err)
		}
		s.log("Deleted " + src)
	}
	return protocol.Succeeded, nil
}

// removeAll removes p and everything under it, without following links. On Windows a
// read-only file or folder refuses deletion, so its read-only bit is cleared and it is tried
// once more (KTD2).
func removeAll(p string) error {
	err := os.RemoveAll(p)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink == 0 {
			_ = os.Chmod(q, 0o700)
		}
		return nil
	})
	return os.RemoveAll(p)
}

// cleanFolder empties dir, creating it when missing. It refuses a drive or share root, the
// workspace and the sources folder, which the job and its checkout own, and any folder that
// holds them, such as the agent's work folder (KTD3).
func cleanFolder(s *stepRun, dir string) error {
	d := filepath.Clean(dir)
	if isRoot(d) || within(s.workspace, d) || within(s.sources, d) {
		return fmt.Errorf("the task will not empty %s: it is a root folder, Pipeline.Workspace or Build.SourcesDirectory, or holds one of them", d)
	}
	entries, err := os.ReadDir(d)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if err := removeAll(filepath.Join(d, e.Name())); err != nil {
			return err
		}
	}
	s.log("Emptied " + d)
	return os.MkdirAll(d, 0o755)
}

// isRoot reports whether the clean path p is a root: /, a drive's root or a share's.
func isRoot(p string) bool {
	return len(p) <= len(filepath.VolumeName(p))+1
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// sourceFolder is the SourceFolder input, or Build.SourcesDirectory when it is empty.
func sourceFolder(s *stepRun) string {
	if v := s.inputs["SourceFolder"]; v != "" {
		return s.underWorkDir(v)
	}
	return s.sources
}

// inputOr is the input name, or the manifest default def with its macros expanded when the
// input is empty: the compiler leaves defaults to the runner.
func inputOr(s *stepRun, name, def string) string {
	if v := s.inputs[name]; v != "" {
		return v
	}
	return expr.ExpandMacros(def, s.j.vars.get)
}

// pick is the pickList value v as the option it names: the compiler matches options without
// case, so the runner does too.
func pick(v string, options ...string) string {
	for _, o := range options {
		if strings.EqualFold(o, v) {
			return o
		}
	}
	return v
}

// wholeInput is the input name as a whole number, 0 or more, or def when it is empty.
func wholeInput(s *stepRun, name string, def int) (int, error) {
	v := strings.TrimSpace(s.inputs[name])
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("the input '%s' is '%s': use a whole number, 0 or more", name, v)
	}
	return n, nil
}
