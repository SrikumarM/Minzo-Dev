// SPDX-License-Identifier: Apache-2.0

// WinSlurp reads a small file on the agent's Windows machine and sets its bytes, base64 encoded, as an output; it changes nothing.
package main

import (
	"io"
	"os"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, osSystem{}) })
}

// osSystem reads the real file system. Go's os package is enough on Windows, so it is the same on every OS.
type osSystem struct{}

func (osSystem) Stat(p string) (os.FileInfo, error)   { return os.Stat(p) }
func (osSystem) Open(p string) (io.ReadCloser, error) { return os.Open(p) }
