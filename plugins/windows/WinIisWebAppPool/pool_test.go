// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

// fake is IIS with one pool. Read compares like the script, without case.
type fake struct {
	exists  bool
	state   string
	current map[string]string
	roleErr error
	readErr error
	reads   int
	calls   []string
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) Read(_ string, attrs []attr) (*pool, error) {
	f.reads++
	if f.readErr != nil {
		return nil, f.readErr
	}
	p := &pool{Exists: f.exists, State: f.state}
	for _, a := range attrs {
		v := a.Value
		if a.IsList {
			v = strings.Join(a.List, ", ")
		}
		p.Attrs = append(p.Attrs, attrState{Key: a.Key, Current: f.current[a.Key], Equal: f.exists && strings.EqualFold(f.current[a.Key], v)})
	}
	return p, nil
}
func (f *fake) Apply(op string, args map[string]any) error {
	s := op + " " + fmt.Sprint(args["name"])
	if a, ok := args["attrs"].([]attr); ok {
		for _, x := range a {
			s += " " + x.Key + "=" + x.Value + strings.Join(x.List, "|")
		}
	}
	f.calls = append(f.calls, s)
	return nil
}

var inputNames = []string{"name", "state", "attributes"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

func existing() *fake {
	return &fake{exists: true, state: "Started", current: map[string]string{
		"managedPipelineMode": "Integrated", "processModel.identityType": "ApplicationPoolIdentity", "autoStart": "true",
		"recycling.periodicRestart.schedule": "03:00:00"}}
}

func TestRun(t *testing.T) {
	cases := []struct {
		name  string
		f     *fake
		in    map[string]string
		calls []string
		state string
	}{
		{"create", &fake{}, map[string]string{"attributes": "managedPipelineMode: Classic\nprocessModel:\n  identityType: NetworkService"},
			[]string{"create MzPool managedPipelineMode=Classic processModel.identityType=NetworkService"}, "started"},
		{"create stopped by autoStart", &fake{}, map[string]string{"attributes": "{autoStart: false}"},
			[]string{"create MzPool autoStart=false"}, "stopped"},
		{"create and start", &fake{}, map[string]string{"state": "started"}, []string{"create MzPool", "start MzPool"}, "started"},
		{"create and stop", &fake{}, map[string]string{"state": "stopped"}, []string{"create MzPool", "stop MzPool"}, "stopped"},
		{"in place", existing(), map[string]string{"attributes": "managedPipelineMode: integrated\nprocessModel.identityType: ApplicationPoolIdentity"}, nil, "started"},
		{"in place started", existing(), map[string]string{"state": "started"}, nil, "started"},
		{"one differs", existing(), map[string]string{"attributes": "managedPipelineMode: Integrated\nprocessModel.identityType: NetworkService"},
			[]string{"set MzPool processModel.identityType=NetworkService"}, "started"},
		{"list differs", existing(), map[string]string{"attributes": "recycling.periodicRestart.schedule: ['03:00:00', '15:00:00']"},
			[]string{"set MzPool recycling.periodicRestart.schedule=03:00:00|15:00:00"}, "started"},
		{"list same", existing(), map[string]string{"attributes": "recycling.periodicRestart.schedule: ['03:00:00']"}, nil, "started"},
		{"stop", existing(), map[string]string{"state": "stopped"}, []string{"stop MzPool"}, "stopped"},
		{"stopping counts as stopped", &fake{exists: true, state: "Stopping"}, map[string]string{"state": "stopped"}, nil, "stopped"},
		{"start a stopped one", &fake{exists: true, state: "Stopped"}, map[string]string{"state": "started"}, []string{"start MzPool"}, "started"},
		{"present keeps it stopped", &fake{exists: true, state: "Stopped"}, map[string]string{}, nil, "stopped"},
		{"restarted always", existing(), map[string]string{"state": "restarted"}, []string{"recycle MzPool"}, "started"},
		{"set then stop", existing(), map[string]string{"state": "stopped", "attributes": "autoStart: false"},
			[]string{"set MzPool autoStart=false", "stop MzPool"}, "stopped"},
		{"remove", existing(), map[string]string{"state": "absent"}, []string{"remove MzPool"}, "absent"},
		{"remove a missing one", &fake{}, map[string]string{"state": "absent"}, nil, "absent"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in["name"] = "MzPool"
			setInputs(t, c.in)
			for _, checkOnly := range []bool{false, true} {
				var b bytes.Buffer
				task.Out = &b
				f := *c.f
				f.calls = nil
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, &f); err != nil {
					t.Fatalf("checkOnly %v: %v", checkOnly, err)
				}
				want := c.calls
				if checkOnly {
					want = nil
					if n := strings.Count(b.String(), "Would "); n != len(c.calls) {
						t.Errorf("checkOnly logged %d Would lines, want %d:\n%s", n, len(c.calls), b.String())
					}
				}
				if fmt.Sprint(f.calls) != fmt.Sprint(want) {
					t.Errorf("checkOnly %v: calls %q, want %q", checkOnly, f.calls, want)
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Errorf("checkOnly %v: changed %v, want %v", checkOnly, r.Changed, len(c.calls) > 0)
				}
				if !strings.Contains(b.String(), "variable=state;isOutput=true]"+c.state+"\n") {
					t.Errorf("state output is not %s:\n%s", c.state, b.String())
				}
			}
		})
	}
}

// TestSecondRun: a pool already set as asked reports no change, so the run after a change is quiet.
func TestSecondRun(t *testing.T) {
	setInputs(t, map[string]string{"name": "MzPool", "state": "started", "attributes": "managedPipelineMode: Classic"})
	task.Out = io.Discard
	f := &fake{}
	r := &task.Run{}
	if err := run(r, f); err != nil || !r.Changed {
		t.Fatalf("first run: %v, changed %v", err, r.Changed)
	}
	f = &fake{exists: true, state: "Started", current: map[string]string{"managedPipelineMode": "Classic"}}
	r = &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
		t.Fatalf("second run: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
}

// TestSecret: a password is masked before anything else and never logged.
func TestSecret(t *testing.T) {
	setInputs(t, map[string]string{"name": "MzPool", "attributes": "processModel:\n  identityType: SpecificUser\n  userName: MinzoTestUser\n  password: 'S3cr;et pass'"})
	var b bytes.Buffer
	task.Out = &b
	f := existing()
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.HasPrefix(out, "##mz[task.setsecret]S3cr%3Bet pass\n") {
		t.Errorf("the password is not masked first:\n%s", out)
	}
	if strings.Count(out, "S3cr") != 1 {
		t.Errorf("the password shows outside the mask:\n%s", out)
	}
	if !strings.Contains(out, "processModel.password to a new secret value") {
		t.Errorf("the change is not logged:\n%s", out)
	}
}

func TestFailures(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "MzPool"})
	f := &fake{roleErr: errors.New(iis.NotInstalled)}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.reads > 0 {
		t.Errorf("no IIS: %v, reads %d", err, f.reads)
	}
	f = &fake{readErr: errors.New("the input attributes, key bogus: IIS has no such setting")}
	if err := run(&task.Run{}, f); err == nil || len(f.calls) > 0 {
		t.Errorf("bad key: %v, calls %q", err, f.calls)
	}
}

// TestScriptCoversOps: every op a plan can name has a branch in the apply script, and no script runs
// text as code or reads the environment.
func TestScriptCoversOps(t *testing.T) {
	for _, op := range []string{"create", "set", "remove", "start", "stop", "recycle"} {
		if !strings.Contains(applyScript, "\n  '"+op+"' {") {
			t.Errorf("the apply script has no branch for %s", op)
		}
	}
	bad := regexp.MustCompile(`\$env:|Invoke-Expression|iex |IIS:\\`)
	for _, s := range []string{readScript, applyScript} {
		if bad.MatchString(s) {
			t.Errorf("a script reads the environment, runs text as code or uses a provider path")
		}
	}
}
