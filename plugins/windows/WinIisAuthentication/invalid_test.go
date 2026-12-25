// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: the fake has Default Web Site with Windows authentication off and the shop application.
func TestInvalidInputs(t *testing.T) {
	w := func(kv ...string) map[string]string {
		m := map[string]string{"site": "Default Web Site", "authType": "WindowsAuthentication"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"site missing", map[string]string{"authType": "BasicAuthentication", "enabled": "true"}, "site is required"},
		{"site spaces", w("site", "   "), "site is required"},
		{"site newline only", w("site", "\n"), "site is required"},
		{"site with a new line", w("site", "Default\nWeb"), "the input site"},
		{"site with a tab", w("site", "Default\tWeb"), "the input site"},
		{"site only dots", w("site", ".."), "the input site"},
		{"site path", w("site", `..\Default`), "the input site"},
		{"site wildcard", w("site", "Default*"), "the input site"},
		{"site brackets", w("site", "Default[1]"), "the input site"},
		{"site too long", w("site", strings.Repeat("a", 256)), "the input site"},
		{"authType missing", map[string]string{"site": "Default Web Site", "enabled": "true"}, "authType is required"},
		{"authType unknown", w("authType", "FormsAuthentication"), "the input authType"},
		{"authType short", w("authType", "Windows"), "the input authType"},
		{"enabled yes", w("enabled", "yes"), "the input enabled"},
		{"enabled 1", w("enabled", "1"), "the input enabled"},
		{"useKernelMode yes", w("useKernelMode", "yes"), "the input useKernelMode"},
		{"tokenChecking unknown", w("tokenChecking", "Always"), "the input tokenChecking"},
		{"providers only commas", w("providers", ", ,"), "the input providers"},
		{"providers twice", w("providers", "NTLM,ntlm"), "the input providers"},
		{"providers with a space", w("providers", "Negotiate Kerberos"), "the input providers"},
		{"providers dash", w("providers", "-NTLM"), "the input providers"},
		{"application double slash", w("application", "shop//admin"), "the input application"},
		{"application dot dot", w("application", "shop/../admin"), "the input application"},
		{"application dot", w("application", "./shop"), "the input application"},
		{"application backslash", w("application", `shop\admin`), "the input application"},
		{"application new line", w("application", "shop\nadmin"), "the input application"},
		{"application wildcard", w("application", "sh?p"), "the input application"},
		{"providers on basic", map[string]string{"site": "Default Web Site", "authType": "BasicAuthentication", "providers": "NTLM"}, "the input providers is for WindowsAuthentication only"},
		{"tokenChecking on anonymous", map[string]string{"site": "Default Web Site", "authType": "AnonymousAuthentication", "tokenChecking": "Require"}, "the input tokenChecking is for WindowsAuthentication only"},
		{"useKernelMode on digest", map[string]string{"site": "Default Web Site", "authType": "DigestAuthentication", "useKernelMode": "true"}, "the input useKernelMode is for WindowsAuthentication only"},
		{"site that does not exist", w("site", "Nope", "enabled", "true"), "the website Nope does not exist"},
		{"application that does not exist", w("application", "blog", "enabled", "true"), "has no application blog"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "site " + p, Inputs: w("site", p), Want: "the input site"},
			checktest.Case{Name: "providers " + p, Inputs: w("providers", p), Want: "the input providers"},
			checktest.Case{Name: "authType " + p, Inputs: w("authType", p), Want: "the input authType"},
			checktest.Case{Name: "enabled " + p, Inputs: w("enabled", p), Want: "the input enabled"})
		if p != "/x" { // a leading slash of an application path is dropped, so /x is the application x
			cases = append(cases, checktest.Case{Name: "application " + p, Inputs: w("application", p), Want: "the input application"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{st: iis(winAuth())}
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("Default Web Site", "", "WindowsAuthentication", "true", "Negotiate,NTLM", "Require", "false")
	f.Add("Default Web Site", "shop", "AnonymousAuthentication", "false", "", "", "")
	f.Add("Default Web Site", "/shop/", "BasicAuthentication", "true", "", "", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "Windows", "yes", "-NTLM", "Always", "1")
	f.Add("-site", "a/../b", "FormsAuthentication", "", "NTLM,ntlm", "none", "")
	f.Add("Default Web Site", "`whoami`", "DigestAuthentication", "true", "NTLM", "", "true")
	f.Fuzz(func(t *testing.T, site, app, authType, enabled, providers, token, kernel string) {
		task.Out = io.Discard
		in := map[string]string{"site": site, "application": app, "authType": authType, "enabled": enabled,
			"providers": providers, "tokenChecking": token, "useKernelMode": kernel}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{st: iis(winAuth())}
		if len(site)%2 == 1 {
			fk.st = iis(settings{Enabled: true})
		}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
