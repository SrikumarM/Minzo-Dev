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
	f.calls = append(f.calls, fmt.Sprintf("%s %s path=%s pool=%s creds=%v user=%s", c.Action, c.Path, c.PhysicalPath, c.ApplicationPool, c.SetCredentials, c.UserName))
	return nil
}

var inputNames = []string{"name", "site", "state", "physicalPath", "applicationPool", "connectAs", "username", "password"}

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

func with(base map[string]string, kv ...string) map[string]string {
	m := map[string]string{"name": "api", "site": "Default Web Site"}
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// existing is /api at C:\inetpub\api in the pool AppPool1, pass-through.
func existing() current {
	return current{SiteExists: true, Exists: true, ApplicationPool: "AppPool1", DefaultPool: "DefaultAppPool",
		PhysicalPath: `C:\inetpub\api`, ExpandedPath: `C:\inetpub\api`, FolderExists: true, PoolExists: true}
}

func TestRun(t *testing.T) {
	noApp := current{SiteExists: true, DefaultPool: "DefaultAppPool", FolderExists: true, PoolExists: true}
	user := existing()
	user.UserName, user.PasswordSame = `CONTOSO\web`, true
	envPath := existing()
	envPath.PhysicalPath = `%SystemDrive%\inetpub\api`
	cases := []struct {
		name  string
		cur   current
		in    map[string]string
		calls []string
		err   string
		out   []string
	}{
		{"create", noApp, with(nil, "physicalPath", `C:\inetpub\api\`),
			[]string{`add /api path=C:\inetpub\api pool= creds=false user=`}, "",
			[]string{`physicalPath]C:\inetpub\api`, "applicationPool]DefaultAppPool", "connectAs]pass_through"}},
		{"create with pool and user", noApp, with(nil, "name", "/shop/api/", "physicalPath", `\\files\web\api`, "applicationPool", "Shop",
			"connectAs", "specific_user", "username", `CONTOSO\web`, "password", "S3cret!pw"),
			[]string{`add /shop/api path=\\files\web\api pool=Shop creds=true user=CONTOSO\web`}, "",
			[]string{"applicationPool]Shop", "connectAs]specific_user", `username]CONTOSO\web`}},
		{"create with pass-through", noApp, with(nil, "physicalPath", `C:\inetpub\api`, "connectAs", "pass_through"),
			[]string{`add /api path=C:\inetpub\api pool= creds=false user=`}, "", nil},
		{"create without a folder", noApp, with(nil), nil, "the input physicalPath is needed", nil},
		{"create in a missing folder", current{SiteExists: true, PoolExists: true}, with(nil, "physicalPath", `C:\inetpub\api`),
			nil, "does not exist; create it first", nil},
		{"create on a share does not test the folder", current{SiteExists: true}, with(nil, "physicalPath", `\\files\web\api`),
			[]string{`add /api path=\\files\web\api pool= creds=false user=`}, "", nil},
		{"create in a missing pool", current{SiteExists: true, FolderExists: true}, with(nil, "physicalPath", `C:\x`, "applicationPool", "Nope"),
			nil, "the application pool Nope given in the input applicationPool does not exist", nil},
		{"site missing", current{}, with(nil, "physicalPath", `C:\x`), nil, "the site Default Web Site given in the input site does not exist", nil},
		{"already as asked", existing(), with(nil, "physicalPath", `c:\INETPUB\api\`, "applicationPool", "apppool1", "connectAs", "pass_through"),
			nil, "", []string{`physicalPath]C:\inetpub\api`, "applicationPool]AppPool1", "connectAs]pass_through", "username]"}},
		{"only the name given", existing(), with(nil), nil, "", []string{"applicationPool]AppPool1"}},
		{"path given with its variable expanded", envPath, with(nil, "physicalPath", `C:\inetpub\api`), nil, "", nil},
		{"variable path given as stored", envPath, with(nil, "physicalPath", `%SystemDrive%\inetpub\api`), nil, "", nil},
		{"new folder", existing(), with(nil, "physicalPath", `D:\web\api`),
			[]string{`set /api path=D:\web\api pool= creds=false user=`}, "", []string{`physicalPath]D:\web\api`}},
		{"new folder missing", func() current { c := existing(); c.FolderExists = false; return c }(), with(nil, "physicalPath", `D:\web\api`),
			nil, "the folder D:\\web\\api given in the input physicalPath does not exist", nil},
		{"same folder missing is fine", func() current { c := existing(); c.FolderExists = false; return c }(), with(nil, "physicalPath", `C:\inetpub\api`),
			nil, "", nil},
		{"new pool", existing(), with(nil, "applicationPool", "Shop"), []string{`set /api path= pool=Shop creds=false user=`}, "", []string{"applicationPool]Shop"}},
		{"pool from the site default", func() current { c := existing(); c.ApplicationPool = ""; return c }(), with(nil, "applicationPool", "DefaultAppPool"),
			nil, "", []string{"applicationPool]DefaultAppPool"}},
		{"to a user", existing(), with(nil, "connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw1"),
			[]string{`set /api path= pool= creds=true user=CONTOSO\web`}, "", []string{"connectAs]specific_user"}},
		{"same user and password", user, with(nil, "connectAs", "specific_user", "username", `contoso\WEB`, "password", "pw1"), nil, "", nil},
		{"same user new password", func() current { c := user; c.PasswordSame = false; return c }(),
			with(nil, "connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw2"),
			[]string{`set /api path= pool= creds=true user=CONTOSO\web`}, "", nil},
		{"back to pass-through", user, with(nil, "connectAs", "pass_through"),
			[]string{`set /api path= pool= creds=true user=`}, "", []string{"connectAs]pass_through", "username]\n"}},
		{"connectAs left keeps the user", user, with(nil), nil, "", []string{`username]CONTOSO\web`}},
		{"remove", existing(), with(nil, "state", "absent"), []string{"remove /api path= pool= creds=false user="}, "", nil},
		{"remove when gone", current{SiteExists: true}, with(nil, "state", "absent"), nil, "", nil},
		{"remove when the site is gone", current{}, with(nil, "state", "Absent"), nil, "", nil},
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
					k, v, _ := strings.Cut(strings.TrimSuffix(o, "\n"), "]")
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
	in := with(nil, "physicalPath", `C:\inetpub\api`, "applicationPool", "Shop", "connectAs", "specific_user", "username", `CONTOSO\web`, "password", "pw")
	setInputs(t, in)
	f := &fake{cur: current{SiteExists: true, FolderExists: true, PoolExists: true, DefaultPool: "DefaultAppPool"}}
	if err := run(&task.Run{}, f); err != nil || len(f.applied) != 1 {
		t.Fatalf("first run: %v, %v", err, f.calls)
	}
	a := f.applied[0]
	f.cur = current{SiteExists: true, Exists: true, ApplicationPool: a.ApplicationPool, PhysicalPath: a.PhysicalPath, UserName: a.UserName,
		PasswordSame: a.Password == "pw", FolderExists: true, PoolExists: true}
	r := &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.applied) != 1 {
		t.Fatalf("second run: %v, changed %v, %v", err, r.Changed, f.calls)
	}
}

// TestQuery: the read gets the password to compare only with specific_user, and a share's folder is not tested.
func TestQuery(t *testing.T) {
	captureLog(t)
	for _, c := range []struct {
		in             map[string]string
		password, path string
	}{
		{with(nil, "connectAs", "specific_user", "username", "web", "password", "pw", "physicalPath", `C:\a`), "pw", `C:\a`},
		{with(nil, "physicalPath", `\\srv\share\a`), "", ""},
		{with(nil, "connectAs", "pass_through"), "", ""},
	} {
		setInputs(t, c.in)
		f := &fake{cur: existing()}
		run(&task.Run{CheckOnly: true}, f)
		if len(f.queries) != 1 || f.queries[0].Password != c.password || f.queries[0].PhysicalPath != c.path || f.queries[0].Path != "/api" {
			t.Errorf("%v: queries %+v", c.in, f.queries)
		}
	}
}

func TestRoleErrorStopsBeforeRead(t *testing.T) {
	captureLog(t)
	setInputs(t, with(nil, "physicalPath", `C:\x`))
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
	setInputs(t, with(nil))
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
