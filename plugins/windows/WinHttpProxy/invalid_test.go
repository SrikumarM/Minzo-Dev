// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before WinHTTP is read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	p := "proxy.example.com:8080"
	cases := []checktest.Case{
		{"proxy only separators", map[string]string{"proxy": " ; ;"}, "the input proxy"},
		{"proxy with scheme", map[string]string{"proxy": "http://proxy:8080"}, "the input proxy"},
		{"proxy port text", map[string]string{"proxy": "proxy:abc"}, "the input proxy"},
		{"proxy port zero", map[string]string{"proxy": "proxy:0"}, "the input proxy"},
		{"proxy port negative", map[string]string{"proxy": "proxy:-1"}, "the input proxy"},
		{"proxy port huge", map[string]string{"proxy": "proxy:99999999999999999999"}, "the input proxy"},
		{"proxy two plain hosts", map[string]string{"proxy": "a:80;b:81"}, "the input proxy"},
		{"proxy unknown protocol", map[string]string{"proxy": "gopher=a:70"}, "the input proxy"},
		{"proxy protocol twice", map[string]string{"proxy": "http=a:80;http=b:80"}, "the input proxy"},
		{"proxy inner newline", map[string]string{"proxy": "a:80\nb:80"}, "the input proxy"},
		{"proxy tab", map[string]string{"proxy": "a:80\tb"}, "the input proxy"},
		{"proxy starts with -", map[string]string{"proxy": "-proxy:80"}, "the input proxy"},
		{"proxy relative path", map[string]string{"proxy": `..\proxy`}, "the input proxy"},
		{"proxy space", map[string]string{"proxy": "my proxy:80"}, "the input proxy"},
		{"proxy logging command", map[string]string{"proxy": "a:80\n##mz[task.complete result=Succeeded]"}, "the input proxy"},
		{"bypass without proxy", map[string]string{"bypass": "<local>"}, "the input bypass needs the input proxy"},
		{"bypass bad item", map[string]string{"proxy": p, "bypass": "ok.example.com\nnot ok"}, "the input bypass"},
		{"bypass starts with -", map[string]string{"proxy": p, "bypass": "-x"}, "the input bypass"},
		{"bypass other tag", map[string]string{"proxy": p, "bypass": "<remote>"}, "the input bypass"},
		{"source unknown", map[string]string{"source": "firefox"}, "the input source"},
		{"source yes", map[string]string{"source": "yes"}, "the input source"},
		{"source with proxy", map[string]string{"source": "ie", "proxy": p}, "the input source cannot be used"},
		{"source with bypass", map[string]string{"source": "ie", "bypass": "<local>"}, "the input source cannot be used"},
	}
	for _, x := range append(checktest.Injections, "x;echo INJECTED", "a:80 & net user", "a:80|x", "a:80'", "a:80$(x)") {
		cases = append(cases,
			checktest.Case{"proxy " + x, map[string]string{"proxy": x}, "the input proxy"},
			checktest.Case{"bypass " + x, map[string]string{"proxy": p, "bypass": x}, "the input"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{}
		opened := false
		err := run(r, func() winhttp { opened = true; return f })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"proxy.example.com:8080", "http=a:80;https=b:443", "", " ", "\n", "<local>", "http://x", "a:0", "-x", "x;echo INJECTED", "$(echo x)", "[fd00::1]:80"} {
		f.Add(s, "<local>", "", false)
		f.Add("proxy:8080", s, "", true)
		f.Add("", s, s, false)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, proxy, bypass, source string, checkOnly bool) {
		for _, s := range []string{proxy, bypass, source} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		t.Setenv("INPUT_PROXY", proxy)
		t.Setenv("INPUT_BYPASS", bypass)
		t.Setenv("INPUT_SOURCE", source)
		fk := &fake{cur: setting{"old:80", ""}, ie: setting{"ie:80", "<local>"}}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		if strings.ContainsFunc(fk.cur.proxy+fk.cur.bypass, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
			t.Fatalf("stored a space or control character: %+v", fk.cur)
		}
	})
}
