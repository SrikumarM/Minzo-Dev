// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"fmt"
	"testing"
)

func TestStepCondition(t *testing.T) {
	vars := map[string]string{"Deploy": "yes", "Empty": ""}
	cases := []struct {
		text, job        string
		failed, canceled bool
		want             string
	}{
		{"succeeded()", "Succeeded", false, false, "true"},
		{"succeeded()", "SucceededWithIssues", false, false, "true"},
		{"succeeded()", "Failed", true, false, "false"},
		{"succeeded()", "Succeeded", false, true, "false"},
		{"failed()", "Failed", true, false, "true"},
		{"failed()", "Failed", true, true, "true"},
		{"failed()", "Succeeded", false, false, "false"},
		{"succeededOrFailed()", "Failed", true, false, "true"},
		{"succeededOrFailed()", "Succeeded", false, true, "false"},
		{"always()", "Failed", true, true, "true"},
		{"canceled()", "Succeeded", false, true, "true"},
		{"canceled()", "Succeeded", false, false, "false"},
		{"succeeded('Build')", "Succeeded", false, false, "error: column 1: succeeded(): status functions in a step condition take no names"},
		{"eq(variables['deploy'], 'yes')", "Succeeded", false, false, "true"},
		{"variables['DEPLOY']", "Succeeded", false, false, "true"},
		{"variables['Empty']", "Succeeded", false, false, "false"},
		{"variables['Missing']", "Succeeded", false, false, "false"},
		{"and(", "Succeeded", false, false, "error"},
	}
	for _, c := range cases {
		got, err := StepCondition(c.text, c.job, c.failed, c.canceled, vars)
		s := fmt.Sprint(got)
		if err != nil {
			s = "error"
			if c.want != "error" {
				s += ": " + err.Error()
			}
		}
		if s != c.want {
			t.Errorf("StepCondition(%q, %s, failed=%v, canceled=%v) = %s, want %s", c.text, c.job, c.failed, c.canceled, s, c.want)
		}
	}
}
