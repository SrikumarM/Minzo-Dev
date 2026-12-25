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

// TestInvalidInputs: each case fails naming the input, before IIS is read where the inputs are bad, and makes
// no change. The fake holds /api in an existing site, so only the inputs can make a run fail.
func TestInvalidInputs(t *testing.T) {
	a := func(kv ...string) map[string]string { return with(nil, kv...) }
	cases := []checktest.Case{
		{"name missing", map[string]string{"site": "S"}, "the input name is required"},
		{"name spaces", a("name", "   "), "the input name is required"},
		{"name newline only", a("name", "\n"), "the input name is required"},
		{"name root", a("name", "/"), "the input name"},
		{"name new line", a("name", "api\nx"), "the input name"},
		{"name dot dot", a("name", "../api"), "the input name"},
		{"name dot", a("name", "a/./b"), "the input name"},
		{"name empty part", a("name", "a//b"), "the input name"},
		{"name backslash", a("name", `a\b`), "the input name"},
		{"name too long", a("name", strings.Repeat("a", 261)), "the input name"},
		{"name part starting with -", a("name", "a/-b"), "the input name"},
		{"name part ending in a space", a("name", "a /b"), "the input name"},
		{"site missing", map[string]string{"name": "api"}, "the input site is required"},
		{"site spaces", a("site", "  "), "the input site is required"},
		{"site newline only", a("site", "\n"), "the input site is required"},
		{"site slash", a("site", "a/b"), "the input site"},
		{"site dots", a("site", ".."), "the input site"},
		{"site too long", a("site", strings.Repeat("s", 257)), "the input site"},
		{"site tab", a("site", "a\tb"), "the input site"},
		{"state unknown", a("state", "started"), "the input state"},
		{"state bool", a("state", "true"), "the input state"},
		{"physicalPath relative", a("physicalPath", `inetpub\api`), "the input physicalPath"},
		{"physicalPath dot dot", a("physicalPath", `C:\inetpub\..\Windows`), "the input physicalPath"},
		{"physicalPath root of the drive only", a("physicalPath", `C:`), "the input physicalPath"},
		{"physicalPath device", a("physicalPath", `\\.\PhysicalDrive0`), "the input physicalPath"},
		{"physicalPath long form", a("physicalPath", `\\?\C:\x`), "the input physicalPath"},
		{"physicalPath CON", a("physicalPath", `C:\web\CON`), "the input physicalPath"},
		{"physicalPath new line", a("physicalPath", "C:\\a\nb"), "the input physicalPath"},
		{"physicalPath stream", a("physicalPath", `C:\a:b`), "the input physicalPath"},
		{"applicationPool slash", a("applicationPool", "a/b"), "the input applicationPool"},
		{"applicationPool new line", a("applicationPool", "a\nb"), "the input applicationPool"},
		{"applicationPool too long", a("applicationPool", strings.Repeat("p", 257)), "the input applicationPool"},
		{"connectAs unknown", a("connectAs", "anonymous"), "the input connectAs"},
		{"connectAs bool", a("connectAs", "yes"), "the input connectAs"},
		{"specific_user without a user", a("connectAs", "specific_user", "password", "pw"), "the input username is required"},
		{"specific_user without a password", a("connectAs", "specific_user", "username", "web"), "the input password is required"},
		{"user with pass_through", a("connectAs", "pass_through", "username", "web"), "the input username"},
		{"password with pass_through", a("connectAs", "pass_through", "password", "pw"), "the input password"},
		{"user without connectAs", a("username", "web"), "the input username"},
		{"password without connectAs", a("password", "pw"), "the input password"},
		{"username bad domain", a("connectAs", "specific_user", "username", `-x\web`, "password", "pw"), "the input username"},
		{"username empty user", a("connectAs", "specific_user", "username", `CONTOSO\`, "password", "pw"), "the input username"},
		{"username bad upn", a("connectAs", "specific_user", "username", "web@local", "password", "pw"), "the input username"},
		{"username new line", a("connectAs", "specific_user", "username", "web\nx", "password", "pw"), "the input username"},
		{"password new line", a("connectAs", "specific_user", "username", "web", "password", "pw\nx"), "the input password"},
		{"password too long", a("connectAs", "specific_user", "username", "web", "password", strings.Repeat("p", 257)), "the input password"},
		{"password not UTF-8", a("connectAs", "specific_user", "username", "web", "password", "\xff\xfe"), "the input password"},
		// Inputs that are valid alone but cannot be done here: still no change.
		{"pool that does not exist", a("applicationPool", "Missing"), "the input applicationPool does not exist"},
		{"folder that does not exist", a("physicalPath", `C:\missing`), "the input physicalPath does not exist"},
	}
	for _, p := range checktest.Injections {
		if p != "/x" { // a leading / is allowed in a path under the site
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: a("name", p), Want: "the input name"})
		}
		cases = append(cases,
			checktest.Case{Name: "site " + p, Inputs: a("site", p), Want: "the input site"},
			checktest.Case{Name: "applicationPool " + p, Inputs: a("applicationPool", p), Want: "the input applicationPool"},
			checktest.Case{Name: "physicalPath " + p, Inputs: a("physicalPath", p), Want: "the input physicalPath"})
		if iis.Account(p) != nil { // the others are valid account names: TestInjectionIsData
			cases = append(cases, checktest.Case{Name: "username " + p, Inputs: a("connectAs", "specific_user", "username", p, "password", "pw"), Want: "the input username"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{cur: existing()}
		f.cur.PoolExists = !strings.Contains(task.Input("applicationPool"), "Missing")
		f.cur.FolderExists = !strings.Contains(task.Input("physicalPath"), "missing")
		err := run(r, f)
		return f.calls, err
	})
}

// TestInjectionIsData: payloads that are valid account names, such as $(Write-Output INJECTED), reach IIS
// unchanged as data in the change, never as script text.
func TestInjectionIsData(t *testing.T) {
	captureLog(t)
	n := 0
	for _, p := range checktest.Injections {
		if iis.Account(p) != nil {
			continue
		}
		n++
		setInputs(t, with(nil, "connectAs", "specific_user", "username", p, "password", "pw"))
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
	f.Add("api", "Default Web Site", "present", `C:\inetpub\api`, "AppPool1", "", "", "")
	f.Add("shop/api", "Shop", "present", `\\files\web`, "", "specific_user", `CONTOSO\web`, "pw")
	f.Add("api", "S", "absent", "", "", "", "", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "gone", "..", "a/b", "anonymous", "-x", "pw\n")
	f.Add("/", "", "", `\\.\x`, "`", "pass_through", "web", "pw")
	f.Fuzz(func(t *testing.T, name, site, state, path, pool, mode, user, pw string) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "site": site, "state": state, "physicalPath": path, "applicationPool": pool,
			"connectAs": mode, "username": user, "password": pw}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{cur: existing()}
		if len(name)%2 == 1 {
			fk.cur = current{SiteExists: true}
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
