// SPDX-License-Identifier: Apache-2.0

// Package servertasks runs the tasks of pool: server jobs in the server, one look at a time
// (KTD10). Wait@1 runs in Step; the scheduler runs ManualApproval@1 itself, since it reads and
// writes approvals (KTD9).
package servertasks

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Progress is what a server task step stores between looks. The zero value is a step that has
// not been looked at.
type Progress struct {
	// Until is when a Wait@1 step's wait ends.
	Until time.Time `json:"until,omitzero"`
	// ApprovalID is the approval a ManualApproval@1 step created.
	ApprovalID int64 `json:"approvalId,omitempty"`
}

// ManualApproval is the snapshot a ManualApproval@1 step stores on its approval: its inputs with
// the defaults filled, and approvers as the usernames that name a user. The approvals API judges
// a response by it.
type ManualApproval struct {
	Approvers                           []string `json:"approvers"`
	AllowApproversToApproveTheirOwnRuns bool     `json:"allowApproversToApproveTheirOwnRuns"`
	OnTimeout                           string   `json:"onTimeout"`
	Instructions                        string   `json:"instructions"`
	NotifyUsers                         string   `json:"notifyUsers"`
}

// NewManualApproval reads the inputs of a ManualApproval@1 step, after macro expansion, with the
// manifest defaults filled: allowApproversToApproveTheirOwnRuns true and onTimeout reject. Boolean
// and pick-list values compare without case; any other value, such as a macro that expanded to
// nothing allowed, fails the step. Approvers holds every non-empty entry of the comma-separated
// list, for the caller to resolve.
func NewManualApproval(inputs map[string]string) (ManualApproval, error) {
	m := ManualApproval{Approvers: []string{}, Instructions: inputs["instructions"], NotifyUsers: inputs["notifyUsers"]}
	for _, a := range strings.Split(inputs["approvers"], ",") {
		if a = strings.TrimSpace(a); a != "" {
			m.Approvers = append(m.Approvers, a)
		}
	}
	allow, ok := inputs["allowApproversToApproveTheirOwnRuns"]
	switch {
	case !ok || strings.EqualFold(allow, "true"):
		m.AllowApproversToApproveTheirOwnRuns = true
	case !strings.EqualFold(allow, "false"):
		return m, fmt.Errorf("allowApproversToApproveTheirOwnRuns '%s' must be true or false", allow)
	}
	m.OnTimeout = strings.ToLower(inputs["onTimeout"])
	switch m.OnTimeout {
	case "":
		m.OnTimeout = "reject"
	case "reject", "resume":
	default:
		return m, fmt.Errorf("onTimeout '%s' must be reject or resume", inputs["onTimeout"])
	}
	return m, nil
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
