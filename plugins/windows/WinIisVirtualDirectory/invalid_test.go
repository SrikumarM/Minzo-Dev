// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
	"minzo.dev/plugins/windows/internal/iis"
)

// TestInvalidInputs: each case fails naming the input and makes no change. The fake holds /images in an
// existing site, so only the inputs can make a run fail.
func TestInvalidInputs(t *testing.T) {
	a := with
	cases := []checktest.Case{
		{"name missing", map[string]string{"site": "S"}, "the input name is required"},
		{"name spaces", a("name", "   "), "the input name is required"},
		{"name newline only", a("name", "\n"), "the input name is required"},
		{"name root", a("name", "/"), "the input name"},
		{"name new line", a("name", "img\nx"), "the input name"},
		{"name dot dot", a("name", "../img"), "the input name"},
		{"name empty part", a("name", "a//b"), "the input name"},
		{"name backslash", a("name", `a\b`), "the input name"},
		{"name too long", a("name", strings.Repeat("a", 261)), "the input name"},
		{"name part starting with -", a("name", "a/-b"), "the input name"},
		{"site missing", map[string]string{"name": "img"}, "the input site is required"},
		{"site spaces", a("site", "  "), "the input site is required"},
		{"site newline only", a("site", "\n"), "the input site is required"},
		{"site slash", a("site", "a/b"), "the input site"},
		{"site dots", a("site", "..."), "the input site"},
		{"site too long", a("site", strings.Repeat("s", 257)), "the input site"},
		{"application dot dot", a("application", "../api"), "the input application"},
		{"application double slash", a("application", "//"), "the input application"},
		{"application new line", a("application", "api\nx"), "the input application"},
		{"application backslash", a("application", `shop\api`), "the input application"},
		{"state unknown", a("state", "started"), "the input state"},
		{"physicalPath relative", a("physicalPath", `img`), "the input physicalPath"},
		{"physicalPath dot dot", a("physicalPath", `C:\inetpub\..\Windows`), "the input physicalPath"},
		{"physicalPath device", a("physicalPath", `\\.\PhysicalDrive0`), "the input physicalPath"},
		{"physicalPath NUL device", a("physicalPath", `C:\web\nul.txt`), "the input physicalPath"},
		{"physicalPath new line", a("physicalPath", "C:\\a\nb"), "the input physicalPath"},
		{"connectAs unknown", a("connectAs", "anonymous"), "the input connectAs"},
		{"specific_user without a user", a("connectAs", "specific_user", "password", "pw"), "the input username is required"},
		{"specific_user without a password", a("connectAs", "specific_user", "username", "web"), "the input password is required"},
		{"user with pass_through", a("connectAs", "pass_through", "username", "web"), "the input username"},
		{"password with pass_through", a("connectAs", "pass_through", "password", "pw"), "the input password"},
		{"user without connectAs", a("username", "web"), "the input username"},
		{"password without connectAs", a("password", "pw"), "the input password"},
		{"username bad", a("connectAs", "specific_user", "username", `a\b\c`, "password", "pw"), "the input username"},
		{"password new line", a("connectAs", "specific_user", "username", "web", "password", "pw\rx"), "the input password"},
		{"password too long", a("connectAs", "specific_user", "username", "web", "password", strings.Repeat("p", 257)), "the input password"},
		{"folder that does not exist", a("physicalPath", `C:\missing`), "the input physicalPath does not exist"},
		{"application that does not exist", a("application", "missing"), "the input application does not exist"},
	}
	for _, p := range checktest.Injections {
		if p != "/x" { // a leading / is allowed in a path under the site
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: a("name", p), Want: "the input name"},
				checktest.Case{Name: "application " + p, Inputs: a("application", p), Want: "the input application"})
		}
		cases = append(cases,
			checktest.Case{Name: "site " + p, Inputs: a("site", p), Want: "the input site"},
			checktest.Case{Name: "physicalPath " + p, Inputs: a("physicalPath", p), Want: "the input physicalPath"})
		if iis.Account(p) != nil { // the others are valid account names: TestInjectionIsData
			cases = append(cases, checktest.Case{Name: "username " + p, Inputs: a("connectAs", "specific_user", "username", p, "password", "pw"), Want: "the input username"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{cur: existing()}
		f.cur.FolderExists = !strings.Contains(task.Input("physicalPath"), "missing")
		f.cur.AppExists = !strings.Contains(task.Input("application"), "missing")
		err := run(r, f)
		return f.calls, err
	})
}

// TestInjectionIsData: payloads that are valid account names reach IIS unchanged as data, never as script text.
func TestInjectionIsData(t *testing.T) {
	captureLog(t)
	n := 0
	for _, p := range checktest.Injections {
		if iis.Account(p) != nil {
			continue
		}
		n++
		setInputs(t, with("connectAs", "specific_user", "username", p, "password", "pw"))
		f := &fake{cur: existing()}
		if err := run(&task.Run{}, f); err != nil || len(f.applied) != 1 || f.applied[0].UserName != p {
			t.Errorf("%q: %v, %+v", p, err, f.applied)
		}
	}
	if n == 0 {
		t.Fatal("no payload was a valid account name; the test checks nothing")
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("images", "Default Web Site", "", "present", `C:\inetpub\images`, "", "", "")
	f.Add("assets/img", "Shop", "shop/api", "present", `\\files\img`, "specific_user", `CONTOSO\web`, "pw")
	f.Add("images", "S", "/", "absent", "", "", "", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "..", "gone", "..", "anonymous", "-x", "pw\n")
	f.Add("/", "", "`", "", `\\.\x`, "pass_through", "web", "pw")
	f.Fuzz(func(t *testing.T, name, site, app, state, path, mode, user, pw string) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "site": site, "application": app, "state": state, "physicalPath": path,
			"connectAs": mode, "username": user, "password": pw}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{cur: existing()}
		if len(name)%2 == 1 {
			fk.cur = current{SiteExists: true, AppExists: true}
		}
		r := &task.Run{CheckOnly: len(site)%2 == 1}
		if err := run(r, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
		if r.CheckOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fk.calls)
		}
	})
}
