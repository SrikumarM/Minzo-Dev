// SPDX-License-Identifier: Apache-2.0

// PlayDebug prints a message, or one variable as name and value, when the run's verbosity is high
// enough, and sets the output msg to what it printed. It never changes anything.
package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(run) }

// varName is a variable name as pipelines write it: words of letters, digits, _ and -, joined by dots.
var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*$`)

func run(r *task.Run) error {
	msg := strings.ReplaceAll(task.Input("msg"), "\r\n", "\n")
	name := task.Input("var")
	verbosity, err := task.Int("verbosity", 0)
	switch {
	case err != nil:
		return err
	case verbosity < 0:
		return fmt.Errorf("the input verbosity is %d; it must be 0 or more", verbosity)
	case msg != "" && name != "":
		return errors.New("the inputs msg and var cannot both be set: give one")
	case name != "" && (len(name) > 256 || !varName.MatchString(name)):
		return fmt.Errorf("the input var is %q, not a variable name such as Build.BuildNumber", name)
	}
	level, err := runVerbosity()
	if err != nil {
		return err
	}
	if verbosity > 0 && !debugOn() && level < verbosity {
		task.Log("Skipped: the message needs verbosity %d and the run has %d (set the variable Play.Verbosity, or System.Debug to true)", verbosity, level)
		return nil
	}
	text := msg
	switch {
	case name != "":
		text = name + ": " + varValue(name)
	case text == "":
		text = "Hello world!"
	}
	task.Log("%s", text)
	// The agent refuses a logging command line over 32 KiB with an error; the command's own text is under 64 bytes.
	if len(task.Escape(text)) > 32<<10-64 {
		task.Log("The text is over 32 KiB once escaped, so the output msg is not set")
		return nil
	}
	task.SetOutput("msg", text)
	return nil
}

// varValue reads the variable as the agent passes it to a process step (docs/plugin-sdk.md).
func varValue(name string) string {
	env := task.EnvName(name)
	if _, ok := os.LookupEnv("MZ_SECRET_" + env); ok {
		return "***"
	}
	if v, ok := os.LookupEnv("MZ_VAR_" + env); ok {
		return v
	}
	return "(not defined)"
}

func debugOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("MZ_VAR_SYSTEM_DEBUG")), "true")
}

// runVerbosity is the run's verbosity: the variable Play.Verbosity, 0 when it is not set.
func runVerbosity() (int, error) {
	v := strings.TrimSpace(os.Getenv("MZ_VAR_PLAY_VERBOSITY"))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("the variable Play.Verbosity is %q, not a number 0 or more", v)
	}
	return n, nil
}
