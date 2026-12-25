// SPDX-License-Identifier: Apache-2.0

// PlayAssert checks conditions, one template expression per line, and fails the step at the first one that is
// false or cannot be evaluated. It never changes anything, so a check-only run checks the same way.
package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/jinja"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
)

func main() { task.Main(run) }

// delimiters would let a condition close the wrapping if tag and add template text of its own.
var delimiters = []string{"{{", "}}", "{%", "%}", "{#", "#}"}

var keyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type condition struct {
	line int // line of the input that
	text string
}

func run(r *task.Run) error {
	conds, err := conditions()
	if err != nil {
		return err
	}
	quiet, _, err := task.Bool("quiet")
	if err != nil {
		return err
	}
	names, err := variables()
	if err != nil {
		return err
	}
	names["vars"] = jobVars()
	for _, c := range conds {
		ok, err := holds(c.text, names)
		if err != nil || !ok {
			task.SetOutput("passed", "false")
			task.SetOutput("failedCondition", c.text)
		}
		if err != nil {
			return fmt.Errorf("the input that, line %d (%s): %v", c.line, c.text, err)
		}
		if !ok {
			task.Log("Failed (line %d): %s", c.line, c.text)
			if msg := task.Input("failMsg"); msg != "" {
				return errors.New(msg)
			}
			return fmt.Errorf("Assertion failed: %s", c.text)
		}
		if !quiet {
			task.Log("Passed: %s", c.text)
		}
	}
	task.SetOutput("passed", "true")
	task.SetOutput("failedCondition", "")
	if !quiet {
		msg := task.Input("successMsg")
		if msg == "" {
			msg = "All assertions passed"
		}
		task.Log("%s", msg)
	}
	return nil
}

// conditions reads the input that untrimmed, so the line numbers match what the user wrote.
func conditions() ([]condition, error) {
	src := strings.ReplaceAll(os.Getenv("INPUT_THAT"), "\r\n", "\n")
	var conds []condition
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, d := range delimiters {
			if strings.Contains(line, d) {
				return nil, fmt.Errorf("the input that, line %d, holds %s: write a bare expression, without template tags", i+1, d)
			}
		}
		conds = append(conds, condition{i + 1, line})
	}
	if len(conds) == 0 {
		return nil, errors.New("the input that is required: give at least one condition")
	}
	return conds, nil
}

// variables reads the input variables, a YAML or JSON mapping, as the names the conditions can use.
func variables() (map[string]any, error) {
	src := task.Input("variables")
	names := map[string]any{}
	if src == "" {
		return names, nil
	}
	v, err := yamlite.Parse([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("the input variables is not a YAML or JSON mapping: %v", err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("the input variables must be a mapping of names to values, such as port: 8080")
	}
	for k, val := range m {
		switch {
		case k == "vars":
			return nil, errors.New("the input variables cannot set vars: that name holds the job's variables")
		case len(k) > 100 || !keyName.MatchString(k):
			return nil, fmt.Errorf("the input variables has the key %q; use letters, digits and _, not starting with a digit", k)
		}
		names[k] = val
	}
	return names, nil
}

// jobVars are the job's non-secret variables (MZ_VAR_*), keyed by their environment names. A variable whose value
// equals a secret's is left out, as one may be a copy of the other.
func jobVars() map[string]any {
	vars, secret := map[string]any{}, map[string]bool{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MZ_SECRET_") || strings.HasPrefix(k, "MZ_CONNECTION_") && strings.Contains(k, "_AUTH_") {
			secret[v] = true
		}
	}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if name, ok := strings.CutPrefix(k, "MZ_VAR_"); ok && name != "" && (v == "" || !secret[v]) {
			vars[name] = v
		}
	}
	return vars
}

// holds evaluates one condition. conditions has refused every delimiter, so the text stays inside the if tag.
func holds(cond string, names map[string]any) (bool, error) {
	out, err := jinja.Render("{% if ("+cond+") %}1{% else %}0{% endif %}", names, jinja.Options{})
	var je *jinja.Error
	if errors.As(err, &je) {
		return false, errors.New(je.Msg) // the template is one line, so its line number says nothing
	}
	return out == "1", err
}
