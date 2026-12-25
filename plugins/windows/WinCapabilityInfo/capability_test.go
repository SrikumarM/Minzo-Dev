// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var machine = []string{"OpenSSH.Client~~~~0.0.1.0", "OpenSSH.Server~~~~0.0.1.0", "Rsat.ActiveDirectory.DS-LDS.Tools~~~~0.0.1.0",
	"Language.Basic~~~en-US~0.0.1.0", "Print.Fax.Scan~~~~0.0.1.0"}

// fake applies the query's pattern as the script does, with Go's regexp standing in for .NET's.
type fake struct {
	err     error
	queries []query
	calls   []string
}

func (f *fake) Capabilities(q query) (listing, error) {
	f.calls = append(f.calls, "Capabilities")
	f.queries = append(f.queries, q)
	if f.err != nil {
		return listing{}, f.err
	}
	re := regexp.MustCompile(q.Regex)
	var l listing
	for _, n := range machine {
		if re.MatchString(n) {
			l.Capabilities = append(l.Capabilities, capability{Name: n, State: "Installed"})
		}
	}
	l.Detailed = len(l.Capabilities) <= q.Limit
	return l, nil
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, []capability, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range inputs {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		}
	}
	var res struct {
		Capabilities []capability `json:"capabilities"`
	}
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
	}
	return outs, out.String(), res.Capabilities, err
}

func names(cs []capability) string {
	var n []string
	for _, c := range cs {
		n = append(n, strings.Split(c.Name, "~")[0])
	}
	return strings.Join(n, ",")
}

func TestNames(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"", "OpenSSH.Client,OpenSSH.Server,Rsat.ActiveDirectory.DS-LDS.Tools,Language.Basic,Print.Fax.Scan"},
		{"openssh.*", "OpenSSH.Client,OpenSSH.Server"},
		{"OpenSSH.Server~~~~0.0.1.0", "OpenSSH.Server"},
		{"OpenSSH.Server", ""}, // without a wildcard the full name must match
		{"OpenSSH.Server*\nRsat.*", "OpenSSH.Server,Rsat.ActiveDirectory.DS-LDS.Tools"},
		{"OpenSSH.Client*, Print.*", "OpenSSH.Client,Print.Fax.Scan"},
		{"Language.Basic~~~??-US*", "Language.Basic"},
		{"OpenSSHXServer*", ""}, // a dot is literal
		{"(OpenSSH).*|.*", ""},
		{"x';Write-Output INJECTED;'", ""},
	} {
		outs, _, cs, err := runWith(t, &fake{}, map[string]string{"name": tc.name})
		if err != nil || names(cs) != tc.want {
			t.Errorf("%q: %q, %v", tc.name, names(cs), err)
		}
		if outs["exists"] != map[bool]string{true: "true", false: "false"}[tc.want != ""] || outs["json"] == "" {
			t.Errorf("%q: outputs %v", tc.name, outs)
		}
	}
}

func TestOptions(t *testing.T) {
	logPath := filepath.Join(os.TempDir(), "mz-capability.log")
	f := &fake{}
	_, log, _, err := runWith(t, f, map[string]string{"source": `\\server\fod` + "\n" + `D:\FoD`, "disableWindowsUpdate": "true", "logLevel": "3", "logPath": logPath})
	if err != nil || !strings.Contains(log, "not offered when reading") {
		t.Fatal(err, log)
	}
	q := f.queries[0]
	if strings.Join(q.Sources, "|") != `\\server\fod|D:\FoD` || !q.LimitAccess || q.LogLevel != "WarningsInfo" || q.LogPath != logPath || q.Limit != detailLimit {
		t.Fatalf("%+v", q)
	}
	f = &fake{}
	runWith(t, f, map[string]string{"logLevel": "0", "source": "", "disableWindowsUpdate": "", "logPath": ""})
	if q := f.queries[0]; q.LogLevel != "Errors" || q.LimitAccess || q.Sources != nil || q.LogPath != "" {
		t.Fatalf("%+v", q)
	}
	f = &fake{}
	runWith(t, f, map[string]string{"logLevel": ""})
	if f.queries[0].LogLevel != "" {
		t.Fatalf("%+v", f.queries[0])
	}
}

func TestLimit(t *testing.T) {
	_, log, cs, err := runWith(t, &fake{}, nil)
	if err != nil || len(cs) != 5 || strings.Contains(log, "only their names") {
		t.Fatal(cs, log, err)
	}
	old := machine
	defer func() { machine = old }()
	machine = nil
	for i := range detailLimit + 1 {
		machine = append(machine, "Cap"+string(rune('A'+i))+"~~~~0.0.1.0")
	}
	_, log, cs, _ = runWith(t, &fake{}, nil)
	if len(cs) != detailLimit+1 || !strings.Contains(log, "only their names and states") {
		t.Fatal(len(cs), log)
	}
}

func TestReadError(t *testing.T) {
	outs, _, _, err := runWith(t, &fake{err: errors.New("DISM needs an agent running as administrator, also to read")}, nil)
	if err == nil || !strings.Contains(err.Error(), "read the capabilities: DISM needs an agent running as administrator") || len(outs) != 0 {
		t.Fatal(err, outs)
	}
}
