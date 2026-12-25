// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
)

// fake is the PowerShell program: it decodes the request from standard input as the wrapper does and
// answers with reply, or with an envelope of no change.
type fake struct {
	calls []string
	reqs  []request
	args  [][]string
	dirs  []string
	// tmpSeen tells whether the request's tmpdir existed while the script ran.
	tmpSeen bool
	reply   func(marker string, req request) (stdout, stderr string, code int)
}

func (f *fake) Run(exe string, args []string, dir string, stdin []byte) ([]byte, []byte, int, error) {
	f.calls = append(f.calls, "run "+exe)
	f.args = append(f.args, args)
	f.dirs = append(f.dirs, dir)
	body, err := base64.StdEncoding.DecodeString(string(stdin))
	if err != nil {
		return nil, nil, -1, err
	}
	var req request
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		return nil, nil, -1, err
	}
	f.reqs = append(f.reqs, req)
	if fi, err := os.Stat(req.Tmpdir); err == nil && fi.IsDir() {
		f.tmpSeen = true
	}
	if f.reply == nil {
		return []byte(line(req.Marker, envelope{Result: "{}", Output: "[]"})), nil, 0, nil
	}
	out, errOut, code := f.reply(req.Marker, req)
	return []byte(out), []byte(errOut), code, nil
}

func line(marker string, e envelope) string {
	b, _ := json.Marshal(e)
	return marker + ":" + string(b) + "\r\n"
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"script", "path", "parameters", "sensitiveParameters", "arguments", "executable", "chdir",
		"creates", "removes", "errorAction", "depth", "diff", "checkOnly"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
	t.Setenv("MZ_TEMP", t.TempDir())
	t.Setenv("MZ_VAR_SYSTEM_DEBUG", in["debug"])
}

func runWith(t *testing.T, in map[string]string, checkOnly bool, f *fake) (*task.Run, string, error) {
	t.Helper()
	setInputs(t, in)
	var log bytes.Buffer
	task.Out = &log
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, f)
	return r, log.String(), err
}

func outputs(log string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(log, "\n") {
		if rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable="); ok {
			name, val, _ := strings.Cut(rest, ";isOutput=true]")
			out[name] = strings.NewReplacer("%0A", "\n", "%0D", "\r", "%3B", ";", "%5D", "]", "%25", "%").Replace(val)
		}
	}
	return out
}

func TestWrapperIsConstantAndFits(t *testing.T) {
	enc := encodeCommand(wrapper)
	if len(enc) > maxCommand {
		t.Fatalf("encoded wrapper is %d characters, over %d", len(enc), maxCommand)
	}
	b, _ := base64.StdEncoding.DecodeString(enc)
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	if string(utf16.Decode(u)) != wrapper {
		t.Fatal("the encoded wrapper does not decode back to the wrapper")
	}
	// The wrapper reads everything from the request and never from the environment or a format verb.
	for _, bad := range []string{"$env:", "%s", "%v", "Invoke-Expression", "iex "} {
		if strings.Contains(wrapper, bad) {
			t.Errorf("the wrapper holds %q", bad)
		}
	}
	for _, want := range []string{"@($input)", "FromBase64String", "ConvertFrom-Json", "CreateRunspace()", "SetVariable('mz', $mz)",
		"SetVariable('ErrorActionPreference', [string]$mzReq.errorAction)", "SetVariable('WhatIfPreference', $true)",
		"AddScript([string]$mzReq.script).AddParameters($mzParams)", "-Depth $mzDepth", "ConvertTo-SecureString",
		"PSCredential", "$mzReq.marker + ':'", "Changed = $true", "Result = @{}", "Tmpdir = [string]$mzReq.tmpdir",
		"Set-Location').AddParameter('LiteralPath'"} {
		if !strings.Contains(wrapper, want) {
			t.Errorf("the wrapper lacks %q", want)
		}
	}
	// Every name the Go side decodes is one the wrapper writes.
	for _, k := range []string{"changed", "failed", "result", "output", "error", "warning", "verbose", "debug", "information", "fatal", "'diff' + $k"} {
		if !strings.Contains(wrapper, k) {
			t.Errorf("the wrapper does not write %s", k)
		}
	}
	// Each request field the wrapper reads is one Go sends.
	sent, _ := json.Marshal(request{})
	for _, k := range []string{"marker", "script", "parameters", "sensitive", "errorAction", "depth", "checkMode", "diffMode", "verbose", "tmpdir"} {
		if !strings.Contains(wrapper, "$mzReq."+k) || !strings.Contains(string(sent), `"`+k+`"`) {
			t.Errorf("request field %s is not both sent and read", k)
		}
	}
	for _, k := range []string{"name", "value", "credential", "username"} {
		if !strings.Contains(wrapper, "$s."+k) {
			t.Errorf("the wrapper does not read the secret field %s", k)
		}
	}
	if strings.Contains(wrapper, "\r") || strings.Contains(wrapper, "\t") {
		t.Error("the wrapper holds a carriage return or a tab")
	}
}

func TestRunPassesRequest(t *testing.T) {
	dir := t.TempDir()
	f := &fake{}
	r, log, err := runWith(t, map[string]string{
		"script":              "param($Name, $Count)\nWrite-Output $Name",
		"parameters":          `{"Name": "web", "Count": 12345678901234567, "List": [1, "a"], "Obj": {"k": true}}`,
		"sensitiveParameters": "Token=s3cr;et]x\nCred:credential=DOM\\svc:p:w d",
		"arguments":           "-Sta\n\n-Version\n5.1",
		"executable":          "powershell", // -Version is a Windows PowerShell 5.1 switch
		"chdir":               dir,
		"errorAction":         "stop",
		"depth":               "5",
		"diff":                "true",
		"debug":               "true",
	}, false, f)
	if err != nil {
		t.Fatal(err)
	}
	if r.Changed || len(f.reqs) != 1 {
		t.Fatalf("changed %v, reqs %d", r.Changed, len(f.reqs))
	}
	q := f.reqs[0]
	if q.Script != "param($Name, $Count)\nWrite-Output $Name" || q.ErrorAction != "Stop" || q.Depth != 5 || !q.DiffMode || !q.Verbose || q.CheckMode {
		t.Errorf("request %+v", q)
	}
	if got, _ := json.Marshal(q.Parameters); string(got) != `{"Count":12345678901234567,"List":[1,"a"],"Name":"web","Obj":{"k":true}}` {
		t.Errorf("parameters %s", got)
	}
	want := []secret{{Name: "Token", Value: "s3cr;et]x"}, {Name: "Cred", Value: "p:w d", Credential: true, Username: `DOM\svc`}}
	if !reflect.DeepEqual(q.Sensitive, want) {
		t.Errorf("secrets %+v", q.Sensitive)
	}
	args := f.args[0]
	if f.calls[0] != "run powershell.exe" || f.dirs[0] != dir || !reflect.DeepEqual(args[:9],
		[]string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Sta", "-Version", "5.1", "-EncodedCommand"}) ||
		len(args) != 10 || args[9] != encodeCommand(wrapper) {
		t.Errorf("calls %q dir %q args %q", f.calls, f.dirs, args[:9])
	}
	if !f.tmpSeen {
		t.Error("the script's temporary folder did not exist while it ran")
	}
	if _, err := os.Stat(q.Tmpdir); !os.IsNotExist(err) {
		t.Errorf("the temporary folder %s was not removed", q.Tmpdir)
	}
	// Secrets are masked first and appear nowhere else: not in the log, nor on the command line.
	var rest []string
	for _, l := range strings.Split(log, "\n") {
		if !strings.HasPrefix(l, "##mz[task.setsecret]") {
			rest = append(rest, l)
		}
	}
	for _, s := range []string{"s3cr;et]x", "p:w d"} {
		esc := task.Escape(s)
		if !strings.Contains(log, "##mz[task.setsecret]"+esc+"\n") || strings.Contains(strings.Join(rest, "\n"), s) || strings.Contains(strings.Join(rest, "\n"), esc) {
			t.Errorf("secret %q in the log: %q", s, log)
		}
		if strings.Contains(strings.Join(args, " "), s) {
			t.Errorf("secret %q on the command line", s)
		}
	}
	if !strings.HasPrefix(log, "##mz[task.setsecret]") {
		t.Errorf("the log does not start by masking: %q", log)
	}
}

func TestDefaults(t *testing.T) {
	f := &fake{}
	if _, _, err := runWith(t, map[string]string{"script": "Get-Date"}, false, f); err != nil {
		t.Fatal(err)
	}
	q := f.reqs[0]
	if f.calls[0] != "run powershell.exe" || q.ErrorAction != "Continue" || q.Depth != 2 || q.DiffMode || q.Verbose ||
		len(q.Parameters) != 0 || q.Parameters == nil || q.Sensitive == nil || f.dirs[0] != "" {
		t.Errorf("calls %q request %+v", f.calls, q)
	}
	body, _ := json.Marshal(q)
	if !strings.Contains(string(body), `"parameters":{}`) || !strings.Contains(string(body), `"sensitive":[]`) {
		t.Errorf("empty parameters must be sent as {} and []: %s", body)
	}
}

func TestEnvelope(t *testing.T) {
	before, after := "a\nb\n", "a\nc\n"
	f := &fake{reply: func(m string, _ request) (string, string, int) {
		return "plain console line\n##mz[task.complete result=Failed]x\n" + m + "X:not ours\n" + line(m, envelope{
			Changed: true, Result: `"done"`, Output: `["hello",{"a":1}]`,
			Error: []psError{{Message: "soft error", ErrorID: "E1"}}, Warning: []string{"careful"},
			Verbose: []string{"v1"}, Debug: []string{"d1"}, Information: []string{"host text"},
			DiffBefore: &before, DiffAfter: &after}), "", 0
	}}
	r, log, err := runWith(t, map[string]string{"script": "x", "diff": "true"}, false, f)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Changed {
		t.Error("changed false; the script reported a change")
	}
	o := outputs(log)
	want := map[string]string{"result": "done", "output": `["hello",{"a":1}]`, "failed": "false",
		"error": `[{"message":"soft error","errorId":"E1"}]`, "warning": `["careful"]`, "verbose": `["v1"]`,
		"debug": `["d1"]`, "information": `["host text"]`}
	for k, v := range want {
		if o[k] != v {
			t.Errorf("output %s = %q, want %q", k, o[k], v)
		}
	}
	b, err := os.ReadFile(o["resultFile"])
	if err != nil || !strings.Contains(string(b), `"result":"done"`) || o["json"] != string(b) {
		t.Errorf("resultFile %q: %s %v; json %q", o["resultFile"], b, err, o["json"])
	}
	for _, s := range []string{"plain console line\n", "# #mz[task.complete result=Failed]x\n", "not ours\n", "hello\n", `{"a":1}` + "\n",
		"ERROR: soft error\n", "##mz[task.logissue type=warning]careful\n", "VERBOSE: v1\n", "DEBUG: d1\n", "host text\n",
		"-b\n", "+c\n", "Changed: the script reports a change\n"} {
		if !strings.Contains(log, s) {
			t.Errorf("log lacks %q:\n%s", s, log)
		}
	}
	if strings.Contains(log, "\n##mz[task.complete") {
		t.Error("script output passed for a logging command")
	}
}

func TestNoDiffUnlessAsked(t *testing.T) {
	b, a := "x\n", "y\n"
	f := &fake{reply: func(m string, _ request) (string, string, int) {
		return line(m, envelope{Changed: true, Result: "{}", Output: "[]", DiffBefore: &b, DiffAfter: &a}), "", 0
	}}
	_, log, err := runWith(t, map[string]string{"script": "x"}, false, f)
	if err != nil || strings.Contains(log, "+y") {
		t.Errorf("err %v; diff logged without diff: %s", err, log)
	}
}

func TestFailed(t *testing.T) {
	cases := []struct {
		name string
		env  envelope
		want string
	}{
		{"terminating error", envelope{Changed: true, Failed: true, Result: "{}", Output: "[]", Error: []psError{{Message: "first"}, {Message: "boom"}}}, "the script failed: boom"},
		{"mz.Failed", envelope{Changed: false, Failed: true, Result: `{"why":"x"}`, Output: "[]"}, "the script set $mz.Failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{reply: func(m string, _ request) (string, string, int) { return line(m, c.env), "", 0 }}
			r, log, err := runWith(t, map[string]string{"script": "x"}, false, f)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if r.Changed != c.env.Changed {
				t.Errorf("changed %v, want %v", r.Changed, c.env.Changed)
			}
			// Outputs are set before the step fails, so a later step can read them.
			if o := outputs(log); o["failed"] != "true" || o["result"] != plain(raw(c.env.Result)) || o["resultFile"] == "" {
				t.Errorf("outputs %v", o)
			}
		})
	}
}

func TestNoResult(t *testing.T) {
	clixml := "#< CLIXML\r\n<Objs Version=\"1.1.0.1\"><S S=\"Error\">Bad thing_x000D__x000A_</S><S S=\"Error\">happened_x000D__x000A_</S></Objs>"
	cases := []struct {
		name, stdout, stderr string
		code                 int
		want                 string
	}{
		{"clixml stderr", "", clixml, 1, "powershell.exe ended without a result: Bad thing happened"},
		{"nothing", "", "", 3, "powershell.exe ended without a result (exit code 3)"},
		{"broken json", "MARK:{nope", "", 0, "read the result of the PowerShell script"},
		{"fatal", "MARK:" + `{"fatal":"Cannot convert"}`, "", 0, "the PowerShell wrapper failed: Cannot convert"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{reply: func(m string, _ request) (string, string, int) {
				return strings.ReplaceAll(c.stdout, "MARK", m), c.stderr, c.code
			}}
			r, _, err := runWith(t, map[string]string{"script": "x"}, false, f)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err %v, want %q", err, c.want)
			}
			if !r.Changed {
				t.Error("a script that may have run must count as changed")
			}
		})
	}
}

func TestCheckOnly(t *testing.T) {
	f := &fake{}
	r, log, err := runWith(t, map[string]string{"script": "Remove-Item C:\\x"}, true, f)
	if err != nil || len(f.calls) != 0 || !r.Changed || !strings.Contains(log, "Would run the inline script with powershell.exe (checkOnly)") {
		t.Errorf("unmarked script: err %v calls %q changed %v log %q", err, f.calls, r.Changed, log)
	}
	for _, changed := range []bool{true, false} {
		f = &fake{reply: func(m string, req request) (string, string, int) {
			return line(m, envelope{Changed: changed, Result: "{}", Output: "[]"}), "", 0
		}}
		r, log, err = runWith(t, map[string]string{"script": "  #MZ:CheckMode  \nif (-not $mz.CheckMode) { x }"}, true, f)
		if err != nil || len(f.reqs) != 1 || !f.reqs[0].CheckMode || r.Changed != changed {
			t.Errorf("marked script: err %v reqs %+v changed %v", err, f.reqs, r.Changed)
		}
		if changed != strings.Contains(log, "Would change: the script reports a change (checkOnly)") {
			t.Errorf("changed %v, log %q", changed, log)
		}
	}
}

func TestGates(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "done.txt"), nil, 0o644)
	cases := []struct {
		name string
		in   map[string]string
		runs bool
	}{
		{"creates matches", map[string]string{"creates": filepath.Join(dir, "done.txt")}, false},
		{"creates relative to chdir", map[string]string{"chdir": dir, "creates": "*.txt"}, false},
		{"creates no match", map[string]string{"creates": filepath.Join(dir, "missing")}, true},
		{"removes no match", map[string]string{"removes": filepath.Join(dir, "missing*")}, false},
		{"removes matches", map[string]string{"chdir": dir, "removes": "done.txt"}, true},
	}
	for _, c := range cases {
		for _, co := range []bool{false, true} {
			c.in["script"] = "#mz:checkmode\nx"
			f := &fake{reply: func(m string, _ request) (string, string, int) {
				return line(m, envelope{Changed: true, Result: "{}", Output: "[]"}), "", 0
			}}
			r, _, err := runWith(t, c.in, co, f)
			if err != nil || (len(f.calls) == 1) != c.runs || r.Changed != c.runs {
				t.Errorf("%s checkOnly %v: err %v calls %q changed %v", c.name, co, err, f.calls, r.Changed)
			}
		}
	}
}

func TestScriptFile(t *testing.T) {
	dir := t.TempDir()
	utf16le := []byte{0xff, 0xfe}
	for _, c := range utf16.Encode([]rune("Write-Output 'ü'\r\n")) {
		utf16le = binary.LittleEndian.AppendUint16(utf16le, c)
	}
	files := map[string][]byte{"a.ps1": []byte("\ufeffWrite-Output 1\n"), "b.ps1": utf16le, "c.ps1": []byte("Write-Output 2")}
	for n, b := range files {
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) })
	os.Chdir(dir)
	for path, want := range map[string]string{filepath.Join(dir, "a.ps1"): "Write-Output 1", "b.ps1": "Write-Output 'ü'", "./c.ps1": "Write-Output 2"} {
		f := &fake{}
		if _, log, err := runWith(t, map[string]string{"path": path}, false, f); err != nil || f.reqs[0].Script != want || !strings.Contains(log, dir) {
			t.Errorf("path %s: err %v reqs %+v", path, err, f.reqs)
		}
	}
}

func TestParameters(t *testing.T) {
	cases := map[string]string{
		"":                               `{}`,
		"Name: web\nPort: 80\n\n# note":  `{"Name":"web","Port":80}`,
		"A: true\nB: FALSE\nC: ~\nD:":    `{"A":true,"B":false,"C":null,"D":null}`,
		"A: '007'\nB: \"x\\ty\"\nC: 007": `{"A":"007","B":"x\ty","C":7}`,
		"A: 1.50\nB: +3\nC: -2e3":        `{"A":1.5,"B":3,"C":-2000}`,
		"A: it''s\nB: 'it''s'":           `{"A":"it''s","B":"it's"}`,
		"Url: http://x:8080/a":           `{"Url":"http://x:8080/a"}`,
		"Big: 99999999999999999999":      `{"Big":"99999999999999999999"}`,
		"A: $(echo INJECTED)":            `{"A":"$(echo INJECTED)"}`,
		` {"a": [1, {"b": null}]} `:      `{"a":[1,{"b":null}]}`,
	}
	for in, want := range cases {
		p, err := parseParameters(strings.TrimSpace(in))
		got, _ := json.Marshal(p)
		if err != nil || string(got) != want {
			t.Errorf("%q: %s %v, want %s", in, got, err, want)
		}
	}
}

func TestHostArguments(t *testing.T) {
	// Every line here is refused for both hosts: the task's own switches, short names and prefixes, bare values.
	for _, a := range []string{"-c", "-Command", "/command", "-e", "-ec", "-EncodedCommand", "-f", "-File", "--file", "-NoExit",
		"-nop", "-NonI", "-ex", "-ExecutionPolicy:Bypass", "-", "/", "-InputFormat", "-o", "-cwa", "-ep", "-ea", "-if", "-of", "-i",
		"-CommandWithArgs", "-config", "-St", "--Sta", "-/Sta", "-Sta:x", "-Mta:", "5.1", "Hidden", "Write-Output INJECTED",
		"-Version 5.1", "-WindowStyle", "-WindowStyle:", "-Sta Write-Output"} {
		for _, exe := range []string{"powershell", "pwsh"} {
			if err := checkHostArgs(exe, []string{a}); err == nil || !strings.Contains(err.Error(), "the input arguments") {
				t.Errorf("%s %q: err %v, want one naming the input arguments", exe, a, err)
			}
		}
	}
	for _, tt := range []struct {
		exe  string
		args []string
		want string // empty: allowed
	}{
		{"powershell", []string{"-Sta", "-Version", "5.1"}, ""},
		{"powershell", []string{"/sta", "-MTA", "-version:5.1", "/WindowStyle:Hidden", "-PSConsoleFile", `C:\x.psc1`, "-ConfigurationName", "x"}, ""},
		{"pwsh", []string{"-Login", "-SettingsFile", `C:\s.json`, "-WorkingDirectory:C:\\w", "-CustomPipeName", "p", "-ConfigurationFile", `C:\c.pssc`}, ""},
		{"pwsh", []string{"-Sta", "-WindowStyle", "Hidden", "-ConfigurationName:x"}, ""},
		{"powershell", []string{"-Version", "-Sta"}, "-Version with no value"},
		{"powershell", []string{"-Sta", "5.1"}, `"5.1", a value that follows no switch`},
		{"powershell", []string{"-Version", "5.1", "Write-Output INJECTED"}, "a value that follows no switch"},
		{"powershell", []string{"-Login"}, "-Login, which only PowerShell 7 (pwsh) takes, and the input executable is powershell"},
		{"powershell", []string{"-WorkingDirectory", `C:\w`}, "only PowerShell 7"},
		{"pwsh", []string{"-Version", "5.1"}, "-Version, which only Windows PowerShell 5.1 (powershell) takes, and the input executable is pwsh"},
		{"pwsh", []string{"-PSConsoleFile:x.psc1"}, "only Windows PowerShell 5.1"},
	} {
		err := checkHostArgs(tt.exe, tt.args)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s %q: err %v, want %q", tt.exe, tt.args, err, tt.want)
		}
	}
}

func TestOutputTooBig(t *testing.T) {
	big := `"` + strings.Repeat("x", maxOutputs/2+1) + `"`
	f := &fake{reply: func(m string, _ request) (string, string, int) {
		return line(m, envelope{Changed: true, Result: big, Output: "[" + big + "]"}), "", 0
	}}
	_, log, err := runWith(t, map[string]string{"script": "x"}, false, f)
	o := outputs(log)
	// result fits alone; output does not fit next to it; the small streams still do.
	if err != nil || o["result"] == "" || o["output"] != "" || o["resultFile"] == "" || o["warning"] != "[]" ||
		!strings.Contains(log, "The output output is left out, as result, output and the streams may take 8 KiB in all") {
		t.Errorf("err %v outputs %v", err, o)
	}
}
