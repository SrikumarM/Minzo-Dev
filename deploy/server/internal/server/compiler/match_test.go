// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/schema"
)

func TestMatchRef(t *testing.T) {
	ae4 := &schema.Trigger{Branches: schema.Filter{Include: []string{"release/*"}, Exclude: []string{"release/old-*"}}}
	excludeOnly := &schema.Trigger{Branches: schema.Filter{Exclude: []string{"wip/*"}}}
	tags := &schema.Trigger{Tags: schema.Filter{Include: []string{"refs/tags/v*"}, Exclude: []string{"v0.*"}}}
	tagExcludeOnly := &schema.Trigger{Tags: schema.Filter{Exclude: []string{"v0.*"}}}
	full := &schema.Trigger{Branches: schema.Filter{Include: []string{"refs/heads/main", "feature/?"}}}
	tests := []struct {
		name string
		t    *schema.Trigger
		ref  string
		want bool
	}{
		// AE4
		{"ae4 nested", ae4, "release/2026/q4", true},
		{"ae4 excluded", ae4, "release/old-1", false},
		{"ae4 full ref", ae4, "refs/heads/release/x", true},
		{"ae4 other branch", ae4, "main", false},
		{"ae4 tag without tags", ae4, "refs/tags/v1.0", false},

		{"missing trigger", nil, "refs/heads/any/branch", true},
		{"missing trigger short", nil, "main", true},
		{"missing trigger tag", nil, "refs/tags/v1.0", false},
		{"none", &schema.Trigger{None: true}, "main", false},
		{"none tag", &schema.Trigger{None: true, Tags: schema.Filter{Include: []string{"*"}}}, "refs/tags/v1", false},

		{"exclude only matches rest", excludeOnly, "main", true},
		{"exclude only excludes", excludeOnly, "wip/x", false},
		{"no branches means every branch", &schema.Trigger{Paths: schema.Filter{Include: []string{"src/*"}}}, "dev", true},

		{"tag included", tags, "refs/tags/v1.2", true},
		{"tag excluded", tags, "refs/tags/v0.9", false},
		{"tag not included", tags, "refs/tags/rc1", false},
		{"tags only, branch", tags, "main", true},
		{"tag exclude only starts nothing", tagExcludeOnly, "refs/tags/v1.0", false},

		{"full pattern, short name", full, "main", true},
		{"full pattern, full name", full, "refs/heads/main", true},
		{"question mark one char", full, "feature/a", true},
		{"question mark not two", full, "feature/ab", false},
		{"question mark not zero", full, "feature/", false},
		{"case sensitive", full, "Main", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchRef(tt.t, tt.ref); got != tt.want {
				t.Fatalf("MatchRef(%q) = %v, want %v", tt.ref, got, tt.want)
			}
		})
	}
}

func TestMatchBranch(t *testing.T) {
	f := schema.Filter{Include: []string{"*"}, Exclude: []string{"main"}}
	if MatchBranch(f, "refs/heads/main") || !MatchBranch(f, "dev") {
		t.Fatal("exclude must win over include")
	}
	if !MatchBranch(schema.Filter{}, "refs/heads/x") {
		t.Fatal("an empty filter must match every branch")
	}
}

func TestGlob(t *testing.T) {
	tests := []struct {
		pattern, name string
		want          bool
	}{
		{"*", "", true},
		{"*", "a/b/c", true},
		{"a*c", "abc/xyc", true},
		{"a*c", "abcd", false},
		{"*a*b", "xaxxab", true},
		{"?", "é", true},
		{"??", "é", false},
		{"a?c", "a/c", true},
		{"main", "main", true},
		{"main", "mainline", false},
		{"**", "x", true},
		{"a*", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+"~"+tt.name, func(t *testing.T) {
			if got := Glob(tt.pattern, tt.name); got != tt.want {
				t.Fatalf("Glob(%q, %q) = %v, want %v", tt.pattern, tt.name, got, tt.want)
			}
		})
	}
}

func TestMatchPaths(t *testing.T) {
	src := schema.Filter{Include: []string{"src/*"}, Exclude: []string{"src/docs/*"}}
	excludeOnly := schema.Filter{Exclude: []string{"docs/*", "README.md"}}
	tests := []struct {
		name  string
		f     schema.Filter
		paths []string
		want  bool
	}{
		{"one included, not all excluded", src, []string{"src/docs/a.md", "src/main.go"}, true},
		{"every path excluded", src, []string{"src/docs/a.md"}, false},
		{"nothing included", src, []string{"README.md"}, false},
		{"included and a non-included path not excluded", src, []string{"src/docs/a.md", "README.md"}, true},
		{"exclude only, all excluded", excludeOnly, []string{"docs/a.md", "README.md"}, false},
		{"exclude only, one not excluded", excludeOnly, []string{"docs/a.md", "go.mod"}, true},
		{"no filter", schema.Filter{}, []string{"anything"}, true},
		{"no filter, no paths", schema.Filter{}, nil, true},
		{"filter, no paths", src, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPaths(tt.f, tt.paths); got != tt.want {
				t.Fatalf("MatchPaths(%q) = %v, want %v", tt.paths, got, tt.want)
			}
		})
	}
}
