// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/yamlite"
)

// TestTaskYAML: task.yaml parses, and every input has a help text, the option tables name real inputs.
func TestTaskYAML(t *testing.T) {
	b, err := os.ReadFile("task.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := yamlite.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, in := range doc.(map[string]any)["inputs"].([]any) {
		m := in.(map[string]any)
		name, _ := m["name"].(string)
		if help, _ := m["helpMarkDown"].(string); names[name] || strings.TrimSpace(help) == "" {
			t.Errorf("input %q is listed twice or has no help", name)
		}
		names[name] = true
	}
	for _, o := range append(settingOptions, infoOptions...) {
		if !names[o.input] {
			t.Errorf("the input %s is not in task.yaml", o.input)
		}
	}
	t.Logf("%d inputs", len(names))
}
