// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before the settings are read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	p := "proxy.example.com:8080"
	cases := []checktest.Case{
		{"autoDetect yes", map[string]string{"autoDetect": "yes"}, "the input autoDetect"},
		{"autoDetect 1", map[string]string{"autoDetect": "1"}, "the input autoDetect"},
		{"autoConfigUrl no scheme", map[string]string{"autoConfigUrl": "wpad.example.com/proxy.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl ftp", map[string]string{"autoConfigUrl": "ftp://wpad/proxy.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl javascript", map[string]string{"autoConfigUrl": "javascript:alert(1)"}, "the input autoConfigUrl"},
		{"autoConfigUrl credentials", map[string]string{"autoConfigUrl": "http://u:pw@wpad/proxy.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl no host", map[string]string{"autoConfigUrl": "http:///proxy.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl inner newline", map[string]string{"autoConfigUrl": "http://a/p.pac\nhttp://b/p.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl space", map[string]string{"autoConfigUrl": "http://a/p a.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl starts with -", map[string]string{"autoConfigUrl": "-http://a/p.pac"}, "the input autoConfigUrl"},
		{"autoConfigUrl relative path", map[string]string{"autoConfigUrl": `..\proxy.pac`}, "the input autoConfigUrl"},
		{"autoConfigUrl huge", map[string]string{"autoConfigUrl": "http://a/" + strings.Repeat("x", 3000)}, "the input autoConfigUrl"},
		{"proxy only separators", map[string]string{"proxy": ";"}, "the input proxy"},
		{"proxy with scheme", map[string]string{"proxy": "http://proxy:8080"}, "the input proxy"},
		{"proxy port text", map[string]string{"proxy": "proxy:abc"}, "the input proxy"},
		{"proxy port zero", map[string]string{"proxy": "proxy:0"}, "the input proxy"},
		{"proxy port huge", map[string]string{"proxy": "proxy:99999999999999999999"}, "the input proxy"},
		{"proxy two plain hosts", map[string]string{"proxy": "a:80;b:81"}, "the input proxy"},
		{"proxy unknown protocol", map[string]string{"proxy": "gopher=a:70"}, "the input proxy"},
		{"proxy inner newline", map[string]string{"proxy": "a:80\nb:80"}, "the input proxy"},
		{"proxy starts with -", map[string]string{"proxy": "-proxy:80"}, "the input proxy"},
		{"proxy logging command", map[string]string{"proxy": "a:80\n##mz[task.complete result=Succeeded]"}, "the input proxy"},
		{"bypass without proxy", map[string]string{"bypass": "<local>"}, "the input bypass needs the input proxy"},
		{"bypass with only a script", map[string]string{"autoConfigUrl": "http://a/p.pac", "bypass": "<local>"}, "the input bypass needs"},
		{"bypass bad item", map[string]string{"proxy": p, "bypass": "ok\nnot ok"}, "the input bypass"},
		{"bypass starts with -", map[string]string{"proxy": p, "bypass": "-x"}, "the input bypass"},
		{"connection newline", map[string]string{"connection": "Work\nVPN"}, "the input connection"},
		{"connection tab", map[string]string{"connection": "Work\tVPN"}, "the input connection"},
		{"connection too long", map[string]string{"connection": strings.Repeat("v", 257)}, "the input connection has 257"},
		{"connection logging command", map[string]string{"connection": "x\n##mz[task.complete result=Succeeded]"}, "the input connection"},
	}
	for _, x := range append(checktest.Injections, "x;echo INJECTED", "a:80 & net user", "a:80|x") {
		cases = append(cases,
			checktest.Case{"proxy " + x, map[string]string{"proxy": x}, "the input proxy"},
			checktest.Case{"bypass " + x, map[string]string{"proxy": p, "bypass": x}, "the input"},
			checktest.Case{"autoConfigUrl " + x, map[string]string{"autoConfigUrl": x}, "the input autoConfigUrl"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{vals: map[string]setting{}}
		opened := false
		err := run(r, func() inet { opened = true; return f })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

// TestInjectionInConnectionIsText: a connection name only names an entry Windows lists; markers in it are
// plain text that matches none, never run.
func TestInjectionInConnectionIsText(t *testing.T) {
	task.Out = io.Discard
	for _, x := range append(checktest.Injections, "x;echo INJECTED") {
		t.Setenv("INPUT_CONNECTION", x)
		f := &fake{conns: []string{"Work VPN"}, vals: map[string]setting{}}
		r := &task.Run{}
		if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "the input connection") || r.Changed || len(f.calls) > 0 {
			t.Errorf("%q: err %v, changed %v, calls %q", x, err, r.Changed, f.calls)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"proxy.example.com:8080", "http=a:80;https=b:443", "http://wpad/p.pac", "", " ", "\n", "<local>", "true", "yes", "-x", "x;echo INJECTED", "$(echo x)", "Work VPN"} {
		f.Add(s, "", "p:80", "<local>", "", false)
		f.Add("false", s, s, s, "", true)
		f.Add("", "", "", "", s, false)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, autoDetect, script, proxy, bypass, conn string, checkOnly bool) {
		for _, s := range []string{autoDetect, script, proxy, bypass, conn} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		t.Setenv("INPUT_AUTODETECT", autoDetect)
		t.Setenv("INPUT_AUTOCONFIGURL", script)
		t.Setenv("INPUT_PROXY", proxy)
		t.Setenv("INPUT_BYPASS", bypass)
		t.Setenv("INPUT_CONNECTION", conn)
		fk := &fake{conns: []string{"Work VPN"}, vals: map[string]setting{"": {proxy: "old:80"}, "Work VPN": {}}}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for k, s := range fk.vals {
			if strings.ContainsFunc(k+s.proxy+s.bypass+s.autoConfigURL, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("stored a control character: %q %+v", k, s)
			}
			if s.bypass != "" && s.proxy == "" {
				t.Fatalf("stored a bypass list without a proxy: %+v", s)
			}
		}
	})
}
