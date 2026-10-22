// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestWorst(t *testing.T) {
	for _, c := range []struct {
		results    []string
		none, want string
	}{
		{nil, skipped, skipped},
		{[]string{skipped, skipped}, protocol.Succeeded, protocol.Succeeded}, // a run whose stages were all skipped (R6)
		{[]string{protocol.Succeeded, skipped}, skipped, protocol.Succeeded},
		{[]string{protocol.Succeeded, protocol.SucceededWithIssues}, skipped, protocol.SucceededWithIssues},
		{[]string{protocol.SucceededWithIssues, protocol.Failed, protocol.Succeeded}, skipped, protocol.Failed},
		{[]string{protocol.Failed, protocol.Canceled, protocol.Succeeded}, skipped, protocol.Canceled},
	} {
		if got := worst(c.results, c.none); got != c.want {
			t.Errorf("worst(%q, %q) = %q, want %q", c.results, c.none, got, c.want)
		}
	}
}
