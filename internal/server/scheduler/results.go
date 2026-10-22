// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// skipped is the result of work that never ran. No agent reports it, so protocol has no constant.
const skipped = "Skipped"

// rank orders the results that count, from best to worst (R6). Skipped and unknown results are 0.
var rank = map[string]int{protocol.Succeeded: 1, protocol.SucceededWithIssues: 2, protocol.Failed: 3, protocol.Canceled: 4}

// resultOf is the result of finished dispatch d; a finished dispatch without one counts as Failed.
func resultOf(d store.Dispatch) string {
	if d.Result == nil {
		return protocol.Failed
	}
	return *d.Result
}

// soften turns a failure of a continueOnError job into SucceededWithIssues (R5).
func (in *instance) soften(result string) string {
	if result == protocol.Failed && in.job.ContinueOnError {
		return protocol.SucceededWithIssues
	}
	return result
}

// worst returns the worst of results: Canceled, then Failed, SucceededWithIssues and Succeeded.
// Skipped parts do not count; none is returned when every part was skipped or there is none.
func worst(results []string, none string) string {
	w := none
	for _, r := range results {
		if rank[r] > rank[w] {
			w = r
		}
	}
	return w
}
