// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
)

// $(Build.BuildId) is not known at expansion: it stays as the mark the insert replaces, in any case.
func TestExpandNameBuildID(t *testing.T) {
	now := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	for _, format := range []string{"$(Build.BuildId)", "$(build.BuildId)", "$(BUILD.BUILDID)"} {
		n, err := ExpandName(format, now, nil)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if got := n.BuildNumber(1); got != store.BuildIDMark {
			t.Fatalf("%s: BuildNumber = %q, want the mark", format, got)
		}
	}
	n, err := ExpandName("app-$(build.BuildId)$(Rev:.r)", now, map[string]string{"Build.BuildId": "42"})
	if err != nil || n.BuildNumber(3) != "app-42.3" {
		t.Fatalf("known id: %q, %v", n.BuildNumber(3), err)
	}
	if _, err := ExpandName("$(Build.Nope)", now, nil); err == nil || !strings.Contains(err.Error(), "unknown token") {
		t.Fatalf("unknown Build token: %v", err)
	}
}
