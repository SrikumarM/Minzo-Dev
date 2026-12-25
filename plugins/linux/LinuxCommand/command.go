// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// execFunc runs one command: cmdrun.Run, or a fake in tests.
type execFunc func(*task.Run, cmdrun.Cmd) (cmdrun.Result, error)

// run reads and checks every input, skips when a creates or removes gate says so, checks that
// the program exists, and runs it. The rc, stdout and stderr outputs are set on failure too.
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
	if err := findProgram(c.Argv[0], c.Dir); err != nil {
		return fmt.Errorf("the input %s: %w", input, err)
	}
	res, err := execute(r, c)
	cmdrun.SetOutputs(res)
	return err
}

// readInputs builds the command from the inputs; the string is the input that holds the program.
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
	argvText := task.Input("argv")
	var input string
	switch {
	case line != "" && free != "":
		return c, "", errors.New("give the input cmd or the input freeForm, not both")
	case argvText != "" && (line != "" || free != ""):
		return c, "", errors.New("give the input argv or a command line in cmd or freeForm, not both")
	case line != "":
		input = "cmd"
	case free != "":
		input, line = "freeForm", free
	case argvText != "":
		input = "argv"
	default:
		return c, "", errors.New("the input cmd is required (or give freeForm or argv)")
	}
	var words []string
	if input == "argv" {
		for _, l := range strings.Split(argvText, "\n") {
			if l = strings.TrimSuffix(l, "\r"); strings.TrimSpace(l) != "" {
				words = append(words, l)
			}
		}
	} else if words, err = split(line); err != nil {
		return c, "", fmt.Errorf("the input %s: %w", input, err)
	}
	expandVars, set, err := task.Bool("expandArgumentVars")
	if err != nil {
		return c, "", err
	}
	if expandVars || !set {
		for i, w := range words {
			words[i] = expand(w, os.LookupEnv)
		}
	}
	switch {
	case len(words) == 0:
		return c, "", fmt.Errorf("the input %s holds no program", input)
	case words[0] == "":
		return c, "", fmt.Errorf("the input %s: the program name is empty", input)
	case strings.HasPrefix(words[0], "-"):
		return c, "", fmt.Errorf("the input %s: the program %q starts with -", input, words[0])
	}
	c.Argv = words
	if c.Dir, err = folder("chdir"); err != nil {
		return c, "", err
	}
	if c.Creates, err = gate("creates"); err != nil {
		return c, "", err
	}
	if c.Removes, err = gate("removes"); err != nil {
		return c, "", err
	}
	if c.Stdin, err = stdin(); err != nil {
		return c, "", err
	}
	strip, set, err := task.Bool("stripEmptyEnds")
	if err != nil {
		return c, "", err
	}
	c.KeepEnds = set && !strip
	return c, input, nil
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

// stdin reads the text for the program's input, without its trailing line breaks, plus one
// line break when stdinAddNewline is true (the default).
func stdin() (string, error) {
	add, set, err := task.Bool("stdinAddNewline")
	if err != nil {
		return "", err
	}
	// Read as it is: task.Input would also trim the spaces the text starts with.
	raw := os.Getenv("INPUT_" + task.EnvName("stdin"))
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	s := strings.TrimRight(raw, "\r\n")
	if add || !set {
		s += "\n"
	}
	return s, nil
}

// findProgram checks that prog can be started: a bare name is looked up on PATH, a path with
// a / is taken from dir (or the working folder) when relative, as the process will take it.
func findProgram(prog, dir string) error {
	if !strings.Contains(prog, "/") {
		if _, err := exec.LookPath(prog); err != nil {
			return fmt.Errorf("the program %s is not found on PATH", prog)
		}
		return nil
	}
	p := prog
	if !filepath.IsAbs(p) {
		if dir == "" {
			dir, _ = os.Getwd()
		}
		p = filepath.Join(dir, p)
	}
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return fmt.Errorf("the program %s is not found", p)
	case !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0:
		return fmt.Errorf("the program %s is not an executable file", p)
	}
	return nil
}

// expand replaces $NAME and ${NAME} in s with the value lookup gives, leaving a name that is
// not set as written, then a leading ~ with $HOME. A value put in is not expanded again.
func expand(s string, lookup func(string) (string, bool)) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if name, n := varAt(s[i:]); n > 0 {
			if v, ok := lookup(name); ok {
				b.WriteString(v)
				i += n
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	out := b.String()
	if out == "~" || strings.HasPrefix(out, "~/") {
		if home, ok := lookup("HOME"); ok && home != "" {
			out = home + out[1:]
		}
	}
	return out
}

// varAt returns the name of the $NAME or ${NAME} that s starts with and its length, or 0.
func varAt(s string) (string, int) {
	if len(s) < 2 || s[0] != '$' {
		return "", 0
	}
	if s[1] == '{' {
		end := strings.IndexByte(s, '}')
		if end < 0 || !isName(s[2:end]) {
			return "", 0
		}
		return s[2:end], end + 1
	}
	n := 1
	for n < len(s) && nameByte(s[n], n == 1) {
		n++
	}
	if n == 1 {
		return "", 0
	}
	return s[1:n], n
}

func isName(s string) bool {
	for i := 0; i < len(s); i++ {
		if !nameByte(s[i], i == 0) {
			return false
		}
	}
	return s != ""
}

func nameByte(c byte, first bool) bool {
	return c == '_' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || !first && '0' <= c && c <= '9'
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
