// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"strings"
	"testing"
)

// TestDocsKeysExist guards the hover docs against drift: every entry in Docs() must name a key the
// schema actually accepts, so a renamed or removed key cannot leave a doc line that explains nothing.
// A "<context>.<key>" entry must exist in Keys()[context] (or be a step kind for a step-kind
// context); a bare entry must exist in some context or be a step kind.
func TestDocsKeysExist(t *testing.T) {
	keys := Keys()
	all := map[string]bool{}
	for _, list := range keys {
		for _, k := range list {
			all[k] = true
		}
	}
	for _, k := range StepKinds() {
		all[k] = true
	}
	has := func(list []string, k string) bool {
		for _, v := range list {
			if v == k {
				return true
			}
		}
		return false
	}
	for entry := range Docs() {
		ctx, key, scoped := strings.Cut(entry, ".")
		if scoped {
			list, ok := keys[ctx]
			if !ok {
				t.Errorf("docs entry %q names context %q, which Keys() does not define", entry, ctx)
				continue
			}
			if !has(list, key) && !has(StepKinds(), key) {
				t.Errorf("docs entry %q names key %q, which context %q does not accept", entry, key, ctx)
			}
			continue
		}
		if !all[entry] {
			t.Errorf("docs entry %q names no key any context accepts", entry)
		}
	}
}
