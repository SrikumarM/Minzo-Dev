// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Status is the only read; the opener, like OpenService, knows the service Spooler only,
// so a payload that is a valid name reaches it as data and fails as a service that does not exist.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "Spool\ner"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Spool\ter"}, "the input name"},
		{"name with a backslash", map[string]string{"name": `..\Spooler`}, "the input name"},
		{"name with a slash", map[string]string{"name": "/Spooler"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("s", 257)}, "the input name"},
		{"state unknown", map[string]string{"name": "Spooler", "state": "paused"}, "the input state"},
		{"state yes", map[string]string{"name": "Spooler", "state": "yes"}, "the input state"},
		{"startMode boot", map[string]string{"name": "Spooler", "startMode": "boot"}, "the input startMode"},
		{"startMode automatic", map[string]string{"name": "Spooler", "startMode": "automatic"}, "the input startMode"},
		{"timeout word", map[string]string{"name": "Spooler", "timeout": "abc"}, "the input timeout"},
		{"timeout fraction", map[string]string{"name": "Spooler", "timeout": "1.5"}, "the input timeout"},
		{"timeout negative", map[string]string{"name": "Spooler", "timeout": "-1"}, "the input timeout"},
		{"timeout zero", map[string]string{"name": "Spooler", "timeout": "0"}, "the input timeout"},
		{"timeout overflow", map[string]string{"name": "Spooler", "timeout": "99999999999999999999"}, "the input timeout"},
		{"timeout above a day", map[string]string{"name": "Spooler", "timeout": "9999999999"}, "the input timeout"},
	}
	for _, p := range checktest.Injections {
		if !strings.ContainsAny(p, `\/`) {
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p, "state": "restarted", "startMode": "disabled"}, Want: "service " + p + " does not exist"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{state: "running", mode: "auto"}
		err := run(r, func(name string, _ time.Duration, _ bool) (service, error) {
			if name != "Spooler" {
				return nil, fmt.Errorf("the service %s does not exist on this machine", name)
			}
			return f, nil
		})
		return f.calls, err
	})
}
