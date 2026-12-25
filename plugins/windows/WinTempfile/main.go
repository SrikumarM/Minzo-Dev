// SPDX-License-Identifier: Apache-2.0

// WinTempfile creates a new file or folder with a unique name on the agent's Windows machine and sets its path as an output.
package main

import (
	"os"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, osSystem{}) })
}

// osSystem works on the real file system. Go's os package already makes a unique name on Windows, so it is the same on every OS.
type osSystem struct{}

func (osSystem) TempDir() string                    { return os.TempDir() }
func (osSystem) Stat(p string) (os.FileInfo, error) { return os.Stat(p) }

func (osSystem) Create(dir, pattern string, folder bool) (string, error) {
	if folder {
		return os.MkdirTemp(dir, pattern)
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
