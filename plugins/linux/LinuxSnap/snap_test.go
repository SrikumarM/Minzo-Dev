// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// listSample is snap list --unicode=never --color=never as snapd prints it: a classic snap, a
// branch, a snap installed from a file (tracking -), an old-style bare risk and a disabled snap.
const listSample = `Name               Version          Rev    Tracking         Publisher    Notes
core22             20240111         1122   latest/stable    canonical**  base
hello-world        6.4              29     latest/stable    canonical**  -
code               1.85.1           151    latest/stable    vscode**     classic
lxd                5.21.1-2d13beb   28463  5.21/stable      canonical**  -
mytool             0.1              x1     -                -            -
oldie              2.0              7      stable           someone      -
fixer              1.2              40     1.2/edge/fix-1   someone      disabled
`

// refreshSample is snap refresh --list with updates for lxd and code.
const refreshSample = `Name  Version          Rev    Size   Publisher    Notes
lxd   5.21.2-34459c8   29351  95MB   canonical**  -
code  1.86.0           152    120MB  vscode**     classic
`

// fake answers snap list and snap refresh --list and records every other call.
type fake struct {
	list, updates string
	listErr, err  error
	calls         []string
}

func (f *fake) run(args ...string) (string, error) {
	switch line := strings.Join(args, " "); line {
	case "list --unicode=never --color=never":
		return f.list, f.listErr
	case "refresh --list":
		return f.updates, nil
	default:
		f.calls = append(f.calls, line)
		return "", f.err
	}
}

func TestParseList(t *testing.T) {
	m := parseList(listSample)
	if len(m) != 7 {
		t.Fatalf("got %d snaps: %v", len(m), m)
	}
	if got := m["lxd"]; got != (installed{"5.21.1-2d13beb", "28463", "5.21/stable"}) {
		t.Errorf("lxd %+v", got)
	}
	if got := m["mytool"]; got.tracking != "-" || got.rev != "x1" {
		t.Errorf("mytool %+v", got)
	}
	if len(parseList("")) != 0 || len(parseList("Name  Version  Rev  Tracking  Publisher  Notes\n")) != 0 {
		t.Error("an empty list is not empty")
	}
}

func TestNormChannel(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "stable": "latest/stable", "edge": "latest/edge", "latest/stable": "latest/stable",
		"1.2": "1.2/stable", "1.2/edge": "1.2/edge", "edge/fix-1": "latest/edge/fix-1",
		"1.2/edge/fix-1": "1.2/edge/fix-1", "5.21/candidate": "5.21/candidate",
	} {
		if got, err := normChannel(in); err != nil || got != want {
			t.Errorf("normChannel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got := normTracking("-"); got != "-" {
		t.Errorf("normTracking(-) = %q", got)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		list      string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"install a missing snap", map[string]string{"NAMES": "jq"}, listSample, false, "install -- jq", true},
		{"nothing installed yet", map[string]string{"NAMES": "jq"}, "", false, "install -- jq", true},
		{"installed is kept", map[string]string{"NAMES": "hello-world"}, listSample, false, "", false},
		{"duplicates once", map[string]string{"NAMES": "jq\njq, jq"}, listSample, false, "install -- jq", true},
		{"checkOnly changes nothing", map[string]string{"NAMES": "jq, lxd", "STATE": "latest", "CHANNEL": "5.0/stable"}, listSample, true, "", true},
		{"install with channel and classic", map[string]string{"NAMES": "go", "CHANNEL": "1.22/stable", "CLASSIC": "true"}, listSample, false, "install --channel=1.22/stable --classic -- go", true},
		{"install in devmode", map[string]string{"NAMES": "go", "DEVMODE": "true"}, listSample, false, "install --devmode -- go", true},
		{"classic ignored when installed", map[string]string{"NAMES": "hello-world", "CLASSIC": "true"}, listSample, false, "", false},
		{"short channel matches", map[string]string{"NAMES": "hello-world", "CHANNEL": "stable"}, listSample, false, "", false},
		{"bare tracking matches", map[string]string{"NAMES": "oldie", "CHANNEL": "latest/stable"}, listSample, false, "", false},
		{"track matches", map[string]string{"NAMES": "lxd", "CHANNEL": "5.21"}, listSample, false, "", false},
		{"branch matches", map[string]string{"NAMES": "fixer", "CHANNEL": "1.2/edge/fix-1"}, listSample, false, "", false},
		{"switch channel", map[string]string{"NAMES": "lxd", "CHANNEL": "5.0/stable"}, listSample, false, "refresh --channel=5.0/stable -- lxd", true},
		{"local snap switches", map[string]string{"NAMES": "mytool", "CHANNEL": "stable"}, listSample, false, "refresh --channel=latest/stable -- mytool", true},
		{"present ignores updates", map[string]string{"NAMES": "lxd, code"}, listSample, false, "", false},
		{"latest refreshes updates", map[string]string{"NAMES": "lxd, code, hello-world", "STATE": "latest"}, listSample, false, "refresh -- lxd|refresh -- code", true},
		{"latest up to date", map[string]string{"NAMES": "hello-world", "STATE": "latest"}, listSample, false, "", false},
		{"latest installs missing", map[string]string{"NAMES": "jq, lxd", "STATE": "latest"}, listSample, false, "install -- jq|refresh -- lxd", true},
		{"latest switch beats refresh", map[string]string{"NAMES": "lxd", "STATE": "latest", "CHANNEL": "5.0/stable"}, listSample, false, "refresh --channel=5.0/stable -- lxd", true},
		{"remove installed", map[string]string{"NAMES": "lxd, jq, code", "STATE": "absent"}, listSample, false, "remove -- lxd code", true},
		{"absent kept", map[string]string{"NAMES": "jq", "STATE": "absent"}, listSample, false, "", false},
		{"absent checkOnly", map[string]string{"NAMES": "lxd", "STATE": "absent"}, listSample, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{list: tt.list, updates: refreshSample}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name           string
		listErr, err   error
		want           string
		calls, changed bool
	}{
		{"snap missing", errNoSnap, nil, "snap is not on PATH", false, false},
		{"snapd not running", errors.New("snap list: error: cannot communicate with server: Get \"http://localhost/v2/snaps\": dial unix /run/snapd.socket: connect: no such file or directory"), nil, "snapd is not running", false, false},
		{"not root", nil, errors.New("snap install -- jq: error: access denied (try with sudo)"), "needs root", true, true},
		{"install fails", nil, errors.New("snap install -- jq: error: snap \"jq\" not found"), "install jq: snap install", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAMES", "jq")
			f := &fake{list: listSample, listErr: tt.listErr, err: tt.err}
			r := &task.Run{}
			err := run(r, f.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) || (len(f.calls) > 0) != tt.calls || r.Changed != tt.changed {
				t.Errorf("err %v, calls %q, changed %v; want %q", err, f.calls, r.Changed, tt.want)
			}
		})
	}
}

// Without snap, checkOnly warns and still says what it would install, instead of failing before any report.
func TestCheckOnlyWithoutSnap(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	t.Setenv("INPUT_NAMES", "jq")
	f := &fake{listErr: errNoSnap}
	r := &task.Run{CheckOnly: true}
	if err := run(r, f.run); err != nil || !r.Changed || len(f.calls) > 0 {
		t.Fatalf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	if out := b.String(); !strings.Contains(out, "type=warning]snap is not on PATH") || !strings.Contains(out, "Would install jq") {
		t.Errorf("logged %q", out)
	}
}
