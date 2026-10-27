// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"errors"
	"maps"
	"slices"

	"github.com/batikair/pipelines/internal/protocol"
)

// StepCondition evaluates the condition text of a step in a job whose result so far is job, with
// failed set once a step of it failed, in a run with a cancel request when canceled, with the job's
// variables vars. Server jobs and the agent share it.
func StepCondition(text, job string, failed, canceled bool, vars map[string]string) (bool, error) {
	n, err := Parse(text)
	if err != nil {
		return false, err
	}
	o := NewObject()
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		o.Set(k, String(vars[k]))
	}
	names := func(name string) (Value, bool) {
		if Fold(name) == "VARIABLES" {
			return ObjectOf(o), true
		}
		return Value{}, false
	}
	st := stepStatus{job: job, failed: failed, canceled: canceled}
	v, err := Eval(n, &Env{Mode: Runtime, Names: names, Status: st})
	return Truthy(v), err
}

// stepStatus answers the status functions of a step condition (docs/expressions.md) over the job
// so far. Only a job whose own condition holds under canceled() reaches its steps after a cancel;
// there succeeded() and succeededOrFailed() are false, as in stage and job conditions.
type stepStatus struct {
	job      string
	failed   bool
	canceled bool
}

func (s stepStatus) Status(function string, names []string) (bool, error) {
	if len(names) > 0 {
		return false, errors.New("status functions in a step condition take no names")
	}
	switch function {
	case "always":
		return true, nil
	case "canceled":
		return s.canceled, nil
	case "failed":
		return s.failed, nil
	case "succeededOrFailed":
		return !s.canceled, nil
	}
	return !s.canceled && protocol.Passed(s.job), nil
}
