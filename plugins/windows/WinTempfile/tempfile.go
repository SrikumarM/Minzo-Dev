// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// system is what WinTempfile reads and the one change it makes.
type system interface {
	TempDir() string
	Stat(path string) (os.FileInfo, error)
	// Create makes a new file (folder false) or folder in dir, named pattern with its * replaced by a random number.
	Create(dir, pattern string, folder bool) (string, error)
}

const defaultPrefix = "mz."

type inputs struct {
	folder       bool
	dir, pattern string
}

// readInputs checks every input before anything is read or made.
func readInputs(sys system) (inputs, error) {
	var in inputs
	state, err := task.Choice("state", "file", "directory")
	if err != nil {
		return in, err
	}
	in.folder = state == "directory"
	in.dir = task.Input("path")
	if in.dir == "" {
		in.dir = sys.TempDir()
	} else if err := check.Path("path", in.dir); err != nil {
		return in, err
	}
	prefix, suffix := task.Input("prefix"), task.Input("suffix")
	if prefix == "" {
		prefix = defaultPrefix
	}
	for _, p := range [][2]string{{"prefix", prefix}, {"suffix", suffix}} {
		if err := check.Line(p[0], p[1]); err != nil {
			return in, err
		}
		if strings.ContainsAny(p[1], `\/*`) {
			return in, fmt.Errorf("the input %s is %q; it cannot hold \\, / or *", p[0], p[1])
		}
	}
	if suffix != "" && strings.TrimRight(suffix, ". ") != suffix {
		return in, fmt.Errorf("the input suffix is %q; it cannot end in a dot or a space, which Windows drops from a name", suffix)
	}
	// The random part is at most 10 digits; check the longest name that can come out, as a path.
	name := prefix + "0123456789" + suffix
	if err := check.Path("prefix", filepath.Join(in.dir, name)); err != nil {
		return in, fmt.Errorf("the inputs prefix and suffix make names such as %s, which is not a valid name in %s: %w", name, in.dir, err)
	}
	in.pattern = prefix + "*" + suffix
	return in, nil
}

func run(r *task.Run, sys system) error {
	in, err := readInputs(sys)
	if err != nil {
		return err
	}
	fi, err := sys.Stat(in.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the folder %s does not exist; create it first or leave the input path empty", in.dir)
	}
	if err != nil {
		return fmt.Errorf("read the folder %s: %w", in.dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("the input path, %s, is not a folder", in.dir)
	}
	what := "file"
	if in.folder {
		what = "folder"
	}
	var made string
	err = r.Change(fmt.Sprintf("create a temporary %s %s in %s", what, in.pattern, in.dir), func() error {
		made, err = sys.Create(in.dir, in.pattern, in.folder)
		return err
	})
	if err != nil {
		return err
	}
	if made != "" {
		task.Log("Created %s", made)
	}
	task.SetOutput("path", made)
	return nil
}
