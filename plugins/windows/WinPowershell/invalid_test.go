// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails before PowerShell starts. Run is the only call the fake records.
func TestInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	os.WriteFile(file, []byte("x"), 0o644)
	empty := filepath.Join(dir, "empty.ps1")
	os.WriteFile(empty, []byte(" \r\n"), 0o644)
	s := func(k, v string) map[string]string { return map[string]string{"script": "Write-Output 1", k: v} }
	cases := []checktest.Case{
		{"no script or path", map[string]string{}, "the input script or path is required"},
		{"script spaces", map[string]string{"script": "   "}, "the input script or path is required"},
		{"script newlines only", map[string]string{"script": "\n\r\n"}, "the input script or path is required"},
		{"script and path", map[string]string{"script": "x", "path": file}, "both set"},
		{"path missing file", map[string]string{"path": filepath.Join(dir, "nope.ps1")}, "the input path"},
		{"path a folder", map[string]string{"path": dir}, "the input path"},
		{"path empty file", map[string]string{"path": empty}, "the input path"},
		{"path dotdot", map[string]string{"path": "../x.ps1"}, "the input path"},
		{"path dotdot inside", map[string]string{"path": "a/../../x.ps1"}, "the input path"},
		{"path absolute dotdot", map[string]string{"path": dir + "/../x.ps1"}, "the input path"},
		{"path newline", map[string]string{"path": "a.ps1\nb.ps1"}, "the input path"},
		{"path device", map[string]string{"path": dir + "/NUL"}, "the input path"},
		{"path reserved char", map[string]string{"path": dir + "/a|b.ps1"}, "the input path"},
		{"parameters bad json", s("parameters", `{"a": }`), "the input parameters"},
		{"parameters json trailing", s("parameters", `{"a": 1} {"b": 2}`), "the input parameters"},
		{"parameters json array", s("parameters", `[1, 2]`), "the input parameters"},
		{"parameters no colon", s("parameters", "Name web"), "the input parameters"},
		{"parameters bad name", s("parameters", "-Name: web"), "the input parameters"},
		{"parameters name with space", s("parameters", "Na me: web"), "the input parameters"},
		{"parameters name digit", s("parameters", "1a: web"), "the input parameters"},
		{"parameters injection name", s("parameters", `{"x;echo INJECTED": 1}`), "the input parameters"},
		{"parameters name with $", s("parameters", `{"$(echo INJECTED)": 1}`), "the input parameters"},
		{"parameters empty name", s("parameters", `{"": 1}`), "the input parameters"},
		{"parameters twice", s("parameters", "A: 1\nA: 2"), "the input parameters"},
		{"parameters case twice", s("parameters", `{"a": 1, "A": 2}`), "the input parameters"},
		{"parameters list yaml", s("parameters", "A: [1, 2]"), "the input parameters"},
		{"parameters open quote", s("parameters", `A: "x`), "the input parameters"},
		{"parameters open single quote", s("parameters", "A: 'x"), "the input parameters"},
		{"secret no equals", s("sensitiveParameters", "Token"), "the input sensitiveParameters"},
		{"secret empty value", s("sensitiveParameters", "Token="), "the input sensitiveParameters"},
		{"secret bad name", s("sensitiveParameters", "-Token=x"), "the input sensitiveParameters"},
		{"secret injection name", s("sensitiveParameters", "x;echo INJECTED=x"), "the input sensitiveParameters"},
		{"secret unknown type", s("sensitiveParameters", "Token:int=5"), "the input sensitiveParameters"},
		{"secret credential no colon", s("sensitiveParameters", "C:credential=user"), "the input sensitiveParameters"},
		{"secret credential no user", s("sensitiveParameters", "C:credential=:pw"), "the input sensitiveParameters"},
		{"secret credential no password", s("sensitiveParameters", "C:credential=user:"), "the input sensitiveParameters"},
		{"secret twice", s("sensitiveParameters", "A=1\na=2"), "the input sensitiveParameters"},
		{"secret also a parameter", map[string]string{"script": "x", "parameters": "Token: 1", "sensitiveParameters": "token=2"}, "the input sensitiveParameters"},
		{"arguments -Command", s("arguments", "-Command"), "the input arguments"},
		{"arguments -c", s("arguments", "-c\nWrite-Output INJECTED"), "the input arguments"},
		{"arguments -EncodedCommand", s("arguments", "-ec"), "the input arguments"},
		{"arguments -File", s("arguments", "/File"), "the input arguments"},
		{"arguments -NoExit", s("arguments", "-NoExit"), "the input arguments"},
		{"arguments -ExecutionPolicy", s("arguments", "-ExecutionPolicy:Restricted"), "the input arguments"},
		{"arguments lone dash", s("arguments", "-"), "the input arguments"},
		{"arguments output format", s("arguments", "-OutputFormat\nXml"), "the input arguments"},
		{"arguments bare command", s("arguments", "Write-Output INJECTED"), "the input arguments"},
		{"arguments value after a plain switch", s("arguments", "-Sta\nWrite-Output INJECTED"), "the input arguments"},
		{"arguments value missing at the end", s("arguments", "-Sta\n-WindowStyle"), "the input arguments"},
		{"arguments value missing before a switch", s("arguments", "-Version\n-Sta"), "the input arguments"},
		{"arguments prefix", s("arguments", "-St"), "the input arguments"},
		{"arguments double dash", s("arguments", "--Sta"), "the input arguments"},
		{"arguments value on a plain switch", s("arguments", "-Sta:Write-Output"), "the input arguments"},
		{"arguments pwsh only", s("arguments", "-WorkingDirectory\nC:\\w"), "the input arguments"},
		{"arguments 5.1 only on pwsh", map[string]string{"script": "x", "executable": "pwsh", "arguments": "-Version\n5.1"}, "the input arguments"},
		{"executable unknown", s("executable", "cmd"), "the input executable"},
		{"executable path", s("executable", `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`), "the input executable"},
		{"executable injection", s("executable", "pwsh;echo INJECTED"), "the input executable"},
		{"chdir relative", s("chdir", "work"), "the input chdir"},
		{"chdir dotdot", s("chdir", dir+"/.."), "the input chdir"},
		{"chdir missing", s("chdir", filepath.Join(dir, "missing")), "the input chdir"},
		{"chdir a file", s("chdir", file), "the input chdir"},
		{"chdir newline", s("chdir", dir+"\n"+dir), "the input chdir"},
		{"chdir injection", s("chdir", "$(echo INJECTED)"), "the input chdir"},
		{"creates newline", s("creates", "a\nb"), "the input creates"},
		{"creates bad pattern", s("creates", dir+"/[a"), "the input creates"},
		{"removes bad pattern", s("removes", dir+"/a[\\"), "the input removes"},
		{"errorAction unknown", s("errorAction", "ignore"), "the input errorAction"},
		{"errorAction camel case", s("errorAction", "silentlyContinue"), "the input errorAction"},
		{"depth word", s("depth", "abc"), "the input depth"},
		{"depth negative", s("depth", "-1"), "the input depth"},
		{"depth zero", s("depth", "0"), "the input depth"},
		{"depth too big", s("depth", "101"), "the input depth"},
		{"depth huge", s("depth", "99999999999999999999999"), "the input depth"},
		{"depth fraction", s("depth", "1.5"), "the input depth"},
		{"diff yes", s("diff", "yes"), "the input diff"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		t.Setenv("MZ_TEMP", t.TempDir())
		f := &fake{}
		err := run(r, f)
		return f.calls, err
	})
}

// TestSecretNeverInError: a bad secret line fails without its value in the error or the log, other than
// in the line that masks it.
func TestSecretNeverInError(t *testing.T) {
	for _, line := range []string{"Tok en=hunter2pw", "C:credential=hunter2pw", "C:credential=:hunter2pw", "hunter2pw", "C:bad=hunter2pw", "A=hunter2pw\na=hunter2pw"} {
		setInputs(t, map[string]string{"script": "x", "sensitiveParameters": line})
		var log bytes.Buffer
		task.Out = &log
		err := run(&task.Run{}, &fake{})
		if err == nil || strings.Contains(err.Error(), "hunter2pw") {
			t.Errorf("%q: err %v", line, err)
		}
		for _, l := range strings.Split(log.String(), "\n") {
			if strings.Contains(l, "hunter2pw") && !strings.HasPrefix(l, "##mz[task.setsecret]") {
				t.Errorf("%q: the value is in the log line %q", line, l)
			}
		}
	}
}

// TestPayloadsStayData: values that would be dangerous in a script text reach the script only as data.
func TestPayloadsStayData(t *testing.T) {
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "'; Write-Output INJECTED; '", "\"x\"") {
		f := &fake{}
		in := map[string]string{"script": "param($A)", "parameters": `{"A": ` + jsonString(p) + `}`, "sensitiveParameters": "S=" + p}
		if _, _, err := runWith(t, in, false, f); err != nil || len(f.reqs) != 1 || f.reqs[0].Parameters["A"] != p || f.reqs[0].Sensitive[0].Value != p {
			t.Errorf("payload %q: err %v reqs %+v", p, err, f.reqs)
			continue
		}
		for _, a := range f.args[0] {
			if strings.Contains(a, "INJECTED") {
				t.Errorf("payload %q reached the command line", p)
			}
		}
	}
}

func jsonString(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteString(`\` + string(r))
		default:
			b.WriteRune(r)
		}
	}
	return `"` + b.String() + `"`
}

func FuzzInputs(f *testing.F) {
	f.Add("Write-Output 1", "", `{"Name": "web"}`, "Token=abc", "-Sta", "powershell", "", "", "continue", "2", "false", "false")
	f.Add("#mz:checkmode\n$mz.Changed = $false", "", "Name: web\nPort: 80", "C:credential=DOM\\u:p", "", "pwsh", "", "", "stop", "100", "true", "true")
	f.Add("x;echo INJECTED", "../x.ps1", "{bad", "Token", "-Command", "cmd", "work", "[a", "ignore", "-1", "yes", "maybe")
	f.Add("", "a\nb", "A: [1]", "C:credential=:p", "-", "pwsh;x", "$(echo INJECTED)", "a\nb", "silently_continue", "abc", "1", "")
	f.Add("x`", "NUL", "-A: 1", "A=1\na=2", "-ec", "", "/", "", "", "101", "", "TRUE")
	f.Add("x", "", "A: 1\x00", "S=a\x00b", "", "", "", "", "", "", "", "")
	f.Fuzz(func(t *testing.T, script, path, params, secrets, args, exe, chdir, creates, errorAction, depth, diff, checkOnly string) {
		in := map[string]string{"script": script, "path": path, "parameters": params, "sensitiveParameters": secrets,
			"arguments": args, "executable": exe, "chdir": chdir, "creates": creates, "errorAction": errorAction,
			"depth": depth, "diff": diff, "checkOnly": checkOnly}
		for k, v := range in {
			if strings.ContainsRune(v, 0) && os.Setenv("INPUT_"+task.EnvName(k), v) != nil {
				t.Skip("this OS refuses a NUL in the environment")
			}
		}
		setInputs(t, in)
		task.Out = &bytes.Buffer{}
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails the step before run
		}
		r := &task.Run{CheckOnly: co}
		fk := &fake{}
		// The fake answers with no change, so every error is an input error and must come before any run.
		if err := run(r, fk); err != nil {
			if len(fk.calls) != 0 || r.Changed {
				t.Errorf("calls %q changed %v after the error %v", fk.calls, r.Changed, err)
			}
			return
		}
		if co && len(fk.calls) != 0 && !supportsCheckMode(strings.TrimSpace(script)) {
			t.Errorf("checkOnly ran a script without the check mode marker: %q", fk.calls)
		}
		for _, req := range fk.reqs {
			if req.CheckMode != co {
				t.Errorf("checkMode %v in a run with checkOnly %v", req.CheckMode, co)
			}
		}
	})
}
