// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// fake is a DNS server: role says whether the role is installed, zones holds the records by zone.
type fake struct {
	role    bool
	roleErr error
	zones   map[string][]record
	readErr error
	calls   []string
	asked   []query
}

func (f *fake) HasRole() (bool, error) {
	f.calls = append(f.calls, "HasRole")
	return f.role, f.roleErr
}

func (f *fake) Records(q query) (bool, []record, error) {
	f.calls = append(f.calls, "Records")
	f.asked = append(f.asked, q)
	recs, ok := f.zones[strings.ToLower(q.Zone)]
	var out []record
	for _, r := range recs {
		if (q.Name == "" || strings.EqualFold(r.Name, q.Name)) && (q.Type == "" || r.Type == q.Type) {
			out = append(out, r)
		}
	}
	return ok, out, f.readErr
}

func str(s string) *string { return &s }

func newFake() *fake {
	return &fake{role: true, zones: map[string][]record{"corp.test": {
		{Name: "www", Type: "A", TTL: 3600, Data: map[string]any{"IPv4Address": "10.0.0.6"}},
		{Name: "www", Type: "A", TTL: 3600, Data: map[string]any{"IPv4Address": "10.0.0.5"}},
		{Name: "@", Type: "SOA", TTL: 3600, Data: map[string]any{"PrimaryServer": "dc1.corp.test.", "ExpireLimit": 86400}},
		{Name: "@", Type: "NS", TTL: 3600, Data: map[string]any{"NameServer": "dc1.corp.test."}},
		{Name: "_ldap._tcp", Type: "SRV", TTL: 600, Timestamp: str("2026-12-01T10:00:00"),
			Data: map[string]any{"DomainName": "dc1.corp.test.", "Port": 389, "Priority": 0, "Weight": 100}},
		{Name: "txt", Type: "TXT", TTL: 300, Data: map[string]any{"DescriptiveText": []any{"v=spf1 -all", "b"}}},
		{Name: "dc1", Type: "HINFO", TTL: 300, Data: map[string]any{"Cpu": "x64", "OperatingSystem": "Windows"}},
	}}}
}

// outputs runs fn with the outputs captured.
func outputs(t *testing.T, fn func()) map[string]string {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	defer func() { task.Out = old }()
	fn()
	un := strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")
	outs := map[string]string{}
	for _, line := range strings.Split(b.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[un.Replace(k)] = un.Replace(v)
		}
	}
	return outs
}

func setInputs(t *testing.T, in map[string]string) {
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func result(t *testing.T, outs map[string]string) []record {
	var r struct{ Records []record }
	if err := json.Unmarshal([]byte(outs["json"]), &r); err != nil {
		t.Fatalf("json %q: %v", outs["json"], err)
	}
	return r.Records
}

func TestRecords(t *testing.T) {
	setInputs(t, map[string]string{"zone": "corp.test"})
	f := newFake()
	var err error
	outs := outputs(t, func() { err = run(f) })
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range result(t, outs) {
		got = append(got, r.Name+" "+r.Type+" "+strings.Join(r.RecordValues, ","))
	}
	want := "@ NS dc1.corp.test.|@ SOA |_ldap._tcp SRV dc1.corp.test.|dc1 HINFO |txt TXT v=spf1 -all,b|www A 10.0.0.5|www A 10.0.0.6"
	if strings.Join(got, "|") != want {
		t.Fatalf("records\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}
	if outs["count"] != "7" || outs["exists"] != "true" {
		t.Fatalf("outputs %v", outs)
	}
	recs := result(t, outs)
	if !recs[2].Aging || recs[0].Aging || recs[2].TTL != 600 || recs[1].RecordValues == nil {
		t.Fatalf("aging, ttl or values wrong: %+v", recs)
	}
	if b, err := os.ReadFile(outs["resultFile"]); err != nil || string(b) != outs["json"] {
		t.Fatalf("result file %q (%v) differs from json", b, err)
	}
	if strings.Join(f.calls, " ") != "HasRole Records" {
		t.Fatalf("calls %q", f.calls)
	}
}

func TestQuery(t *testing.T) {
	for _, tc := range []struct {
		in   map[string]string
		want query
	}{
		{map[string]string{"zone": "corp.test."}, query{Zone: "corp.test"}},
		{map[string]string{"zone": "corp.test", "name": "www"}, query{Zone: "corp.test", Name: "www"}},
		{map[string]string{"zone": "corp.test", "name": "@"}, query{Zone: "corp.test", Name: "@"}},
		{map[string]string{"zone": "corp.test", "name": "CORP.test."}, query{Zone: "corp.test", Name: "@"}},
		{map[string]string{"zone": "corp.test", "name": "www.Corp.Test"}, query{Zone: "corp.test", Name: "www"}},
		{map[string]string{"zone": "corp.test", "name": "*.app"}, query{Zone: "corp.test", Name: "*.app"}},
		{map[string]string{"zone": "corp.test", "name": "a.corp.testx"}, query{Zone: "corp.test", Name: "a.corp.testx"}},
		{map[string]string{"zone": "corp.test", "type": "mx", "zoneScope": "europe"}, query{Zone: "corp.test", Type: "MX", ZoneScope: "europe"}},
		{map[string]string{"zone": "10.in-addr.arpa", "name": "5.0.0", "type": "PTR"}, query{Zone: "10.in-addr.arpa", Name: "5.0.0", Type: "PTR"}},
	} {
		setInputs(t, tc.in)
		f := newFake()
		outputs(t, func() { run(f) })
		if len(f.asked) != 1 || f.asked[0] != tc.want {
			t.Errorf("inputs %v asked %+v, want %+v", tc.in, f.asked, tc.want)
		}
	}
}

func TestFilters(t *testing.T) {
	for _, tc := range []struct {
		in    map[string]string
		count string
	}{
		{map[string]string{"zone": "corp.test", "name": "www"}, "2"},
		{map[string]string{"zone": "corp.test", "name": "@", "type": "NS"}, "1"},
		{map[string]string{"zone": "corp.test", "name": "nobody"}, "0"},
	} {
		setInputs(t, tc.in)
		var err error
		outs := outputs(t, func() { err = run(newFake()) })
		if err != nil || outs["count"] != tc.count || outs["exists"] != strconv.FormatBool(tc.count != "0") {
			t.Errorf("inputs %v: err %v, outputs %v", tc.in, err, outs)
		}
		if tc.count == "0" && !strings.Contains(outs["json"], `"records":[]`) {
			t.Errorf("no records gives %q, want an empty list", outs["json"])
		}
	}
}

// TestNoRole: a machine without the DNS Server role fails plainly before PowerShell starts.
func TestNoRole(t *testing.T) {
	setInputs(t, map[string]string{"zone": "corp.test"})
	f := newFake()
	f.role = false
	var err error
	outs := outputs(t, func() { err = run(f) })
	if err == nil || !strings.Contains(err.Error(), "needs the DNS Server role") || outs["resultFile"] != "" {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
	if strings.Join(f.calls, " ") != "HasRole" {
		t.Fatalf("calls %q, want only the role check", f.calls)
	}
}

func TestFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    *fake
		zone string
		want string
	}{
		{"role check fails", &fake{roleErr: errors.New("Access is denied.")}, "corp.test", "check for the DNS Server role"},
		{"no such zone", newFake(), "other.test", "the input zone is \"other.test\", but the DNS server on this machine has no such zone"},
		{"read fails", &fake{role: true, zones: map[string][]record{"corp.test": nil}, readErr: errors.New("Access denied")}, "corp.test", "read the records of zone corp.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInputs(t, map[string]string{"zone": tc.zone})
			var err error
			outs := outputs(t, func() { err = run(tc.f) })
			if err == nil || !strings.Contains(err.Error(), tc.want) || outs["resultFile"] != "" {
				t.Fatalf("err %v, outputs %v", err, outs)
			}
		})
	}
}

func TestCheckOnlySame(t *testing.T) {
	setInputs(t, map[string]string{"zone": "corp.test"})
	var jsons []string
	for _, c := range []string{"false", "true"} {
		t.Setenv("INPUT_CHECKONLY", c)
		outs := outputs(t, func() { infoout.Main(func() error { return run(newFake()) }) })
		if outs["changed"] != "false" {
			t.Fatalf("checkOnly %s: changed %q", c, outs["changed"])
		}
		jsons = append(jsons, outs["json"])
	}
	if jsons[0] != jsons[1] || jsons[0] == "" {
		t.Fatalf("results differ: %q", jsons)
	}
}
