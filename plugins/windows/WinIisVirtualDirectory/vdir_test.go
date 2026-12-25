// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

type fake struct {
	cur     current
	roleErr error
	queries []query
	calls   []string
	applied []change
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) Read(q query) (current, error) {
	f.queries = append(f.queries, q)
	return f.cur, nil
}
func (f *fake) Apply(c change) error {
	f.applied = append(f.applied, c)
	f.calls = append(f.calls, fmt.Sprintf("%s %s%s path=%s creds=%v user=%s", c.Action, c.Application, c.Path, c.PhysicalPath, c.SetCredentials, c.UserName))
	return nil
}

var inputNames = []string{"name", "site", "application", "state", "physicalPath", "connectAs", "username", "password"}

// setInputs sets every input, empty when in leaves it out, so no value leaks from the test before.
func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	return &b
}

func with(kv ...string) map[string]string {
	m := map[string]string{"name": "images", "site": "Default Web Site"}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// existing is /images at C:\inetpub\images, pass-through.
func existing() current {
	return current{SiteExists: true, AppExists: true, Exists: true, PhysicalPath: `C:\inetpub\images`, ExpandedPath: `C:\inetpub\images`, FolderExists: true}
}

func TestRun(t *testing.T) {
	none := current{SiteExists: true, AppExists: true, FolderExists: true}
	user := existing()
	user.UserName, user.PasswordSame = `CONTOSO\web`, true
	envPath := existing()
	envPath.PhysicalPath = `%SystemDrive%\inetpub\images`
	cases := []struct {
		name  string
		cur   current
		in    map[string]string
		calls []string
		err   string
		out   []string
	}{
		{"create in the root", none, with("physicalPath", `C:\inetpub\images\`),
			[]string{`add //images path=C:\inetpub\images creds=false user=`}, "", []string{`physicalPath]C:\inetpub\images`, "connectAs]pass_through"}},
		{"create in an application with a user", none, with("name", "/assets/img/", "application", "/shop/api/", "physicalPath", `\\files\img`,
			"connectAs", "specific_user", "username", "web@contoso.com", "password", "S3cret!pw"),
			[]string{`add /shop/api/assets/img path=\\files\img creds=true user=web@contoso.com`}, "", []string{"connectAs]specific_user", "username]web@contoso.com"}},
		{"application / is the root", none, with("application", "/", "physicalPath", `C:\x`), []string{`add //images path=C:\x creds=false user=`}, "", nil},
		{"create without a folder", none, with(), nil, "the input physicalPath is needed", nil},
		{"create in a missing folder", current{SiteExists: true, AppExists: true}, with("physicalPath", `C:\x`), nil, "given in the input physicalPath does not exist", nil},
		{"site missing", current{}, with("physicalPath", `C:\x`), nil, "the site Default Web Site given in the input site does not exist", nil},
		{"application missing", current{SiteExists: true}, with("application", "api", "physicalPath", `C:\x`), nil, "the application /api given in the input application does not exist", nil},
		{"already as asked", existing(), with("physicalPath", `c:\Inetpub\IMAGES`, "connectAs", "pass_through"), nil, "",
			[]string{`physicalPath]C:\inetpub\images`, "connectAs]pass_through", "username]"}},
		{"variable path given expanded", envPath, with("physicalPath", `C:\inetpub\images`), nil, "", nil},
		{"new folder", existing(), with("physicalPath", `D:\img`), []string{`set //images path=D:\img creds=false user=`}, "", []string{`physicalPath]D:\img`}},
		{"to a user", existing(), with("connectAs", "specific_user", "username", `.\web`, "password", "pw"),
			[]string{`set //images path= creds=true user=.\web`}, "", []string{`username].\web`}},
		{"same user and password", user, with("connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw"), nil, "", nil},
		{"new password", func() current { c := user; c.PasswordSame = false; return c }(), with("connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw2"),
			[]string{`set //images path= creds=true user=CONTOSO\web`}, "", nil},
		{"back to pass-through", user, with("connectAs", "pass_through"), []string{`set //images path= creds=true user=`}, "", []string{"connectAs]pass_through"}},
		{"remove", existing(), with("state", "absent"), []string{"remove //images path= creds=false user="}, "", nil},
		{"remove when gone", current{SiteExists: true, AppExists: true}, with("state", "absent"), nil, "", nil},
		{"remove when the application is gone", current{SiteExists: true}, with("state", "absent", "application", "api"), nil, "", nil},
		{"remove when the site is gone", current{}, with("state", "absent"), nil, "", nil},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/checkOnly=%v", c.name, checkOnly), func(t *testing.T) {
				log := captureLog(t)
				setInputs(t, c.in)
				f := &fake{cur: c.cur}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) {
						t.Fatalf("err %v, want %q", err, c.err)
					}
					if r.Changed || len(f.calls) > 0 {
						t.Fatalf("changed %v, calls %v after an error", r.Changed, f.calls)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				want := c.calls
				if checkOnly {
					want = nil
				}
				if strings.Join(f.calls, "|") != strings.Join(want, "|") {
					t.Errorf("calls\n %q\nwant\n %q", f.calls, want)
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Errorf("changed %v, want %v", r.Changed, len(c.calls) > 0)
				}
				if checkOnly && len(c.calls) > 0 && !strings.Contains(log.String(), "Would ") {
					t.Errorf("checkOnly did not log Would:\n%s", log)
				}
				for _, o := range c.out {
					k, v, _ := strings.Cut(o, "]")
					if !strings.Contains(log.String(), "variable="+k+";isOutput=true]"+v+"\n") {
						t.Errorf("log lacks the output %q:\n%s", o, log)
					}
				}
				assertNoSecret(t, log.String(), c.in["password"])
			})
		}
	}
}

// TestSecondRun: applying the planned change to the fake leaves nothing for a second run to do.
func TestSecondRun(t *testing.T) {
	captureLog(t)
	setInputs(t, with("application", "api", "physicalPath", `C:\img`, "connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw"))
	f := &fake{cur: current{SiteExists: true, AppExists: true, FolderExists: true}}
	if err := run(&task.Run{}, f); err != nil || len(f.applied) != 1 {
		t.Fatalf("first run: %v, %v", err, f.calls)
	}
	a := f.applied[0]
	f.cur = current{SiteExists: true, AppExists: true, Exists: true, PhysicalPath: a.PhysicalPath, UserName: a.UserName, PasswordSame: a.Password == "pw", FolderExists: true}
	r := &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.applied) != 1 {
		t.Fatalf("second run: %v, changed %v, %v", err, r.Changed, f.calls)
	}
}

// TestQuery: the read gets the password to compare only with specific_user, and a share's folder is not tested.
func TestQuery(t *testing.T) {
	captureLog(t)
	for _, c := range []struct {
		in                  map[string]string
		password, path, app string
	}{
		{with("connectAs", "specific_user", "username", "web", "password", "pw", "physicalPath", `C:\a`, "application", "api"), "pw", `C:\a`, "/api"},
		{with("physicalPath", `\\srv\share\a`), "", "", "/"},
		{with("connectAs", "pass_through"), "", "", "/"},
	} {
		setInputs(t, c.in)
		f := &fake{cur: existing()}
		run(&task.Run{CheckOnly: true}, f)
		if len(f.queries) != 1 || f.queries[0].Password != c.password || f.queries[0].PhysicalPath != c.path || f.queries[0].Application != c.app || f.queries[0].Path != "/images" {
			t.Errorf("%v: queries %+v", c.in, f.queries)
		}
	}
}

func TestRoleErrorStopsBeforeRead(t *testing.T) {
	captureLog(t)
	setInputs(t, with("physicalPath", `C:\x`))
	f := &fake{roleErr: errors.New(iis.NotInstalled)}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || len(f.queries) > 0 {
		t.Fatalf("err %v, queries %v", err, f.queries)
	}
}

func TestOtherOS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the real server is not called from tests")
	}
	captureLog(t)
	setInputs(t, with())
	if err := run(&task.Run{CheckOnly: true}, open()); err != errWindowsOnly {
		t.Fatalf("err %v", err)
	}
}

// assertNoSecret: the password appears only inside the setsecret line that masks it, which comes first.
func assertNoSecret(t *testing.T, log, password string) {
	t.Helper()
	if password == "" {
		return
	}
	lines := strings.Split(log, "\n")
	if !strings.HasPrefix(lines[0], "##mz[task.setsecret]") {
		t.Errorf("the first log line is not the mask: %q", lines[0])
	}
	for _, line := range lines {
		if strings.Contains(line, password) && !strings.HasPrefix(line, "##mz[task.setsecret]") {
			t.Errorf("the password reached the log: %q", line)
		}
	}
}
