// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: the fake has Default Web Site, with the shop application, listing default.aspx.
func TestInvalidInputs(t *testing.T) {
	w := func(kv ...string) map[string]string {
		m := map[string]string{"site": "Default Web Site", "pageOrder": "index.html"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"site missing", map[string]string{"pageOrder": "index.html"}, "site is required"},
		{"site spaces", w("site", "   "), "site is required"},
		{"site newline only", w("site", "\n"), "site is required"},
		{"site with a new line", w("site", "Default\nWeb"), "the input site"},
		{"site only dots", w("site", ".."), "the input site"},
		{"site path", w("site", `..\Default`), "the input site"},
		{"site wildcard", w("site", "Default*"), "the input site"},
		{"site too long", w("site", strings.Repeat("a", 256)), "the input site"},
		{"pageOrder missing", map[string]string{"site": "Default Web Site"}, "pageOrder is required"},
		{"pageOrder spaces", w("pageOrder", "   "), "pageOrder is required"},
		{"pageOrder newline only", w("pageOrder", "\n\n"), "pageOrder is required"},
		{"pageOrder only commas", w("pageOrder", ", ,"), "the input pageOrder"},
		{"pageOrder twice", w("pageOrder", "index.html,INDEX.html"), "the input pageOrder holds INDEX.html twice"},
		{"pageOrder folder", w("pageOrder", "sub/index.html"), "the input pageOrder"},
		{"pageOrder backslash", w("pageOrder", `sub\index.html`), "the input pageOrder"},
		{"pageOrder dot dot", w("pageOrder", ".."), "the input pageOrder"},
		{"pageOrder trailing dot", w("pageOrder", "index."), "the input pageOrder"},
		{"pageOrder wildcard", w("pageOrder", "*.html"), "the input pageOrder"},
		{"pageOrder tab", w("pageOrder", "index\t.html"), "the input pageOrder"},
		{"pageOrder too long", w("pageOrder", strings.Repeat("a", 251)+".html"), "the input pageOrder"},
		{"pageOrder drive", w("pageOrder", `C:index.html`), "the input pageOrder"},
		{"application double slash", w("application", "shop//admin"), "the input application"},
		{"application dot dot", w("application", "shop/../admin"), "the input application"},
		{"application backslash", w("application", `shop\admin`), "the input application"},
		{"application new line", w("application", "shop\nadmin"), "the input application"},
		{"site that does not exist", w("site", "Nope"), "the website Nope does not exist"},
		{"application that does not exist", w("application", "blog"), "has no application blog"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "site " + p, Inputs: w("site", p), Want: "the input site"},
			checktest.Case{Name: "pageOrder " + p, Inputs: w("pageOrder", p), Want: "the input pageOrder"},
			checktest.Case{Name: "pageOrder second " + p, Inputs: w("pageOrder", "index.html\n"+p), Want: "the input pageOrder"})
		if p != "/x" { // a leading slash of an application path is dropped, so /x is the application x
			cases = append(cases, checktest.Case{Name: "application " + p, Inputs: w("application", p), Want: "the input application"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{st: iis("default.aspx")}
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("Default Web Site", "", "index.html,default.aspx")
	f.Add("Default Web Site", "shop", "default.aspx")
	f.Add("Default Web Site", "/shop/", "a.htm\nb.htm")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "-index.html")
	f.Add("-site", "a/../b", "index.html,INDEX.HTML")
	f.Add("Default Web Site", "`whoami`", "x|y,%COMSPEC%")
	f.Fuzz(func(t *testing.T, site, app, order string) {
		task.Out = io.Discard
		in := map[string]string{"site": site, "application": app, "pageOrder": order}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{st: iis("default.aspx")}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
