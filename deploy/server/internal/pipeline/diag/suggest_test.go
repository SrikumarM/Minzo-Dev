// SPDX-License-Identifier: Apache-2.0

package diag

import (
	"strings"
	"testing"
)

func TestSuggest(t *testing.T) {
	keys := []string{"dependsOn", "condition", "displayName", "steps", "pool", "timeoutInMinutes"}
	tasks := []string{"FileCopy", "FileDelete", "CommandLine", "ArtifactPublish"}
	tests := []struct {
		word       string
		candidates []string
		want       string
	}{
		{"dependOn", keys, "dependsOn"},
		{"DependsOn", keys, "dependsOn"},
		{"condtion", keys, "condition"},
		{"step", keys, "steps"},
		{"timeoutMinutes", keys, "timeoutInMinutes"},
		{"variables", keys, ""},
		{"CopyFile", tasks, "FileCopy"},
		{"CopyFiles", tasks, "FileCopy"},
		{"filecopy", tasks, "FileCopy"},
		{"PublishArtifacts", tasks, "ArtifactPublish"},
		{"Kubernetes", tasks, ""},
		{"x", tasks, ""},
	}
	for _, tt := range tests {
		if got := Suggest(tt.word, tt.candidates); got != tt.want {
			t.Errorf("Suggest(%q) = %q, want %q", tt.word, got, tt.want)
		}
	}
}

// TestSuggestLongNames: names from a hostile file can be megabytes long; the quadratic edit
// distance must not run on them.
func TestSuggestLongNames(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	if got := Suggest(long, []string{long + "b"}); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := Suggest("stage", []string{long, "stages"}); got != "stages" {
		t.Fatalf("got %q", got)
	}
}
