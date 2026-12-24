// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/expr"
)

// InputValue is one task input as written on a step, after template expansion.
type InputValue struct {
	Name     string
	Value    string
	KeyPos   diag.Pos
	ValuePos diag.Pos
}

// CheckInputs validates in against the task, reports problems to l, and returns the inputs
// under their manifest names, in the given order. at is the step's position, for missing
// inputs. pipelineAliases are the resources.pipelines aliases the pipeline declares.
func (t *Task) CheckInputs(in []InputValue, at diag.Pos, pipelineAliases []string, l *diag.List) []InputValue {
	ref := fmt.Sprintf("%s@%d", t.Name, t.Major)
	vals := map[*Input]string{}
	var out []InputValue
	for _, v := range in {
		def := input(t.Inputs, v.Name)
		if def == nil {
			hint := ""
			if s := diag.Suggest(v.Name, t.inputWords()); s != "" {
				hint = didYouMean(input(t.Inputs, s).Name)
			}
			l.Errorf(v.KeyPos, "unknown input '%s' for task '%s'%s", v.Name, ref, hint)
			continue
		}
		if _, ok := vals[def]; ok {
			l.Errorf(v.KeyPos, "input '%s' sets '%s', which is already set", v.Name, def.Name)
			continue
		}
		vals[def] = v.Value
		// A NUL cannot reach a command line, a path or the stored plan (jsonb), and the scheduler
		// uses it to mark secrets, so no input may hold one.
		if strings.ContainsRune(v.Value, 0) {
			l.Errorf(v.ValuePos, "input '%s' of task '%s' holds a NUL character, which no input accepts", def.Name, ref)
		} else if def.Unsupported != "" {
			l.Errorf(v.KeyPos, "input '%s' of task '%s' is not supported: %s", def.Name, ref, def.Unsupported)
		} else {
			checkValue(def, v, pipelineAliases, l)
		}
		v.Name = def.Name
		out = append(out, v)
	}
	// An empty value counts as unset, and a left-out input takes its default at run time (R28).
	value := func(name string) string {
		def := input(t.Inputs, name)
		return cmp.Or(vals[def], def.Default)
	}
	for i := range t.Inputs {
		def := &t.Inputs[i]
		// A left-out input whose default is not supported fails here, not on the agent, when it
		// applies to the step: always, or when its requiredWhen condition holds.
		if vals[def] == "" && (def.when == nil || def.when.holds(value)) {
			if reason, ok := unsupportedValue(def, def.Default); ok {
				// An input with no supported option, such as ImageSign@1's plugin, has nothing to set.
				hint := ""
				if opts := supportedOptions(def); len(opts) > 0 {
					hint = fmt.Sprintf("; set %s: %s", def.Name, strings.Join(opts, " or "))
				}
				l.Errorf(at, "input '%s' of task '%s' defaults to '%s', which is not supported here: %s%s",
					def.Name, ref, def.Default, reason, hint)
			}
		}
		switch {
		case value(def.Name) != "":
		case def.Required:
			l.Errorf(at, "task '%s' needs input '%s'", ref, def.Name)
		case def.when != nil && def.when.holds(value):
			l.Errorf(at, "task '%s' needs input '%s' when %s", t.Name, def.Name, def.when.text)
		}
	}
	return out
}

// ConnectionNames splits the value of a connection-typed input into the names it lists: one, or
// several separated by commas, as the feed tasks take them (ADR 0028). A connection name holds no
// comma, so a single name comes back as it is.
// shortcut: every connection input splits, so a connection named with a comma before the API refused one cannot be used by a step, add a list flag to the manifest input if such names must work (TD-157)
func ConnectionNames(value string) []string {
	var out []string
	for n := range strings.SplitSeq(value, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// checkValue checks a pickList, boolean or int value. A value with a $( macro is only known at run
// time, so it is not checked.
func checkValue(def *Input, v InputValue, pipelineAliases []string, l *diag.List) {
	if strings.Contains(v.Value, "$(") {
		return
	}
	// HttpRequest@1's condition on the response; the agent or the server evaluates it (R21).
	if def.Name == "successCriteria" && v.Value != "" {
		if _, err := expr.Parse(v.Value); err != nil {
			l.Errorf(v.ValuePos, "input 'successCriteria' is not a valid expression: %v", err)
		}
		return
	}
	var opts []string
	switch def.Type {
	case "pickList":
		opts = def.Options
	case "boolean":
		opts = []string{"true", "false"}
	case "int":
		// The same rule a plugin manifest's int default meets; the runner checks the range.
		if _, err := strconv.Atoi(strings.TrimSpace(v.Value)); err != nil && strings.TrimSpace(v.Value) != "" {
			l.Errorf(v.ValuePos, "input '%s' must be a whole number, not '%s'", def.Name, v.Value)
		}
		return
	default:
		return
	}
	for _, o := range opts {
		if equalFold(o, v.Value) {
			if reason, ok := unsupportedValue(def, o); ok {
				l.Errorf(v.ValuePos, "value '%s' of input '%s' is not supported: %s", v.Value, def.Name, reason)
			}
			return
		}
	}
	alias := ""
	if def.AcceptsPipelineAlias {
		for _, a := range pipelineAliases {
			if equalFold(a, v.Value) {
				return
			}
		}
		alias = ", or a resources.pipelines alias"
	}
	l.Errorf(v.ValuePos, "input '%s' must be one of %s%s not '%s'", def.Name, strings.Join(opts, ", "), alias, v.Value)
}

// unsupportedValue is the reason value v of input def is not supported, matched ignoring case.
func unsupportedValue(def *Input, v string) (string, bool) {
	for o, reason := range def.UnsupportedValues {
		if v != "" && equalFold(o, v) {
			return reason, true
		}
	}
	return "", false
}

// supportedOptions are the options of def that are supported.
func supportedOptions(def *Input) []string {
	var out []string
	for _, o := range def.Options {
		if _, ok := def.UnsupportedValues[o]; !ok {
			out = append(out, o)
		}
	}
	return out
}

// InputView is one task input as GET /api/tasks serves it to the YAML editor's completion and task
// assistant (plan A4): only the five fields they need.
type InputView struct {
	Name     string   `json:"name"`
	Type     string   `json:"type,omitempty"`
	Required bool     `json:"required,omitempty"`
	Default  string   `json:"default,omitempty"`
	Options  []string `json:"options,omitempty"`
}

// InputViews are t's inputs for the API, with the inputs the agent does not support left out and
// the unsupported values dropped from each option list, so the editor never offers one the
// validator would reject. Both built-in and plugin tasks reach here as []Input (Plugin.Task maps
// PluginInput to Input), so there is one shape to serve.
func (t *Task) InputViews() []InputView {
	var out []InputView
	for i := range t.Inputs {
		in := &t.Inputs[i]
		if in.Unsupported != "" {
			continue
		}
		var opts []string
		if len(in.Options) > 0 {
			opts = supportedOptions(in)
		}
		out = append(out, InputView{Name: in.Name, Type: in.Type, Required: in.Required, Default: in.Default, Options: opts})
	}
	return out
}

// input returns the input that name or one of its aliases matches, or nil.
func input(ins []Input, name string) *Input {
	for i := range ins {
		if equalFold(ins[i].Name, name) {
			return &ins[i]
		}
		for _, a := range ins[i].Aliases {
			if equalFold(a, name) {
				return &ins[i]
			}
		}
	}
	return nil
}

// inputWords lists every input name and alias, the words a misspelled input is matched against.
func (t *Task) inputWords() []string {
	var words []string
	for _, in := range t.Inputs {
		words = append(append(words, in.Name), in.Aliases...)
	}
	return words
}
