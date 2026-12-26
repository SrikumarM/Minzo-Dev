// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/expr"
)

// TestRuntimeValuesShareOneTextBudget: the $[ ] values of one job instance share one text budget,
// so many values cannot each build or copy up to the limit.
func TestRuntimeValuesShareOneTextBudget(t *testing.T) {
	// Each replace builds 12.25 MB, under the limit on its own.
	big := "replace('" + strings.Repeat("a", 3500) + "', 'a', '" + strings.Repeat("b", 3500) + "')"
	c := &condition{vars: expr.NewObject()}
	if _, err := c.text(big, c.vars); err != nil {
		t.Fatalf("the first value: %v", err)
	}
	if _, err := c.text(big, c.vars); err == nil || !strings.Contains(err.Error(), "expanded text limit") {
		t.Fatalf("the second value: got %v, want the expanded text limit error", err)
	}
	// Another instance starts with a fresh budget.
	if _, err := (&condition{vars: expr.NewObject()}).text(big, expr.NewObject()); err != nil {
		t.Fatalf("a new instance: %v", err)
	}

	// Plain references build nothing, but each result is kept with the job, so they count too.
	vars := expr.NewObject()
	vars.Set("v", expr.String(strings.Repeat("x", 1<<20)))
	c = &condition{vars: vars}
	var err error
	for i := 0; i < 30 && err == nil; i++ {
		_, err = c.text("variables.v", vars)
	}
	if err == nil || !strings.Contains(err.Error(), "expanded text limit") {
		t.Fatalf("30 copies of a 1 MB value: got %v, want the expanded text limit error", err)
	}
}
