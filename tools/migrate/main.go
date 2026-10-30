// SPDX-License-Identifier: Apache-2.0

// Agenthall-migrate converts Azure Pipelines YAML into the platform's pipeline.yml format, offline,
// and reports what it cannot convert as TODO(ci-migrate) comments, a marker kept from before the
// rename to AgentHall (ADR 0032). See docs/migration/README.md.
package main

//go:generate go run gen.go

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const usage = "usage: Agenthall-migrate convert -i <input.yml> -o <output.yml> [--templates-dir <dir>]"

var todoLine = regexp.MustCompile(`^\s*# TODO\(ci-migrate\): (.*)$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run converts the files and returns the exit code: 0 clean, 2 when a TODO is left, 1 on a usage
// error or a file that cannot be read or parsed (then nothing is written).
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "convert" {
		fmt.Fprintln(stderr, usage)
		return 1
	}
	flags := flag.NewFlagSet("convert", flag.ContinueOnError)
	flags.SetOutput(stderr)
	in := flags.String("i", "", "input pipeline file")
	out := flags.String("o", "", "output file; may be the input file")
	dir := flags.String("templates-dir", "", "folder whose *.yml and *.yaml files are converted in place as well")
	if err := flags.Parse(args[1:]); err != nil || *in == "" || *out == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, usage)
		return 1
	}

	type file struct {
		src, dst string
		always   bool // write even when nothing changed
	}
	files := []file{{*in, *out, true}}
	if *dir != "" {
		err := filepath.WalkDir(*dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			// Symlinks are skipped, so that an in-place write never lands outside the folder.
			ext := filepath.Ext(p)
			if d.Type().IsRegular() && (ext == ".yml" || ext == ".yaml") && !samePath(p, *in) && !samePath(p, *out) {
				files = append(files, file{p, p, false})
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(stderr, "Agenthall-migrate:", err)
			return 1
		}
	}

	type result struct {
		dst   string
		data  []byte
		write bool
	}
	var results []result
	for _, f := range files {
		src, err := os.ReadFile(f.src)
		if err != nil {
			fmt.Fprintln(stderr, "Agenthall-migrate:", err)
			return 1
		}
		data, changed, err := convert(src)
		if err != nil {
			fmt.Fprintf(stderr, "Agenthall-migrate: %s: %v\n", f.src, err)
			return 1
		}
		if !f.always && !changed {
			data = src // a template with nothing to convert keeps its formatting
		}
		results = append(results, result{f.dst, data, f.always || changed})
	}

	// Every file is converted, then written to a temporary file beside it, before any is replaced,
	// so a parse or write error leaves all of them untouched and a crash never truncates one.
	var temps, dsts []string
	defer func() {
		for _, t := range temps {
			if t != "" {
				os.Remove(t) // left only when a later step failed
			}
		}
	}()
	for _, r := range results {
		if r.write {
			t, err := writeTemp(r.dst, r.data)
			if err != nil {
				fmt.Fprintln(stderr, "Agenthall-migrate:", err)
				return 1
			}
			temps, dsts = append(temps, t), append(dsts, r.dst)
		}
	}
	for i, t := range temps {
		if err := os.Rename(t, dsts[i]); err != nil {
			fmt.Fprintln(stderr, "Agenthall-migrate:", err)
			return 1
		}
		temps[i] = ""
	}
	written, todos := len(dsts), 0
	for _, r := range results {
		for i, line := range strings.Split(string(r.data), "\n") {
			if m := todoLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
				fmt.Fprintf(stdout, "%s:%d: TODO(ci-migrate): %s\n", r.dst, i+1, m[1])
				todos++
			}
		}
	}
	fmt.Fprintf(stdout, "converted %d file(s), %d TODO(s)\n", written, todos)
	if todos > 0 {
		return 2
	}
	return 0
}

// writeTemp writes data to a new temporary file in dst's folder, with dst's mode when dst exists,
// and returns its path.
func writeTemp(dst string, data []byte) (string, error) {
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(dst); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".Agenthall-migrate-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func samePath(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}
