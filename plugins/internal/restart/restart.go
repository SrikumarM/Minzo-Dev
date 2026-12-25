// SPDX-License-Identifier: Apache-2.0

// Package restart asks the agent to restart its machine once the job has ended.
package restart

import (
	"fmt"

	"minzo.dev/plugins/internal/task"
)

// Ask asks for a restart after delay seconds; the agent then waits postDelay seconds after the restart
// before it takes a job. Agents older than 1.0.11 ignore it.
func Ask(delay, postDelay int, msg string) {
	fmt.Fprintf(task.Out, "##mz[task.restart delay=%d;postDelay=%d]%s\n", delay, postDelay, task.Escape(msg))
}
