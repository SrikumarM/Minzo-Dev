// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Server and Read are the reads allowed. A name reaches the scripts only after it is
// found in the list Read returns, so a payload fails as a feature that does not exist.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"names missing", map[string]string{}, "names is required"},
		{"names empty", map[string]string{"names": ""}, "names is required"},
		{"names spaces", map[string]string{"names": "   "}, "names is required"},
		{"names newline only", map[string]string{"names": "\n"}, "names is required"},
		{"names commas only", map[string]string{"names": " , ,"}, "names is required"},
		{"one name of two unknown", map[string]string{"names": "Telnet-Client\nNope"}, "feature Nope does not exist"},
		{"state unknown", map[string]string{"names": "Telnet-Client", "state": "installed"}, "the input state"},
		{"includeSubFeatures yes", map[string]string{"names": "Telnet-Client", "includeSubFeatures": "yes"}, "includeSubFeatures"},
		{"includeSubFeatures 1", map[string]string{"names": "Telnet-Client", "includeSubFeatures": "1"}, "includeSubFeatures"},
		{"includeManagementTools maybe", map[string]string{"names": "Telnet-Client", "includeManagementTools": "maybe"}, "includeManagementTools"},
		{"source with a new line", map[string]string{"names": "Telnet-Client", "source": `D:\sources` + "\n" + `\\evil\share`}, "the input source"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "names " + p, Inputs: map[string]string{"names": p}, Want: "feature " + p + " does not exist"},
			checktest.Case{Name: "absent names " + p, Inputs: map[string]string{"names": p, "state": "absent"}, Want: "feature " + p + " does not exist"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{server: true, list: serverList}
		err := run(r, func() (features, error) { return f, nil })
		return f.calls, err
	})
}
