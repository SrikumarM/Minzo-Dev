// SPDX-License-Identifier: Apache-2.0

// Package ready checks that the agent can make a change before the change counts as one.
package ready

import (
	"fmt"

	"minzo.dev/plugins/internal/task"
)

// Change is r.Change with ready run first in a run that is not check-only: the administrator, server role
// or tool check of the change. task.Run.Change counts the change before apply runs, so a check inside apply
// would report changed=true for a step that changed nothing. The error reads as one from r.Change would.
func Change(r *task.Run, what string, ready, apply func() error) error {
	if !r.CheckOnly {
		if err := ready(); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
	}
	return r.Change(what, apply)
}
