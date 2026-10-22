// SPDX-License-Identifier: Apache-2.0

// Package servertasks runs the tasks of pool: server jobs in the server, one look at a time
// (KTD10). Only Wait@1 is implemented.
package servertasks

import (
	"fmt"
	"strconv"
	"time"
)

// Progress is what a server task step stores between looks. The zero value is a step that has
// not been looked at.
type Progress struct {
	// Until is when a Wait@1 step's wait ends.
	Until time.Time `json:"until,omitzero"`
}

// maxWait is the longest Wait@1 in minutes (60 days).
const maxWait = 86400

// Step looks at one server task step, task@major with inputs, at the database time now, given
// the progress p it stored on its last look. It returns done once the step succeeded; otherwise
// the progress to store, and the step is looked at again on a later reconcile. An error fails the
// step with its text.
func Step(task string, major int, inputs map[string]string, p Progress, now time.Time) (next Progress, done bool, err error) {
	switch ref := fmt.Sprintf("%s@%d", task, major); ref {
	case "Wait@1":
		return wait(inputs, p, now)
	case "ManualApproval@1":
		return p, false, fmt.Errorf("%s runs in pool: server from milestone M10", ref)
	default:
		return p, false, fmt.Errorf("%s runs in pool: server from milestone M12", ref)
	}
}

// wait ends delayForMinutes after its first look; 0, the default, ends at once.
func wait(inputs map[string]string, p Progress, now time.Time) (Progress, bool, error) {
	text, ok := inputs["delayForMinutes"]
	if !ok {
		text = "0"
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 || n > maxWait {
		return p, false, fmt.Errorf("delayForMinutes '%s' must be a whole number of minutes from 0 to %d", text, maxWait)
	}
	if p.Until.IsZero() {
		p.Until = now.Add(time.Duration(n) * time.Minute)
	}
	return p, !now.Before(p.Until), nil
}
