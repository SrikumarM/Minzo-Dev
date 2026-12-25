// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// maxTimeout is the largest timeout input, a week, far below where a time.Duration overflows.
const maxTimeout = 7 * 24 * 3600

// keep is how much output the stdout output is built from; the rest is only in the log.
const keep = 1 << 20

// window is how much unmatched output the prompts are matched against.
// shortcut: a prompt that ends more than 64 KiB after the last answer is not seen, raise it if one must be.
const window = 64 << 10

// grace is how long the terminal is still read after the command ends, for a program it left running.
var grace = 2 * time.Second

// proc is a started command: the other end of its terminal, and how to wait for and stop it.
type proc struct {
	term io.ReadWriteCloser
	wait func() error
	kill func()
}

// start is startPty; tests replace it.
var start = startPty

// resp is one regex of the responses input and its answers.
type resp struct {
	re      *regexp.Regexp
	answers []string
	next    int // the answer to type next, when there are several
}

type inputs struct {
	line             string // the command as written, for the log
	argv             []string
	dir              string
	creates, removes string
	responses        []*resp
	timeout          time.Duration
	echo             bool
}

func run(r *task.Run) error {
	in, err := read()
	if err != nil {
		return err
	}
	c := cmdrun.Cmd{Argv: in.argv, Dir: in.dir, Creates: in.creates, Removes: in.removes}
	skip, err := cmdrun.Skip(c)
	if err != nil {
		return err
	}
	if skip {
		cmdrun.SetOutputs(cmdrun.Result{})
		return nil
	}
	res := cmdrun.Result{RC: -1}
	err = r.Change("run "+in.line, func() error {
		var e error
		res, e = execute(in)
		return e
	})
	if r.CheckOnly {
		res.RC = 0
	}
	cmdrun.SetOutputs(res)
	return err
}

// read reads and checks every input before anything runs.
func read() (inputs, error) {
	var in inputs
	line, err := task.Required("command")
	if err != nil {
		return in, err
	}
	in.line = line
	if strings.ContainsAny(line, "\r\n") {
		return in, errors.New("the input command must be one line")
	}
	if in.argv, err = words(line); err != nil {
		return in, fmt.Errorf("the input command %w", err)
	}
	if len(in.argv) == 0 {
		return in, errors.New("the input command is required")
	}
	if in.argv[0] == "" {
		return in, errors.New("the input command has no program")
	}
	if strings.HasPrefix(in.argv[0], "-") {
		return in, fmt.Errorf("the input command starts with %q, not a program", in.argv[0])
	}
	if in.dir = task.Input("chdir"); in.dir != "" {
		if fi, err := os.Stat(in.dir); err != nil || !fi.IsDir() {
			return in, fmt.Errorf("the input chdir: %s is not a folder", in.dir)
		}
	}
	for _, g := range []struct {
		name string
		p    *string
	}{{"creates", &in.creates}, {"removes", &in.removes}} {
		*g.p = task.Input(g.name)
		if _, err := filepath.Match(*g.p, ""); err != nil {
			return in, fmt.Errorf("the input %s is not a valid path or glob: %w", g.name, err)
		}
	}
	text, err := task.Required("responses")
	if err != nil {
		return in, err
	}
	if in.responses, err = parse(text); err != nil {
		return in, err
	}
	n, err := task.Int("timeout", 30)
	if err != nil {
		return in, err
	}
	if n < 0 || n > maxTimeout {
		return in, fmt.Errorf("the input timeout is %d, not between 0 and %d seconds", n, maxTimeout)
	}
	in.timeout = time.Duration(n) * time.Second
	if in.echo, _, err = task.Bool("echo"); err != nil {
		return in, err
	}
	// Last, as it reads the disk: a command that cannot start fails before any gate or check-only run.
	prog := in.argv[0]
	if !strings.Contains(prog, "/") {
		if _, err := exec.LookPath(prog); err != nil {
			return in, fmt.Errorf("the input command: the program %s is not on PATH", prog)
		}
	} else {
		p := prog
		if in.dir != "" && !filepath.IsAbs(p) {
			p = filepath.Join(in.dir, p)
		}
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			return in, fmt.Errorf("the input command: the program %s is not a file", prog)
		}
	}
	return in, nil
}

// parse reads the responses input: lines of "regex: answer". Errors never hold an answer, which may be secret.
func parse(text string) ([]*resp, error) {
	var rs []*resp
	seen := map[string]*resp{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		pat, ans, ok := strings.Cut(line, ": ")
		if !ok {
			pat, ok = strings.CutSuffix(line, ":") // the trailing space of an empty answer is easily lost
		}
		if !ok || pat == "" {
			return nil, fmt.Errorf("the input responses, line %d: write it as regex: answer", i+1)
		}
		if r := seen[pat]; r != nil {
			r.answers = append(r.answers, ans)
			continue
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("the input responses, line %d: %w", i+1, err)
		}
		if re.MatchString("") {
			return nil, fmt.Errorf("the input responses, line %d: the regex %s matches empty text, so it would match everywhere", i+1, pat)
		}
		r := &resp{re: re, answers: []string{ans}}
		seen[pat] = r
		rs = append(rs, r)
	}
	if len(rs) == 0 {
		return nil, errors.New("the input responses is required")
	}
	return rs, nil
}

// execute runs the command on a terminal and answers its prompts.
func execute(in inputs) (cmdrun.Result, error) {
	res := cmdrun.Result{RC: -1}
	p, err := start(in.argv, in.dir, in.echo)
	if err != nil {
		return res, err
	}
	var waitErr error
	res.Stdout, waitErr, err = talk(p, in.responses, in.timeout)
	var ee *exec.ExitError
	switch {
	case err != nil:
		return res, err
	case errors.As(waitErr, &ee):
		if res.RC = ee.ExitCode(); res.RC < 0 {
			return res, fmt.Errorf("the command was stopped: %v", ee)
		}
		return res, fmt.Errorf("the command exited with code %d", res.RC)
	case waitErr != nil:
		return res, waitErr
	}
	res.RC = 0
	return res, nil
}

// talk logs what the command writes to its terminal and answers each prompt, until the command ends
// and its terminal is closed. err is set when it stopped the command: a timeout or a prompt with no
// answer left.
func talk(p *proc, rs []*resp, timeout time.Duration) (out string, waitErr, err error) {
	defer p.term.Close()
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		for {
			b := make([]byte, 4096)
			n, e := p.term.Read(b)
			if n > 0 {
				chunks <- b[:n]
			}
			if e != nil { // EIO once every copy of the terminal is closed
				return
			}
		}
	}()
	exited := make(chan error, 1)
	go func() { exited <- p.wait() }()
	var log task.LineLog
	var buf, pending []byte
	var expire, left <-chan time.Time
	arm := func() {
		if timeout > 0 {
			expire = time.After(timeout)
		}
	}
	arm()
	for chunks != nil || exited != nil {
		select {
		case b, ok := <-chunks:
			if !ok {
				chunks = nil
				break
			}
			log.Write(b)
			if n := keep - len(buf); n > 0 {
				buf = append(buf, b[:min(n, len(b))]...)
			}
			if err != nil {
				break // stopping it: only drain
			}
			var answered bool
			if pending, answered, err = answer(p.term, &log, rs, append(pending, b...)); err != nil {
				p.kill()
			} else if answered {
				arm()
			}
		case waitErr = <-exited:
			exited, expire = nil, nil
			left = time.After(grace)
		case <-expire:
			expire = nil
			if err == nil {
				err = fmt.Errorf("no prompt matched and the command did not end within %s, so it was stopped", timeout)
				p.kill()
			}
		case <-left:
			left = nil
			p.term.Close() // a program the command left running still holds the terminal
		}
	}
	log.Flush()
	return strings.TrimRight(strings.ReplaceAll(string(buf), "\r\n", "\n"), "\r\n"), waitErr, err
}

// answer types the answer to each prompt in pending, the first one first, and returns what follows the last.
func answer(w io.Writer, log *task.LineLog, rs []*resp, pending []byte) ([]byte, bool, error) {
	answered := false
	for {
		var r *resp
		var loc []int
		for _, x := range rs {
			if l := x.re.FindIndex(pending); l != nil && (loc == nil || l[0] < loc[0]) {
				r, loc = x, l
			}
		}
		if r == nil {
			break
		}
		if r.next == len(r.answers) {
			return pending, answered, fmt.Errorf("the prompt %s came once more than the input responses has answers for it, so the command was stopped", r.re)
		}
		a := r.answers[r.next]
		if len(r.answers) > 1 {
			r.next++
		}
		log.Flush() // the prompt, which has no line break yet, goes before the note
		task.Log("Answering the prompt that matches %s", r.re)
		if _, err := io.WriteString(w, a+"\n"); err != nil {
			return pending, answered, fmt.Errorf("answering the prompt %s: %w", r.re, err)
		}
		pending, answered = pending[loc[1]:], true
	}
	if n := len(pending) - window; n > 0 {
		pending = pending[n:]
	}
	return pending, answered, nil
}

// words splits a command line into words as a POSIX shell would, with nothing expanded: blanks
// separate words, '...' keeps everything, "..." keeps everything but a \ before $ ` " or \,
// and \ elsewhere keeps the next character.
func words(s string) ([]string, error) {
	var out []string
	var w strings.Builder
	inWord, quote := false, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				w.WriteByte(c)
			}
		case quote == '"':
			if c == '"' {
				quote = 0
				break
			}
			if c == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\", s[i+1]) >= 0 {
				i++
				c = s[i]
			}
			w.WriteByte(c)
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == '\\':
			if i++; i == len(s) {
				return nil, errors.New(`ends with a \`)
			}
			w.WriteByte(s[i])
			inWord = true
		case c == ' ' || c == '\t':
			if inWord {
				out = append(out, w.String())
				w.Reset()
				inWord = false
			}
		default:
			w.WriteByte(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("has a %c that is not closed", quote)
	}
	if inWord {
		out = append(out, w.String())
	}
	return out, nil
}
