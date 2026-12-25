// SPDX-License-Identifier: Apache-2.0

// Package cmdrun runs one command for the command, shell and script tasks: the argv or
// command line, its folder, the creates/removes gates, stdin, extra environment and a timeout.
// The output goes to the step log line by line through task.LineLog, so it can never pass for
// a logging command, and is kept for the rc, stdout and stderr outputs.
package cmdrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
)

// keep is how much of each stream Run keeps in a Result; the rest is only in the log.
// shortcut: a task that must parse more than 1 MiB of output cannot, raise it when one needs that.
const keep = 1 << 20

// MaxOutput is the most bytes SetOutputs puts in the stdout and stderr outputs, as a job's
// outputs are capped at 64 KiB in all.
const MaxOutput = 16 << 10

// Cmd is one command to run. Give Argv or Line, not both.
type Cmd struct {
	// Argv is the program and its arguments, passed as they are, with no shell.
	Argv []string
	// Line is a whole command line. On Windows it goes to the program as written (its quoting is
	// kept); the program is its first word, quoted or not. Elsewhere it is split into words as a
	// shell would, with ' and " quotes and \ escapes, but nothing is expanded.
	Line string
	// Dir is the folder the command runs in; empty means the task's own folder.
	Dir string
	// Creates skips the command when a path matching this glob exists.
	Creates string
	// Removes skips the command when no path matches this glob.
	Removes string
	// Stdin is written to the command's input; empty means no input.
	Stdin string
	// Env holds NAME=value pairs added to the task's environment; a later pair wins.
	Env []string
	// Timeout stops the command when it runs longer; 0 means no limit.
	Timeout time.Duration
	// KeepEnds keeps the trailing line breaks of Stdout and Stderr.
	KeepEnds bool
}

// Result is what a command did.
type Result struct {
	// Skipped is true when a creates or removes gate stopped the command.
	Skipped bool
	// RC is the exit code; -1 when the command did not start, timed out or was killed.
	RC int
	// Stdout and Stderr hold up to the first 1 MiB of each stream, without the trailing line breaks
	// unless Cmd.KeepEnds is set.
	Stdout, Stderr string
}

// Skip checks the creates and removes gates of c, logging why it skips. A relative gate path
// is taken from c.Dir.
func Skip(c Cmd) (skip bool, err error) {
	for _, g := range []struct {
		pattern string
		skipIf  bool
		why     string
	}{{c.Creates, true, "exists"}, {c.Removes, false, "does not exist"}} {
		if g.pattern == "" {
			continue
		}
		p := g.pattern
		if c.Dir != "" && !filepath.IsAbs(p) {
			p = filepath.Join(c.Dir, p)
		}
		var m []string
		if strings.ContainsAny(p, `*?[`) {
			// shortcut: Glob skips folders it cannot read, so a pattern under one matches nothing; list them if that bites.
			if m, err = filepath.Glob(p); err != nil {
				return false, fmt.Errorf("the path %s: %w", g.pattern, err)
			}
		} else if _, err = os.Lstat(p); err == nil {
			m = []string{p}
		} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			// Glob would read a path it may not look at as missing: creates would run the command every time.
			return false, fmt.Errorf("the path %s: %w", g.pattern, err)
		}
		if (len(m) > 0) == g.skipIf {
			task.Log("Skipped: %s %s", g.pattern, g.why)
			return true, nil
		}
	}
	return false, nil
}

// Run checks the gates and runs c. A skipped command is not a change; a run (or, check-only,
// a run that would happen) is. It fails when the command cannot start, times out or exits
// with a code other than 0; the Result is filled in all the same, for SetOutputs.
func Run(r *task.Run, c Cmd) (Result, error) {
	res := Result{RC: -1}
	if (len(c.Argv) > 0) == (c.Line != "") {
		return res, errors.New("give the command as argv or as a command line, not both or neither")
	}
	skip, err := Skip(c)
	if err != nil || skip {
		if skip {
			res = Result{Skipped: true}
		}
		return res, err
	}
	err = r.Change("run "+summary(c), func() error {
		var e error
		res, e = run(c)
		return e
	})
	if r.CheckOnly {
		res.RC = 0
	}
	return res, err
}

// Read runs c for a command that changes nothing, such as a state check: no gates, no change is
// counted, and it runs in check-only mode too. Its output is logged as Run's is.
func Read(c Cmd) (Result, error) {
	if (len(c.Argv) > 0) == (c.Line != "") {
		return Result{RC: -1}, errors.New("give the command as argv or as a command line, not both or neither")
	}
	return run(c)
}

func run(c Cmd) (Result, error) {
	res := Result{RC: -1}
	ctx := context.Background()
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd, err := command(ctx, c)
	if err != nil {
		return res, err
	}
	cmd.Dir = c.Dir
	if len(c.Env) > 0 {
		cmd.Env = append(cmd.Environ(), c.Env...)
	}
	if c.Stdin != "" {
		cmd.Stdin = strings.NewReader(c.Stdin)
	}
	// Without it a program the command left running, holding the pipes, would keep Wait waiting.
	cmd.WaitDelay = 5 * time.Second
	var mu sync.Mutex
	out, errOut := &stream{mu: &mu}, &stream{mu: &mu}
	cmd.Stdout, cmd.Stderr = out, errOut
	err = cmd.Run()
	out.log.Flush()
	errOut.log.Flush()
	res.Stdout, res.Stderr = out.buf.String(), errOut.buf.String()
	if !c.KeepEnds {
		res.Stdout, res.Stderr = strings.TrimRight(res.Stdout, "\r\n"), strings.TrimRight(res.Stderr, "\r\n")
	}
	var ee *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return res, fmt.Errorf("the command did not end within %s and was stopped", c.Timeout)
	case errors.Is(err, exec.ErrWaitDelay):
		// Wait gives it only after an exit with code 0: a program the command left running (sleep 30 &)
		// still holds the output pipes.
		task.Warning("The command ended, but a program it started still holds its output, so later output of that program is not kept")
		res.RC = 0
		return res, nil
	case errors.As(err, &ee):
		res.RC = ee.ExitCode()
		if res.RC < 0 {
			return res, fmt.Errorf("the command was stopped: %v", ee)
		}
		return res, fmt.Errorf("the command exited with code %d", res.RC)
	case err != nil:
		return res, err
	}
	res.RC = 0
	return res, nil
}

// stream keeps the start of one output stream and logs it line by line. Both streams share
// one lock, as exec copies them in two goroutines and both log through task.Out.
type stream struct {
	mu  *sync.Mutex
	log task.LineLog
	buf bytes.Buffer
}

func (s *stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := keep - s.buf.Len(); n > 0 {
		s.buf.Write(p[:min(n, len(p))])
	}
	return s.log.Write(p)
}

// SetOutputs sets the rc, stdout and stderr outputs. A stream longer than MaxOutput bytes once escaped
// for the logging command is cut at a character boundary, with a note in the log.
func SetOutputs(res Result) {
	task.SetOutput("rc", strconv.Itoa(res.RC))
	for _, o := range []struct{ name, value string }{{"stdout", res.Stdout}, {"stderr", res.Stderr}} {
		v := o.value
		// Counted as the logging command escapes it: a line break takes 3 bytes there, and the agent refuses
		// a command line over 32 KiB.
		n, size := 0, 0
		for ; n < len(v); n++ {
			if size += len(task.Escape(v[n : n+1])); size > MaxOutput {
				break
			}
		}
		if n < len(v) {
			for n > 0 && !utf8.RuneStart(v[n]) {
				n--
			}
			v = v[:n]
			task.Log("The %s output holds only the first %d KiB; all of it is in the log above", o.name, MaxOutput>>10)
		}
		task.SetOutput(o.name, v)
	}
}

// summary is the command as one short log line.
func summary(c Cmd) string {
	s := c.Line
	if s == "" {
		s = strings.Join(c.Argv, " ")
	}
	first, _, cut := strings.Cut(strings.TrimRight(s, "\r\n"), "\n")
	first = strings.TrimSuffix(first, "\r")
	if len(first) > 200 {
		n := 200
		for n > 0 && !utf8.RuneStart(first[n]) {
			n--
		}
		first, cut = first[:n], true
	}
	if cut {
		first += " ..."
	}
	return first
}

// split breaks a command line into words as a POSIX shell would, without any expansion:
// blanks separate words, '...' keeps everything, "..." keeps everything but \ before $ ` " \
// or a line break, and \ outside quotes keeps the next character.
func split(line string) ([]string, error) {
	var words []string
	var w strings.Builder
	inWord := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				words = append(words, w.String())
				w.Reset()
				inWord = false
			}
		case c == '\\':
			i++
			if i == len(line) {
				return nil, errors.New("the command line ends with a \\")
			}
			if line[i] != '\n' {
				w.WriteByte(line[i])
				inWord = true
			}
		case c == '\'':
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("the command line has a ' that is not closed")
			}
			w.WriteString(line[i+1 : i+1+end])
			i += end + 1
			inWord = true
		case c == '"':
			inWord = true
			for i++; ; i++ {
				if i == len(line) {
					return nil, errors.New(`the command line has a " that is not closed`)
				}
				if line[i] == '"' {
					break
				}
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\\n", line[i+1]) >= 0 {
					i++
					if line[i] == '\n' {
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

// program is the program a Windows command line starts with: up to the closing quote when it
// starts with ", else its first word. An unquoted path with spaces must be quoted.
func program(line string) string {
	s := strings.TrimLeft(line, " \t")
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		name, _, _ := strings.Cut(rest, `"`)
		return name
	}
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}
