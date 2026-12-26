// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"fmt"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

func readTriggers(t *testing.T, src string) (Triggers, *diag.List) {
	t.Helper()
	l := &diag.List{}
	root := ytree.Parse("p.yml", []byte(src), &ytree.Budget{}, l)
	if root == nil {
		t.Fatalf("parse: %v", l.Items())
	}
	return ReadTriggers(root, l), l
}

func errorsOf(l *diag.List) string {
	var out []string
	for _, d := range l.Items() {
		out = append(out, d.String())
	}
	return strings.Join(out, "\n")
}

// TestTriggerLimits: aliases that repeat one long text, too many schedules, and a long cron or
// displayName are errors, found before the rules are copied; the messages do not repeat the text.
func TestTriggerLimits(t *testing.T) {
	big := strings.Repeat("b", 200_000)
	tests := map[string]struct{ src, want string }{
		"aliased text": {"trigger:\n  branches:\n    include: [&b " + big + ", *b, *b, *b, *b, *b]\n", "more than 1048576 bytes"},
		"aliased cron": {"schedules:\n  - cron: &c " + big + "\n" + strings.Repeat("  - cron: *c\n", 5), "more than 1048576 bytes"},
		"schedules":    {"schedules:\n" + strings.Repeat("  - cron: '0 3 * * *'\n", MaxSchedules+1), "at most 100 schedules"},
		"cron":         {"schedules:\n  - cron: " + strings.Repeat("1", MaxScheduleText+1) + "\n", "at most 256 bytes"},
		"displayName":  {"schedules:\n  - cron: '0 3 * * *'\n    displayName: " + strings.Repeat("n", MaxScheduleText+1) + "\n", "at most 256 bytes"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tr, l := readTriggers(t, tt.src)
			msg := errorsOf(l)
			if !l.HasErrors() || !strings.Contains(msg, tt.want) || len(msg) > 1000 {
				t.Fatalf("errors %.300q, want one containing %q", msg, tt.want)
			}
			if len(tr.Schedules) != 0 || tr.Trigger != nil {
				t.Fatalf("rules read past the limit: %d schedules, trigger %v", len(tr.Schedules), tr.Trigger != nil)
			}
		})
	}

	src := "schedules:\n" + strings.Repeat(fmt.Sprintf("  - cron: '0 3 * * *'\n    displayName: %s\n", strings.Repeat("n", MaxScheduleText)), MaxSchedules)
	if tr, l := readTriggers(t, src); l.HasErrors() || len(tr.Schedules) != MaxSchedules {
		t.Fatalf("schedules at the limits: %d read, errors %s", len(tr.Schedules), errorsOf(l))
	}
}
