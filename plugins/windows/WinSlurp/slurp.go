// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// system is every read WinSlurp makes.
type system interface {
	Stat(path string) (os.FileInfo, error) // through a link
	Open(path string) (io.ReadCloser, error)
}

// The agent applies a task.setvariable line only when the whole line fits its 32 KiB line limit.
// Base64 holds no character the logging command escapes, so the encoded content may fill the rest.
const (
	linePrefix = "##mz[task.setvariable variable=content;isOutput=true]"
	lineMax    = 32 << 10
	maxBytes   = (lineMax - len(linePrefix)) / 4 * 3
)

func run(_ *task.Run, sys system) error {
	src, err := task.Required("src")
	if err != nil {
		return err
	}
	if err := check.Path("src", src); err != nil {
		return err
	}
	b, err := read(sys, src)
	if err != nil {
		return err
	}
	task.SetOutput("content", base64.StdEncoding.EncodeToString(b))
	task.SetOutput("encoding", "base64")
	task.SetOutput("source", src)
	task.Log("Read %d bytes from %s", len(b), src)
	return nil
}

// read returns the whole file, never reading more than maxBytes+1 bytes, also when it grows meanwhile.
func read(sys system, src string) ([]byte, error) {
	tooBig := func(n int64) error {
		return fmt.Errorf("the file in the input src, %s, is %d bytes or more; WinSlurp reads at most %d bytes, what one output can carry", src, n, maxBytes)
	}
	fi, err := sys.Stat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the file in the input src, %s, does not exist", src)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", src, err)
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("the input src, %s, is a folder; give a file", src)
	}
	if fi.Size() > int64(maxBytes) {
		return nil, tooBig(fi.Size())
	}
	f, err := sys.Open(src)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", src, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", src, err)
	}
	if len(b) > maxBytes {
		return nil, tooBig(int64(len(b)))
	}
	return b, nil
}
