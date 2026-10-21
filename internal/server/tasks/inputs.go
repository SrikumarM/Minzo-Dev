// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"fmt"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/diag"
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
	set := map[*Input]bool{}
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
		if set[def] {
			l.Errorf(v.KeyPos, "input '%s' sets '%s', which is already set", v.Name, def.Name)
			continue
		}
		set[def] = true
		if def.Unsupported != "" {
			l.Errorf(v.KeyPos, "input '%s' of task '%s' is not supported: %s", def.Name, ref, def.Unsupported)
		} else {
			checkValue(def, v, pipelineAliases, l)
		}
		v.Name = def.Name
		out = append(out, v)
	}
	for i := range t.Inputs {
		def := &t.Inputs[i]
		// A required input with a default may be left out; the default applies at run time.
		if def.Required && def.Default == "" && !set[def] {
			l.Errorf(at, "task '%s' needs input '%s'", ref, def.Name)
		}
		// shortcut: "required when" conditions are recorded but not enforced; enforce them when the Tier 1 tasks are implemented in M12 (TD-35).
	}
	return out
}

// checkValue checks a pickList or boolean value. A value with a $( macro is only known at run
// time, so it is not checked.
func checkValue(def *Input, v InputValue, pipelineAliases []string, l *diag.List) {
	if strings.Contains(v.Value, "$(") {
		return
	}
	var opts []string
	switch def.Type {
	case "pickList":
		opts = def.Options
	case "boolean":
		opts = []string{"true", "false"}
	default:
		return
	}
	for _, o := range opts {
		if equalFold(o, v.Value) {
			if reason, ok := def.UnsupportedValues[o]; ok {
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
