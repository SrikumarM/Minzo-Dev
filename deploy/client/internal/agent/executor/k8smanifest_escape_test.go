// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// K8sManifest@1 bake: a comma, a backslash or a leading { in an override value stays inside that
// one helm value, so a queued tag cannot set another chart value.
func TestK8sBakeEscapesOverrides(t *testing.T) {
	rec := fakeFeedTool(t, "helm", "true")
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"chart/Chart.yaml": "name: x"})
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(installStep("K8sManifest", map[string]string{"action": "bake", "helmChart": "chart",
		"overrides": "image.tag:1.0,image.repository=evil\nlist:{a}image.repository=evil\nreplicas:3"})))
	wantResults(t, f, protocol.Succeeded)
	calls := feedCalls(t, rec)
	if len(calls) != 1 {
		t.Fatalf("helm calls %q", calls)
	}
	args := strings.Fields(calls[0][0])
	for _, w := range []string{`image.tag=1.0\,image.repository=evil`, `list=\{a}image.repository=evil`, "replicas=3"} {
		if !slices.Contains(args, w) {
			t.Errorf("no argument %q in %q", w, args)
		}
	}
	// The fake helm's echo reads backslashes, so the backslash rule is checked here.
	if got := helmSetEscape(`a,b\c`); got != `a\,b\\c` {
		t.Errorf("escape %q", got)
	}
}
