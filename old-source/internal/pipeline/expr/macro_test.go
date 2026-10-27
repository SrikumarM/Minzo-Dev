// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"strings"
	"testing"
)

func TestExpandMacros(t *testing.T) {
	vars := map[string]string{"build.buildid": "42", "configuration": "Release", "calc.semver": "1.4.7", "empty": ""}
	lookup := func(name string) (string, bool) {
		v, ok := vars[strings.ToLower(name)]
		return v, ok
	}
	tests := []struct{ in, want string }{
		// AE5: shell substitution stays, the known variable is replaced.
		{"stamp=$(date -u +%FT%TZ) id=$(Build.BuildId)", "stamp=$(date -u +%FT%TZ) id=42"},
		{"$(configuration)", "Release"},
		{"$(CONFIGURATION)-$(configuration)", "Release-Release"},
		{"$(unknownVar)", "$(unknownVar)"},
		{"$(calc.semver)", "1.4.7"},
		{"[$(empty)]", "[]"},
		{"$$(Build.BuildId)", "$(Build.BuildId)"},
		{"$(Build.BuildId", "$(Build.BuildId"},
		{"no macros here", "no macros here"},
		{"$( configuration )", "$( configuration )"},
		{"cost $5 and $(configuration)", "cost $5 and Release"},
		{"$(configuration)$(configuration)", "ReleaseRelease"},
		{"echo $(echo $(configuration))", "echo $(echo Release)"},
		{"$()", "$()"},
		{"$(9lives)", "$(9lives)"},
		{"$($($(configuration)", "$($(Release"},
		{"é $(configuration) é", "é Release é"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := ExpandMacros(tt.in, lookup); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
