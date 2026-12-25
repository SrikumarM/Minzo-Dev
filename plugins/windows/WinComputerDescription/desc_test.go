// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the three texts in memory.
type fake struct {
	vals     map[string]string
	getErr   error
	setErr   error
	readyErr error
	calls    []string
}

func (f *fake) Get(input string) (string, error) { return f.vals[input], f.getErr }
func (f *fake) Set(input, v string) error {
	f.calls = append(f.calls, input+"="+v)
	if f.setErr != nil {
		return f.setErr
	}
	f.vals[input] = v
	return nil
}
func (f *fake) Ready() error           { return f.readyErr }
func (f *fake) open() (machine, error) { return f, nil }

func newFake() *fake {
	return &fake{vals: map[string]string{"description": "old", "organization": "Org", "owner": "Me"}}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"all already set", map[string]string{"description": "old", "organization": "Org", "owner": "Me"}, false, "", false},
		{"description only", map[string]string{"description": "Build agent 3"}, false, "description=Build agent 3", true},
		{"organization only", map[string]string{"organization": "Minzo"}, false, "organization=Minzo", true},
		{"owner only", map[string]string{"owner": "Ops"}, false, "owner=Ops", true},
		{"two of three differ", map[string]string{"description": "new", "organization": "Org", "owner": "Ops"}, false, "description=new|owner=Ops", true},
		{"case counts", map[string]string{"owner": "me"}, false, "owner=me", true},
		{"checkOnly changes nothing", map[string]string{"description": "new", "owner": "Ops"}, true, "", true},
		{"checkOnly already set", map[string]string{"owner": "Me"}, true, "", false},
		{"unicode text", map[string]string{"description": "Büro-Rechner ✓"}, false, "description=Büro-Rechner ✓", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := newFake()
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would set") {
				t.Errorf("checkOnly does not say what it would do:\n%s", out.String())
			}
			if !tt.checkOnly {
				r2, before := &task.Run{}, len(f.calls)
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) != before {
					t.Errorf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_DESCRIPTION", "new")
	boom := errors.New("boom")
	f := newFake()
	f.getErr = boom
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("get error: %v, calls %q", err, f.calls)
	}
	f = newFake()
	f.setErr = errors.New("this change needs an agent running as administrator")
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "administrator") || !strings.Contains(err.Error(), "computer description") || !r.Changed {
		t.Errorf("set error: %v, changed %v", err, r.Changed)
	}
	if err := run(&task.Run{}, func() (machine, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("open error: %v", err)
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_DESCRIPTION", "new")
	notReady := errors.New("this change needs an agent running as administrator")
	f := newFake()
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
