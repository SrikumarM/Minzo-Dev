// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// lineMax is the agent's limit on one log line (MaxLineBytes in deploy/client/internal/protocol). A longer
// task.setvariable line is cut and not applied, so the whole command, prefix and base64, must fit.
const lineMax = 32 << 10

// prefix is what task.SetOutput writes before the value of the content output.
const prefix = "##mz[task.setvariable variable=content;isOutput=true]"

// maxRaw is the largest file whose base64 fits the line; base64 needs no logging-command escapes.
const maxRaw = (lineMax - len(prefix)) / 4 * 3

func run(*task.Run) error {
	src, err := readInputs()
	if err != nil {
		return err
	}
	data, err := slurp(src)
	if err != nil {
		return err
	}
	task.Log("Read %d bytes from %s", len(data), src)
	task.SetOutput("source", src)
	task.SetOutput("encoding", "base64")
	task.SetOutput("content", base64.StdEncoding.EncodeToString(data))
	return nil
}

// readInputs checks src before the file is opened.
func readInputs() (string, error) {
	src, err := task.Required("src")
	if err != nil {
		return "", err
	}
	if strings.ContainsFunc(src, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return "", fmt.Errorf("the input src %q must be one line without control characters", src)
	}
	if !filepath.IsAbs(src) || slices.Contains(strings.Split(filepath.ToSlash(src), "/"), "..") {
		return "", fmt.Errorf("the input src %q must be an absolute path without .. parts", src)
	}
	return src, nil
}

// slurp reads src, refusing anything but a regular file and more than maxRaw bytes.
func slurp(src string) ([]byte, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, readErr(src, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the input src %s is not a regular file", src)
	}
	if fi.Size() > int64(maxRaw) {
		return nil, tooBig(src, fi.Size())
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, readErr(src, err)
	}
	defer f.Close()
	// One byte over the limit, in case the file grew since the stat.
	data, err := io.ReadAll(io.LimitReader(f, int64(maxRaw)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", src, err)
	}
	if len(data) > maxRaw {
		return nil, tooBig(src, int64(len(data)))
	}
	return data, nil
}

func readErr(src string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the input src %s does not exist", src)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("cannot read %s: needs root: run the agent as root", src)
	}
	return fmt.Errorf("read %s: %w", src, err)
}

func tooBig(src string, n int64) error {
	return fmt.Errorf("%s is %d bytes or more, over the %d bytes whose base64 fits one 32 KiB logging command line; use LinuxFetch for a larger file", src, n, maxRaw)
}
