// SPDX-License-Identifier: Apache-2.0

// Package task is the Go side of the plugin contract in docs/plugin-sdk.md: inputs from
// INPUT_<NAME>, logging commands on stdout, and the changed/checkOnly rule every task here keeps.
package task

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Out receives the logging commands; tests replace it.
var Out io.Writer = os.Stdout

var exit = os.Exit

// EnvName maps a name as the agent does: upper case, every byte outside A-Z, 0-9 and _ as _.
func EnvName(name string) string {
	b := []byte(strings.ToUpper(name))
	for i, c := range b {
		if !('A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

// Input is the value of input name, trimmed; empty when unset.
func Input(name string) string { return strings.TrimSpace(os.Getenv("INPUT_" + EnvName(name))) }

// Required is Input that fails when the input is empty.
func Required(name string) (string, error) {
	v := Input(name)
	if v == "" {
		return "", fmt.Errorf("the input %s is required", name)
	}
	return v, nil
}

// Bool reads a boolean input; set is false when it is empty, so an optional input can mean "leave it".
func Bool(name string) (value, set bool, err error) {
	switch v := strings.ToLower(Input(name)); v {
	case "":
		return false, false, nil
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, true, fmt.Errorf("the input %s is %q, not true or false", name, v)
	}
}

// Choice reads a pickList input, matched without case, as the option is written; empty when unset.
func Choice(name string, options ...string) (string, error) {
	v := Input(name)
	if v == "" {
		return "", nil
	}
	for _, o := range options {
		if strings.EqualFold(o, v) {
			return o, nil
		}
	}
	return "", fmt.Errorf("the input %s is %q, not one of %s", name, v, strings.Join(options, ", "))
}

// Int reads an integer input, def when it is empty.
func Int(name string, def int) (int, error) {
	v := Input(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("the input %s is %q, not an integer", name, v)
	}
	return n, nil
}

// List reads an input holding values separated by commas or new lines, without empty items.
func List(name string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(Input(name), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

var escaper = strings.NewReplacer("%", "%25", ";", "%3B", "\r", "%0D", "\n", "%0A", "]", "%5D")

// Escape encodes s for a logging command property or message (docs/logging-commands.md).
func Escape(s string) string { return escaper.Replace(s) }

// Log writes a plain log line. Every ## becomes "# #": the agent reads a line that starts with ##mz[ or ##[
// as a command, and a file name or command output in the text may hold one after a line break.
func Log(format string, a ...any) {
	fmt.Fprintln(Out, strings.ReplaceAll(fmt.Sprintf(format, a...), "##", "# #"))
}

// LineLog is a writer for a program's output: each line goes to the step log through Log, so the program
// cannot write a logging command. Give the same LineLog as Stdout and Stderr, and call Flush when it ends.
type LineLog struct{ buf []byte }

func (l *LineLog) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		Log("%s", strings.TrimSuffix(string(l.buf[:i]), "\r"))
		l.buf = l.buf[i+1:]
	}
}

// Flush logs the last line when the program did not end it with a line break.
func (l *LineLog) Flush() {
	if len(l.buf) > 0 {
		Log("%s", l.buf)
		l.buf = nil
	}
}

// Debug writes a line the agent keeps only when System.Debug is true.
func Debug(msg string) { fmt.Fprintf(Out, "##[debug]%s\n", Escape(msg)) }

// Warning adds a warning issue to the step.
func Warning(msg string) { fmt.Fprintf(Out, "##mz[task.logissue type=warning]%s\n", Escape(msg)) }

// Error adds an error issue to the step.
func Error(msg string) { fmt.Fprintf(Out, "##mz[task.logissue type=error]%s\n", Escape(msg)) }

// SetOutput sets an output variable of the step, read later as $(<step name>.<name>).
func SetOutput(name, value string) {
	fmt.Fprintf(Out, "##mz[task.setvariable variable=%s;isOutput=true]%s\n", Escape(name), Escape(value))
}

// Complete sets the step result: Succeeded, SucceededWithIssues or Failed.
func Complete(result, msg string) {
	fmt.Fprintf(Out, "##mz[task.complete result=%s]%s\n", result, Escape(msg))
}

// Fail reports err as the step's error and exits 1, which fails the step whatever came before.
func Fail(err error) {
	Error(err.Error())
	Complete("Failed", err.Error())
	exit(1)
}

// Run is one task run: whether it may change anything, and whether it changed (or would change) anything.
type Run struct {
	CheckOnly bool
	Changed   bool
}

// Change records a change and applies it, unless the run is check-only.
func (r *Run) Change(what string, apply func() error) error {
	r.Changed = true
	if r.CheckOnly {
		Log("Would %s (checkOnly)", what)
		return nil
	}
	Log("Changing: %s", what)
	if err := apply(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// Main runs fn with the checkOnly input read, sets the changed output, and fails the step when fn fails.
func Main(fn func(r *Run) error) {
	checkOnly, _, err := Bool("checkOnly")
	r := &Run{CheckOnly: checkOnly}
	if err == nil {
		err = fn(r)
	}
	// Set even on failure, so a later step sees a change made before the error.
	SetOutput("changed", strconv.FormatBool(r.Changed))
	if err != nil {
		Fail(err)
		return
	}
	if !r.Changed {
		Log("Nothing to change")
	}
}
