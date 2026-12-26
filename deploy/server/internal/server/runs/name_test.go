// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"strings"
	"testing"
	"time"
)

func TestExpandName(t *testing.T) {
	now := time.Date(2026, 10, 22, 7, 5, 9, 0, time.UTC)
	vars := map[string]string{
		"Build.SourceBranchName": "main",
		"Build.SourceBranch":     "refs/heads/release/2.1",
		"Build.Reason":           "IndividualCI",
	}
	tests := []struct {
		format, key string
		rev         int
		want        string
	}{
		{"$(Date:yyyyMMdd)$(Rev:.r)", "20261022", 3, "20261022.3"},
		{"", "20261022", 3, "20261022.3"}, // the default format
		{"$(Build.SourceBranchName)-$(Date:yyyyMMdd)$(Rev:.r)", "main-20261022", 1, "main-20261022.1"},
		{"$(build.sourcebranchname)", "main", 7, "main"},
		{"$(Date:yyyyMMddHHmmss)", "20261022070509", 1, "20261022070509"},
		{"$(Date:HH)h$(Date:mm)", "07h05", 1, "07h05"},
		{"v$(Rev:rr)-$(Date:yyyy)", "v-2026", 4, "v04-2026"},
		{"v$(Rev:rrr)", "v", 1234, "v1234"},
		{"$(rev:r)", "", 2, "2"},
		{"$(Build.SourceBranch)$(Rev:.r)", "refs_heads_release_2.1", 2, "refs_heads_release_2.1.2"},
		{`a"b:c<d>e\f|g?h*i@j`, "a_b_c_d_e_f_g_h_i_j", 1, "a_b_c_d_e_f_g_h_i_j"},
		{"$(Rev:r).", ".", 5, "5_"},
		{"release.", "release_", 1, "release_"},
		{"cost $5", "cost $5", 1, "cost $5"},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			n, err := ExpandName(tt.format, now, vars)
			if err != nil {
				t.Fatal(err)
			}
			if got := n.BuildNumber(tt.rev); got != tt.want {
				t.Fatalf("BuildNumber(%d) = %q, want %q", tt.rev, got, tt.want)
			}
			key, ok := n.RevKey()
			if hasRev := strings.Contains(strings.ToLower(tt.format), "$(rev:") || tt.format == ""; ok != hasRev || ok && key != tt.key {
				t.Fatalf("RevKey() = %q, %v, want %q, %v", key, ok, tt.key, hasRev)
			}
		})
	}
}

func TestExpandNameUsesUTC(t *testing.T) {
	kl := time.FixedZone("UTC+8", 8*3600)
	n, err := ExpandName("$(Date:yyyyMMddHH)", time.Date(2026, 10, 23, 2, 0, 0, 0, kl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := n.BuildNumber(1); got != "2026102218" {
		t.Fatalf("got %q, want 2026102218", got)
	}
}

func TestRevKeySharedByEqualNames(t *testing.T) {
	now := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	a, _ := ExpandName("$(Date:yyyyMMdd)$(Rev:.r)", now, nil)
	b, _ := ExpandName("$(Date:yyyyMMdd)-$(Rev:r)", now, nil)
	c, _ := ExpandName("$(Date:yyyyMMdd)$(Rev:.r)", now.AddDate(0, 0, 1), nil)
	ka, _ := a.RevKey()
	kb, _ := b.RevKey()
	kc, _ := c.RevKey()
	if ka != "20261022" || kb != "20261022-" || kc != "20261023" {
		t.Fatalf("keys %q %q %q", ka, kb, kc)
	}
}

func TestExpandNameErrors(t *testing.T) {
	vars := map[string]string{"Build.SourceBranchName": "main"}
	tests := []struct{ format, want string }{
		{"$(Foo)", "unknown token '$(Foo)'"},
		{"$(System.TeamProject)", "unknown token"},
		{"$(Build.Nope)", "unknown token '$(Build.Nope)'"},
		{"$(Rev:r)$(Rev:.r)", "second $(Rev"},
		{"$(Rev:.)", "needs r"},
		{"$(Rev:r.r)", "one run of r"},
		{"$(Date:yyMMdd)", "date format"},
		{"$(Date:dd-MM)", "date format"},
		{"$(Date:)", "date format"},
		{"v$(Date:yyyy", "not closed"},
		{"$()", "unknown token"},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			_, err := ExpandName(tt.format, time.Now(), vars)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

// TestExpandNameLimits: a long format, or a value repeated by its tokens past the limit, is an error
// before the text is built; a name at the limit still expands.
func TestExpandNameLimits(t *testing.T) {
	long := strings.Repeat("a", 1<<20) // an author name of a crafted commit
	vars := map[string]string{"Build.RequestedFor": long, "Build.SourceBranchName": strings.Repeat("b", 600)}
	for name, format := range map[string]string{
		"format":     strings.Repeat("x", maxNameText+1),
		"value":      "$(Build.RequestedFor)",
		"repeated":   "$(Build.SourceBranchName)$(Build.SourceBranchName)",
		"around rev": "$(Build.SourceBranchName)$(Rev:" + strings.Repeat("r", 430) + ")",
	} {
		if _, err := ExpandName(format, time.Now(), vars); err == nil || !strings.Contains(err.Error(), "longer than 1024 bytes") {
			t.Errorf("%s: got %v, want the length error", name, err)
		}
	}
	n, err := ExpandName("$(Build.SourceBranchName)$(Rev:r)", time.Now(), map[string]string{"Build.SourceBranchName": strings.Repeat("b", maxNameText-1)})
	if err != nil || len(n.BuildNumber(1)) != maxNameText {
		t.Fatalf("a name at the limit: %v", err)
	}
}
