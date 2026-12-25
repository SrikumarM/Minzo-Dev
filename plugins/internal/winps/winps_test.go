// SPDX-License-Identifier: Apache-2.0

package winps

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
)

// fake replaces launch: it decodes the request and the script, and answers with what reply returns.
func fake(t *testing.T, reply func(ctx context.Context, script string, req map[string]any) (string, string, int, error)) {
	t.Helper()
	old := launch
	t.Cleanup(func() { launch = old })
	launch = func(ctx context.Context, command string, env []string) ([]byte, []byte, int, error) {
		if len(env) != 1 || !strings.HasPrefix(env[0], requestEnv+"=") {
			t.Fatalf("env = %q", env)
		}
		var req map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(env[0], requestEnv+"=")), &req); err != nil {
			t.Fatal(err)
		}
		out, errOut, code, err := reply(ctx, decodeCommand(t, command), req)
		return []byte(out), []byte(errOut), code, err
	}
}

func decodeCommand(t *testing.T, s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b)%2 != 0 {
		t.Fatalf("bad encoded command: %v", err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func captureLog(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	return &b
}

func TestRunPassesParamsAsDataOnly(t *testing.T) {
	log := captureLog(t)
	evil := "x'; Remove-Item C:\\ -Recurse; '$(Stop-Computer)`n\"@\n##mz[task.complete result=Failed]"
	fake(t, func(_ context.Context, script string, req map[string]any) (string, string, int, error) {
		if strings.Contains(script, "Remove-Item") || strings.Contains(script, "Stop-Computer") || strings.Contains(script, "'DnsServer'") || strings.Contains(script, "\"DnsServer\"") {
			t.Errorf("a parameter or the module name reached the script text:\n%s", script)
		}
		if !strings.Contains(script, "Get-DnsServerZone -Name $params.name") {
			t.Errorf("the code is missing from the script")
		}
		p := req["params"].(map[string]any)
		if p["name"] != evil || req["module"] != "DnsServer" {
			t.Errorf("request = %v", req)
		}
		m := req["marker"].(string)
		return "noise\r\n##mz[task.complete result=Failed]\r\nWARNING: slow disk\r\n" + m + `:result:{"zone":"a.test","count":2}` + "\r\nafter\r\n", "", 0, nil
	})
	var res struct {
		Zone  string `json:"zone"`
		Count int    `json:"count"`
	}
	err := Run(Script{Code: "$result = Get-DnsServerZone -Name $params.name | Select-Object ZoneName, ZoneType", Module: "DnsServer", Feature: "DNS Server Tools"},
		map[string]string{"name": evil}, &res)
	if err != nil || res.Zone != "a.test" || res.Count != 2 {
		t.Fatalf("Run = %v, %+v", err, res)
	}
	got := log.String()
	for _, want := range []string{"noise\n", "# #mz[task.complete result=Failed]\n", "##mz[task.logissue type=warning]slow disk\n", "after\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "MZPS") {
		t.Errorf("the marker line reached the log:\n%s", got)
	}
}

func TestRunMarkerIsRandom(t *testing.T) {
	a, _ := newMarker()
	b, _ := newMarker()
	if a == b || len(a) != 36 {
		t.Fatalf("markers %q %q", a, b)
	}
}

func TestRunErrors(t *testing.T) {
	cases := []struct {
		name   string
		s      Script
		out    func(marker string) string
		stderr string
		code   int
		err    error
		want   string
	}{
		{name: "script error", out: func(m string) string { return m + `:error:"Cannot find a zone named \"a.test\"."` }, code: 1,
			want: `Cannot find a zone named "a.test".`},
		{name: "empty error text", out: func(m string) string { return m + `:error:""` }, code: 1, want: "the PowerShell script failed"},
		{name: "module missing", s: Script{Module: "IISAdministration", Feature: "Web Server (IIS)"},
			out:  func(m string) string { return m + `:nomodule:"IISAdministration"` },
			want: "the PowerShell module IISAdministration is not installed on this agent; install the Web Server (IIS) feature first"},
		{name: "module missing, no feature", s: Script{Module: "Storage"}, out: func(m string) string { return m + `:nomodule:"Storage"` },
			want: "the PowerShell module Storage is not installed on this agent; install it first"},
		{name: "parse error in CLIXML", code: 1, out: func(string) string { return "" },
			stderr: `#< CLIXML` + "\r\n" + `<Objs Version="1.1.0.1" xmlns="http://schemas.microsoft.com/powershell/2004/04"><S S="Error">At line:3 char:5_x000D__x000A_</S><S S="Error">+ $a = &lt;b&gt;_x000D__x000A_</S><S S="Error">Unexpected token._x000D__x000A_</S></Objs>`,
			want:   "At line:3 char:5 + $a = <b> Unexpected token."},
		{name: "plain stderr", code: 1, out: func(string) string { return "" }, stderr: "boom\r\n", want: "boom"},
		{name: "no output", code: 5, out: func(string) string { return "" }, want: "powershell.exe exited with code 5"},
		{name: "script called exit", out: func(string) string { return "partial" }, want: "the PowerShell script ended without a result; it must not call exit"},
		{name: "forged marker", out: func(string) string { return `MZPS0000:result:{}` }, want: "ended without a result"},
		{name: "unknown kind", out: func(m string) string { return m + `:what:1` }, want: `unknown result line "what"`},
		{name: "bad result json", out: func(m string) string { return m + `:result:{"zone":` }, want: "read the result of the PowerShell script"},
		{name: "launch fails", out: func(string) string { return "" }, err: errors.New("Windows PowerShell (powershell.exe) is not on this agent's PATH"),
			want: "not on this agent's PATH"},
		{name: "bad module name", s: Script{Module: "*"}, want: `module name "*" is not valid`},
		{name: "script too long", s: Script{Code: strings.Repeat("x", 13000)}, want: "too long for a command line"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			captureLog(t)
			fake(t, func(_ context.Context, _ string, req map[string]any) (string, string, int, error) {
				return c.out(req["marker"].(string)), c.stderr, c.code, c.err
			})
			var res map[string]any
			err := Run(c.s, nil, &res)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestRunParamsTooLong(t *testing.T) {
	fake(t, func(context.Context, string, map[string]any) (string, string, int, error) {
		t.Fatal("ran despite too long parameters")
		return "", "", 0, nil
	})
	err := Run(Script{}, strings.Repeat("a", maxRequest), nil)
	if err == nil || !strings.Contains(err.Error(), "parameters are too long") {
		t.Fatalf("err = %v", err)
	}
	if err := Run(Script{}, func() {}, nil); err == nil || !strings.Contains(err.Error(), "encode the PowerShell parameters") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunNullAndIgnoredResult(t *testing.T) {
	captureLog(t)
	for _, payload := range []string{"null", "", `{"a":1}`} {
		fake(t, func(_ context.Context, _ string, req map[string]any) (string, string, int, error) {
			return req["marker"].(string) + ":result:" + payload, "", 0, nil
		})
		if err := Run(Script{}, nil, nil); err != nil {
			t.Errorf("%q, nil result: %v", payload, err)
		}
		var res map[string]any
		if err := Run(Script{}, nil, &res); err != nil {
			t.Errorf("%q: %v", payload, err)
		}
	}
}

func TestRunTimeout(t *testing.T) {
	captureLog(t)
	fake(t, func(ctx context.Context, _ string, _ map[string]any) (string, string, int, error) {
		<-ctx.Done()
		return "", "", 1, nil
	})
	err := Run(Script{Timeout: 20 * time.Millisecond}, nil, nil)
	if err == nil || err.Error() != "the PowerShell script did not finish within 20ms" {
		t.Fatalf("err = %v", err)
	}
}

func TestWrapReadsTheRequest(t *testing.T) {
	s := wrap("$result = 1")
	for _, want := range []string{"$env:MZ_PS_REQUEST | ConvertFrom-Json", "$env:MZ_PS_REQUEST = $null", "Get-Module -ListAvailable -Name $mzReq.module",
		"ConvertTo-Json -InputObject $value -Depth 10 -Compress", "$params = $mzReq.params", "\n$result = 1\n", "$ErrorActionPreference = 'Stop'"} {
		if !strings.Contains(s, want) {
			t.Errorf("wrapper lacks %q", want)
		}
	}
}

func TestParseOutput(t *testing.T) {
	m := "MZPSabc"
	cases := []struct {
		name, out, kind, payload string
		other                    []string
	}{
		{"empty", "", "", "", nil},
		{"only result", m + `:result:{"a":1}`, "result", `{"a":1}`, nil},
		{"bom and crlf", "\ufeffhello\r\n" + m + ":result:1\r\n", "result", "1", []string{"hello"}},
		{"last marker wins", m + ":result:1\n" + m + ":error:\"x\"\n", "error", `"x"`, nil},
		{"payload with colons", m + `:result:{"t":"a:b"}`, "result", `{"t":"a:b"}`, nil},
		{"marker without kind", m + ":oops\nline", "", "", []string{m + ":oops", "line"}},
		{"other marker", "MZPSabd:result:1", "", "", []string{"MZPSabd:result:1"}},
		{"marker mid-line", "say " + m + ":result:1", "", "", []string{"say " + m + ":result:1"}},
		{"blank lines dropped", "\n \r\n\tx\n", "", "", []string{"\tx"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, payload, other := parseOutput([]byte(c.out), m)
			if kind != c.kind || payload != c.payload || strings.Join(other, "|") != strings.Join(c.other, "|") {
				t.Fatalf("got %q %q %q", kind, payload, other)
			}
		})
	}
}

func TestPlainErrors(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "  something failed\r\n", "something failed"},
		{"empty", "", ""},
		{"plain lines", "line one\r\n\r\nline two", "line one line two"},
		{"clixml", "#< CLIXML\r\n<Objs><S S=\"Error\">Access is denied._x000D__x000A_</S></Objs>", "Access is denied."},
		{"text before clixml", "first\r\n#< CLIXML\r\n<Objs><S S=\"Error\">second_x000D__x000A_</S></Objs>", "first second"},
		{"progress only", "#< CLIXML\r\n<Objs><Obj S=\"progress\" RefId=\"0\"><TN><T>System.Management.Automation.PSCustomObject</T></TN></Obj></Objs>", ""},
		{"escapes", "#< CLIXML<Objs><S S=\"Error\">a_x0009_b _x005F_x0041_ &amp;&quot;_xD83D__xDE00_</S></Objs>", "a\tb _x0041_ &\"\U0001F600"},
		{"lone surrogate", "#< CLIXML<S S=\"Error\">x_xD83D_y</S>", "x\uFFFDy"},
		{"other streams ignored", "#< CLIXML<S S=\"Warning\">warn</S><S S=\"Error\">err</S>", "err"},
		{"error over lines", "#< CLIXML<S S=\"Error\">a\r\nb</S>", "a b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PlainErrors(c.in); got != c.want {
				t.Fatalf("PlainErrors = %q, want %q", got, c.want)
			}
		})
	}
}

func FuzzParseOutput(f *testing.F) {
	for _, s := range []string{"", "MZPSx:result:{}", "\ufeffa\r\nMZPSx:error:\"e\"\r\n", "MZPSx:", "MZPSx::", "\n\n\r"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		kind, _, other := parseOutput([]byte(s), "MZPSx")
		if strings.Contains(kind, ":") {
			t.Fatalf("kind %q holds a colon", kind)
		}
		for _, l := range other {
			if strings.HasPrefix(l, "MZPSx:") && strings.Contains(strings.TrimPrefix(l, "MZPSx:"), ":") {
				t.Fatalf("a marker line was logged: %q", l)
			}
			if strings.ContainsAny(l, "\n") || strings.TrimSpace(l) == "" {
				t.Fatalf("bad log line %q", l)
			}
		}
	})
}

func FuzzPlainErrors(f *testing.F) {
	for _, s := range []string{"", "plain", "#< CLIXML<S S=\"Error\">a_x000D__x000A_</S>", "#< CLIXML<S S=\"Error\">_xD800_</S>", "x#< CLIXML#< CLIXML<S S=\"Error\">&lt;_x0041_</S>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := PlainErrors(s)
		if strings.Contains(got, "\n") || got != strings.TrimSpace(got) {
			t.Fatalf("PlainErrors(%q) = %q, not one trimmed line", s, got)
		}
	})
}
