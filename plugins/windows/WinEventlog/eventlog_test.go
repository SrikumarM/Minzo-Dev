// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeLogs: MinzoTestLog (sources MinzoTestLog and MinzoTestSrc, 1MB, OverwriteOlder 7 days, 3 entries)
// and Application (source AppSrc, 20MB, overwrite as needed, 50 entries).
type fakeLogs struct {
	logs    map[string]*logState
	entries map[string]uint64
	calls   []string
	fail    error
}

// abs is an absolute path where the tests run, as check.Path reads paths for the OS it runs on.
func abs(name string) string { return filepath.Join(os.TempDir(), name) }

var msg = abs("msg.dll")

func newFake() *fakeLogs {
	return &fakeLogs{
		logs: map[string]*logState{
			"MinzoTestLog": {Name: "MinzoTestLog", MaxSize: 1024 * 1024, Retention: 7 * daySeconds,
				Sources: []source{{Name: "MinzoTestLog", Message: msg}, {Name: "MinzoTestSrc", Message: msg}}},
			"Application": {Name: "Application", MaxSize: 20 << 20, Sources: []source{{Name: "AppSrc"}}},
		},
		entries: map[string]uint64{"MinzoTestLog": 3, "Application": 50},
	}
}

func (f *fakeLogs) find(name string) *logState {
	for k, l := range f.logs {
		if strings.EqualFold(k, name) {
			return l
		}
	}
	return nil
}

func (f *fakeLogs) Get(name string) (logState, bool, error) {
	l := f.find(name)
	if l == nil {
		return logState{}, false, nil
	}
	c := *l
	c.Sources = slices.Clone(l.Sources)
	return c, true, nil
}
func (f *fakeLogs) SourceOwner(s string) (string, bool, error) {
	for _, l := range f.logs {
		if index(l.Sources, s) >= 0 {
			return l.Name, true, nil
		}
	}
	return "", false, nil
}
func (f *fakeLogs) Entries(log string) (uint64, error) { return f.entries[log], nil }
func (f *fakeLogs) change(c string) error {
	f.calls = append(f.calls, c)
	return f.fail
}
func (f *fakeLogs) CreateLog(name string, own source) error {
	if err := f.change("create " + name + " " + own.Message); err != nil {
		return err
	}
	f.logs[name] = &logState{Name: name, MaxSize: defaultMaxSize, Sources: []source{own}}
	return nil
}
func (f *fakeLogs) SetSource(log string, s source, isNew bool) error {
	if err := f.change(fmt.Sprintf("source %s %v %s|%s|%s", s.Name, isNew, s.Category, s.Message, s.Parameter)); err != nil {
		return err
	}
	l := f.find(log)
	if i := index(l.Sources, s.Name); i >= 0 {
		for _, p := range [][2]*string{{&l.Sources[i].Category, &s.Category}, {&l.Sources[i].Message, &s.Message}, {&l.Sources[i].Parameter, &s.Parameter}} {
			if *p[1] != "" {
				*p[0] = *p[1]
			}
		}
	} else {
		l.Sources = append(l.Sources, s)
	}
	return nil
}
func (f *fakeLogs) RemoveSource(log, s string) error {
	if err := f.change("unsource " + s); err != nil {
		return err
	}
	l := f.find(log)
	l.Sources = slices.DeleteFunc(l.Sources, func(x source) bool { return x.Name == s })
	return nil
}
func (f *fakeLogs) DeleteLog(name string) error {
	if err := f.change("delete " + name); err != nil {
		return err
	}
	delete(f.logs, name)
	return nil
}
func (f *fakeLogs) SetMaxSize(log string, b uint32) error {
	if err := f.change(fmt.Sprintf("size %d", b)); err != nil {
		return err
	}
	f.find(log).MaxSize = b
	return nil
}
func (f *fakeLogs) SetRetention(log string, v uint32) error {
	if err := f.change(fmt.Sprintf("retention %d", v)); err != nil {
		return err
	}
	f.find(log).Retention = v
	return nil
}
func (f *fakeLogs) Clear(log string) error {
	if err := f.change("clear " + log); err != nil {
		return err
	}
	f.entries[log] = 0
	return nil
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

// output reads the value of an output variable from the logging commands.
func output(log, name string) string {
	for _, l := range strings.Split(log, "\n") {
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable="+name+";isOutput=true]"); ok {
			return v
		}
	}
	return "unset"
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		outputs   string // exists entries maximumSizeKb overflowAction retentionDays sources sourcesChanged, joined by |
	}{
		{"create", map[string]string{"name": "MinzoTestNew", "sources": "MinzoTestA,MinzoTestB", "messageFile": msg}, false,
			"create MinzoTestNew " + msg + "|source MinzoTestA true |" + msg + "||source MinzoTestB true |" + msg + "|",
			"true|0|512|OverwriteAsNeeded|0|MinzoTestNew,MinzoTestA,MinzoTestB|MinzoTestA,MinzoTestB"},
		{"create with limits", map[string]string{"name": "MinzoTestNew", "sources": "MinzoTestNew", "maximumSize": "16MB", "overflowAction": "OverwriteOlder", "retentionDays": "30"}, false,
			"create MinzoTestNew |size 16777216|retention 2592000",
			"true|0|16384|OverwriteOlder|30|MinzoTestNew|"},
		{"exists as wanted, any case", map[string]string{"name": "minzotestlog", "sources": "minzotestsrc", "messageFile": strings.ToUpper(msg), "maximumSize": "1024KB", "overflowAction": "OverwriteOlder"}, false, "",
			"true|3|1024|OverwriteOlder|7|MinzoTestLog,MinzoTestSrc|"},
		{"add a source", map[string]string{"name": "MinzoTestLog", "sources": "MinzoTestSrc, MinzoTestSrc2", "parameterFile": abs("p.dll")}, false,
			"source MinzoTestSrc false ||" + abs("p.dll") + "|source MinzoTestSrc2 true ||" + abs("p.dll"),
			"true|3|1024|OverwriteOlder|7|MinzoTestLog,MinzoTestSrc,MinzoTestSrc2|MinzoTestSrc,MinzoTestSrc2"},
		{"change the files", map[string]string{"name": "MinzoTestLog", "sources": "MinzoTestSrc", "categoryFile": abs("c.dll"), "messageFile": abs("m.dll")}, false,
			"source MinzoTestSrc false " + abs("c.dll") + "|" + abs("m.dll") + "|", "true|3|1024|OverwriteOlder|7|MinzoTestLog,MinzoTestSrc|MinzoTestSrc"},
		{"size", map[string]string{"name": "MinzoTestLog", "maximumSize": "1GB"}, false, "size 1073741824", "true|3|1048576|OverwriteOlder|7|MinzoTestLog,MinzoTestSrc|"},
		{"overflow as needed", map[string]string{"name": "MinzoTestLog", "overflowAction": "overwriteasneeded"}, false, "retention 0", "true|3|1024|OverwriteAsNeeded|0|MinzoTestLog,MinzoTestSrc|"},
		{"do not overwrite", map[string]string{"name": "MinzoTestLog", "overflowAction": "DoNotOverwrite"}, false, "retention 4294967295", "true|3|1024|DoNotOverwrite|0|MinzoTestLog,MinzoTestSrc|"},
		{"retention days", map[string]string{"name": "MinzoTestLog", "overflowAction": "OverwriteOlder", "retentionDays": "365"}, false, "retention 31536000", "true|3|1024|OverwriteOlder|365|MinzoTestLog,MinzoTestSrc|"},
		{"older from as needed takes 7 days", map[string]string{"name": "Application", "overflowAction": "OverwriteOlder"}, false, "retention 604800", "true|50|20480|OverwriteOlder|7|AppSrc|"},
		{"a source for a built-in log", map[string]string{"name": "Application", "sources": "MinzoTestAppSrc"}, false, "source MinzoTestAppSrc true ||", "true|50|20480|OverwriteAsNeeded|0|AppSrc,MinzoTestAppSrc|MinzoTestAppSrc"},
		{"clear", map[string]string{"name": "MinzoTestLog", "state": "clear"}, false, "clear MinzoTestLog", "true|0|1024|OverwriteOlder|7|MinzoTestLog,MinzoTestSrc|"},
		{"remove a source", map[string]string{"name": "MinzoTestLog", "state": "absent", "sources": "minzotestsrc,MinzoTestOther"}, false, "unsource MinzoTestSrc", "true|3|1024|OverwriteOlder|7|MinzoTestLog|MinzoTestSrc"},
		{"remove the log", map[string]string{"name": "MinzoTestLog", "state": "absent"}, false, "delete MinzoTestLog", "false|0|0||0||MinzoTestLog,MinzoTestSrc"},
		{"remove a missing log", map[string]string{"name": "MinzoTestNope", "state": "absent"}, false, "", "false|0|0||0||"},
		{"checkOnly create", map[string]string{"name": "MinzoTestNew", "sources": "MinzoTestA", "maximumSize": "128KB"}, true, "",
			"true|0|128|OverwriteAsNeeded|0|MinzoTestNew,MinzoTestA|MinzoTestA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (eventlogs, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			var got []string
			for _, o := range []string{"exists", "entries", "maximumSizeKb", "overflowAction", "retentionDays", "sources", "sourcesChanged"} {
				got = append(got, output(out.String(), o))
			}
			if g := strings.Join(got, "|"); g != tt.outputs {
				t.Errorf("outputs %q, want %q", g, tt.outputs)
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would create the event log MinzoTestNew") {
				t.Errorf("checkOnly log lacks the Would line:\n%s", out.String())
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, func() (eventlogs, error) { return f, nil }); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestClearEmpty(t *testing.T) {
	setInputs(t, map[string]string{"name": "MinzoTestLog", "state": "clear"})
	f := newFake()
	f.entries["MinzoTestLog"] = 0
	task.Out = &bytes.Buffer{}
	r := &task.Run{}
	if err := run(r, func() (eventlogs, error) { return f, nil }); err != nil || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v changed %v calls %v", err, r.Changed, f.calls)
	}
}

func TestChangeFails(t *testing.T) {
	setInputs(t, map[string]string{"name": "MinzoTestLog", "maximumSize": "64KB"})
	f := newFake()
	f.fail = errors.New("access is denied (this needs an agent running as administrator)")
	task.Out = &bytes.Buffer{}
	r := &task.Run{}
	if err := run(r, func() (eventlogs, error) { return f, nil }); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}

// TestServiceKeysRefused: Parameters (with the service's ServiceDll) and State sit beside the logs under
// the EventLog key, so Get finds them; no state may touch them.
func TestServiceKeysRefused(t *testing.T) {
	for _, name := range []string{"Parameters", "state"} {
		for _, in := range []map[string]string{{"state": "absent"}, {"state": "clear"}, {"sources": "MinzoTestX", "maximumSize": "1MB"}} {
			in["name"] = name
			setInputs(t, map[string]string{"state": "", "sources": "", "maximumSize": ""})
			setInputs(t, in)
			f := newFake()
			f.logs["Parameters"] = &logState{Name: "Parameters"}
			f.logs["State"] = &logState{Name: "State"}
			f.entries["Parameters"] = 1
			for _, checkOnly := range []bool{false, true} {
				task.Out = &bytes.Buffer{}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, func() (eventlogs, error) { return f, nil })
				if err == nil || !strings.Contains(err.Error(), "the input name") || r.Changed || len(f.calls) > 0 {
					t.Errorf("%v checkOnly %v: err %v changed %v calls %v", in, checkOnly, err, r.Changed, f.calls)
				}
			}
		}
	}
}

// TestSourcesOutputCapped: Application with thousands of sources must not set an output near the agent's limits.
func TestSourcesOutputCapped(t *testing.T) {
	setInputs(t, map[string]string{"name": "Application", "sources": "AppSrc"})
	f := newFake()
	for i := range 2000 {
		f.logs["Application"].Sources = append(f.logs["Application"].Sources, source{Name: fmt.Sprintf("Some-Vendor-Source-%04d", i)})
	}
	var out bytes.Buffer
	task.Out = &out
	if err := run(&task.Run{}, func() (eventlogs, error) { return f, nil }); err != nil {
		t.Fatal(err)
	}
	got := output(out.String(), "sources")
	if len(got) > maxListOutput || !strings.HasPrefix(got, "AppSrc,Some-Vendor-Source-0000,") || strings.HasSuffix(got, ",") {
		t.Errorf("sources output of %d bytes: %.80q...", len(got), got)
	}
	if !strings.Contains(out.String(), "holds only the first") {
		t.Errorf("no log line says the output is cut:\n%.500s", out.String())
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]uint32{"64KB": 65536, "64kb": 65536, "1 MB": 1 << 20, "3GB": 3 << 30, "4194240KB": 4194240 * 1024} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0KB", "32KB", "100KB", "4GB", "16", "16 TB", "-64KB", "9999999999GB", "1.5MB"} {
		if _, err := parseSize(in); err == nil {
			t.Errorf("parseSize(%q) passed", in)
		}
	}
}
