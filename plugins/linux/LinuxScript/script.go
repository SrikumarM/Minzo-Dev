// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// defaultShell runs a script whose first line names no interpreter.
const defaultShell = "/bin/sh"

// maxShebang is how much of the script's start is read for its #! line.
const maxShebang = 4096

// execFunc runs one command: cmdrun.Run, or a fake in tests.
type execFunc func(*task.Run, cmdrun.Cmd) (cmdrun.Result, error)

// run reads and checks every input, skips when a creates or removes gate says so, checks that
// the interpreter exists, and runs the script. The rc, stdout and stderr outputs are set on
// failure too.
func run(r *task.Run, execute execFunc) error {
	c, input, err := readInputs()
	if err != nil {
		return err
	}
	skip, err := cmdrun.Skip(c)
	if err != nil {
		return err
	}
	if skip {
		cmdrun.SetOutputs(cmdrun.Result{Skipped: true})
		return nil
	}
	if err := findProgram(c.Argv[0]); err != nil {
		return fmt.Errorf("the input %s: %w", input, err)
	}
	res, err := execute(r, c)
	cmdrun.SetOutputs(res)
	return err
}

// readInputs builds the command from the inputs; the string is the input that names the
// interpreter: executable, or the one holding the script when its #! line does.
func readInputs() (cmdrun.Cmd, string, error) {
	var c cmdrun.Cmd
	line, err := oneLine("cmd")
	if err != nil {
		return c, "", err
	}
	free, err := oneLine("freeForm")
	if err != nil {
		return c, "", err
	}
	input := "cmd"
	switch {
	case line != "" && free != "":
		return c, "", errors.New("give the input cmd or the input freeForm, not both")
	case line == "" && free == "":
		return c, "", errors.New("the input cmd is required (or give freeForm)")
	case line == "":
		input, line = "freeForm", free
	}
	words, err := split(line)
	if err != nil {
		return c, "", fmt.Errorf("the input %s: %w", input, err)
	}
	if len(words) == 0 || words[0] == "" {
		return c, "", fmt.Errorf("the input %s holds no script", input)
	}
	script, err := scriptPath(words[0])
	if err != nil {
		return c, "", fmt.Errorf("the input %s: %w", input, err)
	}
	shell, err := executable("executable")
	if err != nil {
		return c, "", err
	}
	var argv []string
	if shell != "" {
		argv, input = []string{shell}, "executable"
	} else if argv, err = interpreter(script); err != nil {
		return c, "", fmt.Errorf("the input %s: %w", input, err)
	}
	c.Argv = append(append(argv, script), words[1:]...)
	if c.Dir, err = folder("chdir"); err != nil {
		return c, "", err
	}
	if c.Creates, err = gate("creates"); err != nil {
		return c, "", err
	}
	if c.Removes, err = gate("removes"); err != nil {
		return c, "", err
	}
	return c, input, nil
}

// scriptPath makes p absolute from the working folder, where the repository is checked out
// (not from chdir), and checks that it is a file.
func scriptPath(p string) (string, error) {
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", fmt.Errorf("the script path %s must not hold .. parts", p)
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(abs)
	switch {
	case err != nil:
		return "", fmt.Errorf("the script %s is not found", abs)
	case !fi.Mode().IsRegular():
		return "", fmt.Errorf("the script %s is not a file", abs)
	}
	return abs, nil
}

// interpreter reads the #! line of script, as the kernel would: the interpreter's absolute path
// and at most one argument, the rest of the line. A line break written as \r\n is taken too.
// A script without one is run by defaultShell.
func interpreter(script string) ([]string, error) {
	f, err := os.Open(script)
	if err != nil {
		return nil, fmt.Errorf("the script %s cannot be read", script)
	}
	defer f.Close()
	head := make([]byte, maxShebang)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("the script %s cannot be read", script)
	}
	head = head[:n]
	rest, ok := bytes.CutPrefix(head, []byte("#!"))
	if !ok {
		return []string{defaultShell}, nil
	}
	end := bytes.IndexByte(rest, '\n')
	if end < 0 && n == maxShebang {
		return nil, fmt.Errorf("the #! line of %s is longer than %d bytes", script, maxShebang)
	}
	if end >= 0 {
		rest = rest[:end]
	}
	l := strings.Trim(strings.TrimSuffix(string(rest), "\r"), " \t")
	if strings.ContainsRune(l, 0) {
		return nil, fmt.Errorf("the #! line of %s holds a NUL byte", script)
	}
	interp, arg := l, ""
	if i := strings.IndexAny(l, " \t"); i >= 0 {
		interp, arg = l[:i], strings.Trim(l[i+1:], " \t")
	}
	switch {
	case interp == "":
		return nil, fmt.Errorf("the #! line of %s names no interpreter", script)
	case !filepath.IsAbs(interp):
		return nil, fmt.Errorf("the #! line of %s names %s, not an absolute path", script, interp)
	}
	if arg == "" {
		return []string{interp}, nil
	}
	return []string{interp, arg}, nil
}

// executable reads the interpreter input: an absolute path or a name to look up on PATH.
func executable(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return "", err
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; !(strings.IndexByte("/._+-=,@%:", c) >= 0 ||
			'0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z') {
			return "", fmt.Errorf("the input %s %q may hold only letters, digits and / . _ + - = , @ %% :", name, v)
		}
	}
	switch {
	case strings.HasPrefix(v, "-"):
		return "", fmt.Errorf("the input %s %q starts with -", name, v)
	case strings.Contains(v, "/") && !filepath.IsAbs(v):
		return "", fmt.Errorf("the input %s %q must be an absolute path or a name found on PATH", name, v)
	}
	for _, part := range strings.Split(v, "/") {
		if part == ".." {
			return "", fmt.Errorf("the input %s must be a path without .. parts", name)
		}
	}
	return v, nil
}

// oneLine reads an input that must not hold a line break.
func oneLine(name string) (string, error) {
	v := task.Input(name)
	if strings.ContainsAny(v, "\r\n\x00") {
		return "", fmt.Errorf("the input %s must be one line", name)
	}
	return v, nil
}

// folder reads an optional folder input: it must exist, and comes back absolute.
func folder(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return "", err
	}
	for _, part := range strings.Split(v, "/") {
		if part == ".." {
			return "", fmt.Errorf("the input %s must be a path without .. parts", name)
		}
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		return "", fmt.Errorf("the input %s: %w", name, err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the input %s: %s is not a folder", name, abs)
	}
	return abs, nil
}

// gate reads a creates or removes input: a path or a glob pattern.
func gate(name string) (string, error) {
	v, err := oneLine(name)
	if err != nil || v == "" {
		return "", err
	}
	if _, err := filepath.Match(v, ""); err != nil {
		return "", fmt.Errorf("the input %s is not a valid path pattern: %v", name, err)
	}
	return v, nil
}

// findProgram checks that the interpreter can be started: an absolute path must be an
// executable file, a name must be found on PATH.
func findProgram(prog string) error {
	if !filepath.IsAbs(prog) {
		if _, err := exec.LookPath(prog); err != nil {
			return fmt.Errorf("the interpreter %s is not found on PATH", prog)
		}
		return nil
	}
	fi, err := os.Stat(prog)
	switch {
	case err != nil:
		return fmt.Errorf("the interpreter %s is not found", prog)
	case !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0:
		return fmt.Errorf("the interpreter %s is not an executable file", prog)
	}
	return nil
}

// split breaks a command line into words as a POSIX shell would, with no expansion: blanks
// separate words, '...' keeps everything, "..." keeps everything but a \ before $ ` " \ or a
// line break, and a \ outside quotes keeps the next character.
func split(line string) ([]string, error) {
	var words []string
	var w strings.Builder
	inWord := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; c {
		case ' ', '\t', '\n', '\r':
			if inWord {
				words = append(words, w.String())
				w.Reset()
				inWord = false
			}
		case '\\':
			if i++; i == len(line) {
				return nil, errors.New("the command line ends with a \\")
			}
			if line[i] != '\n' {
				w.WriteByte(line[i])
				inWord = true
			}
		case '\'':
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("the command line has a ' that is not closed")
			}
			w.WriteString(line[i+1 : i+1+end])
			i += end + 1
			inWord = true
		case '"':
			inWord = true
			for i++; ; i++ {
				if i == len(line) {
					return nil, errors.New(`the command line has a " that is not closed`)
				}
				if line[i] == '"' {
					break
				}
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\\n", line[i+1]) >= 0 {
					if i++; line[i] == '\n' {
						continue
					}
				}
				w.WriteByte(line[i])
			}
		default:
			w.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, w.String())
	}
	return words, nil
}
