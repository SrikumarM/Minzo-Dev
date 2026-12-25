// SPDX-License-Identifier: Apache-2.0

package ready

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// TestChange: a ready check that fails stops the run before the change counts or applies; check-only runs
// skip it and report the change.
func TestChange(t *testing.T) {
	task.Out = io.Discard
	notAdmin := errors.New("this change needs an agent running as administrator")
	for _, tt := range []struct {
		checkOnly, ready, wantChanged, wantApplied bool
		wantErr                                    string
	}{
		{false, false, false, false, "set x: this change needs an agent running as administrator"},
		{false, true, true, true, ""},
		{true, false, true, false, ""},
	} {
		r := &task.Run{CheckOnly: tt.checkOnly}
		applied := false
		err := Change(r, "set x", func() error {
			if !tt.ready {
				return notAdmin
			}
			return nil
		}, func() error { applied = true; return nil })
		want := tt.wantErr
		if want == "" {
			want = "<nil>"
		}
		if fmt.Sprint(err) != want || r.Changed != tt.wantChanged || applied != tt.wantApplied {
			t.Errorf("%+v: err %v changed %v applied %v", tt, err, r.Changed, applied)
		}
		if err != nil && !errors.Is(err, notAdmin) {
			t.Errorf("the error %v does not wrap the ready error", err)
		}
	}
}
