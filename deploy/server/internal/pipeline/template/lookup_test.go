// SPDX-License-Identifier: Apache-2.0

package template

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestLargeMappingLookup: reading a property of a mapping with many keys inside nested each loops
// does not scan every key on every read.
func TestLargeMappingLookup(t *testing.T) {
	var keys strings.Builder
	for i := range 50_000 {
		fmt.Fprintf(&keys, "k%d: 1, ", i)
	}
	list := "[" + strings.Repeat("1,", 199) + "1]"
	root := "parameters:\n  - name: o\n    type: object\n    default: {" + keys.String() + "z: ''}\n" +
		"  - name: l\n    type: object\n    default: " + list + `
steps:
  - ${{ each a in parameters.l }}:
    - ${{ each b in parameters.l }}:
      - ${{ if parameters.o.z }}:
        - script: x
  - script: ${{ parameters.o.K49999 }}
`
	start := time.Now()
	res := ok(t, map[string]string{"self:pipeline.yml": root})
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("40,000 reads of a 50,000-key mapping took %v", d)
	}
	if got := key(res, "steps"); got != "[{script: 1}]" {
		t.Fatalf("steps %s", got)
	}
}

// nineteenMB is a variable whose replace builds 19,360,000 characters, which leaves about 1.6 MB
// of the compile's function budget.
var nineteenMB = "variables:\n  big: ${{ replace('" + strings.Repeat("x", 4400) + "', 'x', '" + strings.Repeat("y", 4400) + "') }}\n"

// TestSpentBudgetStopsTheCompile: once a function passes the budget the compile stops, so the
// expressions after it do not each report the same limit.
func TestSpentBudgetStopsTheCompile(t *testing.T) {
	root := nineteenMB + "  again: ${{ replace('" + strings.Repeat("x", 2000) + "', 'x', '" + strings.Repeat("y", 2000) + "') }}\n" +
		"steps:\n" + strings.Repeat("  - script: ${{ eq('a', 'b') }}\n", 20)
	res, ds := run(t, map[string]string{"self:pipeline.yml": root})
	if res.Tree != nil || len(ds) != 1 || !strings.Contains(ds[0].String(), "pipeline.yml:3:10: replace() would build 4000000 characters") {
		t.Fatalf("want one diagnostic for the second replace, got %v", ds)
	}
}

// TestComputedCollectionSpendsTheBudget: each over a computed value copies its tree, and the copy
// spends the budget, so an outer loop cannot copy a large value once per iteration for free.
func TestComputedCollectionSpendsTheBudget(t *testing.T) {
	var keys strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&keys, "k%d: 1, ", i)
	}
	root := "parameters:\n  - name: n\n    type: object\n    default: [{" + keys.String() + "z: 1}]\n" +
		"  - name: l\n    type: object\n    default: [" + strings.Repeat("1,", 599) + "1]\n" + nineteenMB + `
steps:
  - ${{ each a in parameters.l }}:
    - ${{ each x in iif(true, parameters.n, '') }}: []
`
	fails(t, map[string]string{"self:pipeline.yml": root}, "pipeline.yml:13:7: the collection of '${{")
}
