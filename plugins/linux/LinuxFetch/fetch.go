// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

// algo is the hash of checksum and remoteChecksum.
const algo = "sha1"

type opts struct {
	src, target      string // target is the copy's absolute path in the staging folder
	failOnMissing    bool
	validateChecksum bool
}

// hashFile is a variable so a test can make the copy look changed.
var hashFile = func(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return checksum.Sum(algo, f)
}

func run(r *task.Run) error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	remote, err := source(o)
	if remote == "" || err != nil {
		if err == nil { // missing or unreadable, and failOnMissing is false
			setOutputs("", "", "")
		}
		return err
	}
	local, err := current(o.target)
	if err != nil {
		return err
	}
	if local == remote {
		task.Log("%s is already in %s", o.src, o.target)
		setOutputs(o.target, local, remote)
		return nil
	}
	err = r.Change(fmt.Sprintf("copy %s to %s", o.src, o.target), func() error {
		if err := copyFile(o.src, o.target); err != nil {
			return err
		}
		if local, err = hashFile(o.target); err != nil {
			return fmt.Errorf("checksum of the copy: %w", err)
		}
		if local != remote {
			msg := fmt.Sprintf("the copy's %s is %s, the source's was %s: the file changed while it was copied", algo, local, remote)
			if o.validateChecksum {
				return errors.New(msg)
			}
			task.Warning(msg)
		}
		return nil
	})
	if err != nil {
		return err
	}
	setOutputs(o.target, local, remote)
	return nil
}

func setOutputs(dest, local, remote string) {
	task.SetOutput("dest", dest)
	task.SetOutput("checksum", local)
	task.SetOutput("remoteChecksum", remote)
}

// readInputs checks every input and works out the copy's path before any file is read.
func readInputs() (opts, error) {
	var o opts
	src, err := task.Required("src")
	if err != nil {
		return o, err
	}
	if bad(src) {
		return o, fmt.Errorf("the input src %q must be one line without control characters", src)
	}
	if !filepath.IsAbs(src) || dotDot(src) || filepath.Clean(src) == "/" {
		return o, fmt.Errorf("the input src %q must be the absolute path of a file, without .. parts", src)
	}
	dest, err := task.Required("dest")
	if err != nil {
		return o, err
	}
	if bad(dest) {
		return o, fmt.Errorf("the input dest %q must be one line without control characters", dest)
	}
	if dotDot(dest) || strings.HasPrefix(dest, "~") || strings.HasPrefix(dest, "-") {
		return o, fmt.Errorf("the input dest %q must be a path in the staging folder, without .. parts", dest)
	}
	flat, _, err := task.Bool("flat")
	if err != nil {
		return o, err
	}
	failOnMissing, set, err := task.Bool("failOnMissing")
	if err != nil {
		return o, err
	}
	o.failOnMissing = failOnMissing || !set
	validate, set, err := task.Bool("validateChecksum")
	if err != nil {
		return o, err
	}
	o.validateChecksum = validate || !set

	stage := os.Getenv("BUILD_ARTIFACTSTAGINGDIRECTORY")
	if stage == "" || !filepath.IsAbs(stage) {
		return o, errors.New("BUILD_ARTIFACTSTAGINGDIRECTORY is not set to an absolute path: run this task on an agent")
	}
	stage = filepath.Clean(stage)
	rel := dest
	if filepath.IsAbs(dest) {
		if rel, err = filepath.Rel(stage, filepath.Clean(dest)); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return o, fmt.Errorf("the input dest %s is outside the staging folder %s", dest, stage)
		}
	}
	intoFolder := strings.HasSuffix(dest, "/") || filepath.Clean(rel) == "."
	switch {
	case !flat:
		host, err := os.Hostname()
		if err != nil || host == "" || host == "." || host == ".." || strings.ContainsAny(host, `/\`) {
			return o, fmt.Errorf("cannot use the host name %q as a folder name: set flat to true", host)
		}
		o.target = filepath.Join(stage, rel, host, strings.TrimPrefix(filepath.Clean(src), "/"))
	case intoFolder:
		o.target = filepath.Join(stage, rel, filepath.Base(src))
	default:
		o.target = filepath.Join(stage, rel)
	}
	// The check above is by name; a link among the folders on the way could still lead elsewhere.
	if !fileattrs.Within(stage, filepath.Dir(o.target)) {
		return o, fmt.Errorf("the input dest %s leads outside the staging folder %s through a link", dest, stage)
	}
	o.src = src
	return o, nil
}

// source checks src is a readable regular file and returns its checksum. It returns "" and no error when
// src is missing or unreadable and failOnMissing is false.
func source(o opts) (string, error) {
	fi, err := os.Stat(o.src)
	if err == nil && fi.IsDir() {
		return "", fmt.Errorf("the input src %s is a folder: LinuxFetch copies one file", o.src)
	}
	if err == nil && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("the input src %s is not a regular file", o.src)
	}
	var sum string
	if err == nil {
		sum, err = hashFile(o.src)
	}
	switch {
	case err == nil:
		return sum, nil
	case errors.Is(err, fs.ErrNotExist):
		err = fmt.Errorf("the input src %s does not exist", o.src)
	case errors.Is(err, fs.ErrPermission):
		err = fmt.Errorf("cannot read %s: needs root: run the agent as root", o.src)
	default:
		err = fmt.Errorf("read %s: %w", o.src, err)
	}
	if o.failOnMissing {
		return "", err
	}
	task.Log("Nothing fetched: %v", err)
	return "", nil
}

// current is the checksum of the copy already at target, "" when there is none or it is a link.
func current(target string) (string, error) {
	fi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", err
	case fi.IsDir():
		return "", fmt.Errorf("%s is a folder: end dest with / to copy into it", target)
	case !fi.Mode().IsRegular():
		return "", nil // a link or other entry is replaced, never followed
	}
	return hashFile(target)
}

// copyFile writes src to a temp file beside target and renames it into place, with src's permission bits,
// so a reader never sees half a file.
func copyFile(src, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".mz-fetch-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	if _, err = io.Copy(tmp, in); err == nil {
		err = tmp.Chmod(fi.Mode().Perm())
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

func bad(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f })
}

func dotDot(p string) bool { return slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") }
