// SPDX-License-Identifier: Apache-2.0

package template

import (
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

func rootParams(t *testing.T, text string) ([]RootParam, []diag.Diagnostic) {
	t.Helper()
	var l diag.List
	root := ytree.Parse("pipeline.yml", []byte(text), &ytree.Budget{}, &l)
	if root == nil {
		t.Fatalf("does not parse: %v", l.Items())
	}
	return RootParams(root, &l), l.Items()
}

// TestRootParams: a required parameter is no error, and displayName falls back to the name (KTD12).
func TestRootParams(t *testing.T) {
	got, ds := rootParams(t, `parameters:
  - name: target
    displayName: Target host
  - name: workers
    type: number
    values: [1, 2]
    default: 1
  - name: dryRun
    type: boolean
    default: true
steps: []
`)
	if len(ds) != 0 || len(got) != 3 {
		t.Fatalf("params %+v, diagnostics %v", got, ds)
	}
	tg, w, d := got[0], got[1], got[2]
	if tg.Name != "target" || tg.DisplayName != "Target host" || tg.Type != "string" || tg.Default != nil || len(tg.Values) != 0 {
		t.Fatalf("target %+v", tg)
	}
	if w.DisplayName != "workers" || w.Type != "number" || w.Default.Value != "1" || len(w.Values) != 2 || w.Values[1].Value != "2" {
		t.Fatalf("workers %+v", w)
	}
	if d.DisplayName != "dryRun" || d.Type != "boolean" || d.Default.Value != "true" {
		t.Fatalf("dryRun %+v", d)
	}
}

func TestRootParamsUnknownType(t *testing.T) {
	_, ds := rootParams(t, "parameters:\n  - name: x\n    type: text\nsteps: []\n")
	if len(ds) != 1 || ds[0].Line != 3 || !strings.Contains(ds[0].Message, "unknown parameter type 'text'") {
		t.Fatalf("diagnostics %v", ds)
	}
}
