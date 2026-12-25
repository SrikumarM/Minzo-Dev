// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

func invalidCases() []negtest.Case {
	base := map[string]string{"NAME": "curl", "STATE": "present", "UPDATECACHE": "true", "AUTOREMOVE": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	// none is base with nothing to do, before kv.
	none := func(kv ...string) map[string]string {
		return negtest.With(base, append([]string{"NAME", "", "UPDATECACHE", "", "AUTOREMOVE", ""}, kv...)...)
	}
	cases := []negtest.Case{
		{"nothing to do", none(), "give name"},
		{"name spaces only", none("NAME", "   "), "give name"},
		{"name newline only", none("NAME", "\n"), "give name"},
		{"name commas only", none("NAME", " , ,\n"), "give name"},
		{"upgrade no alone", none("UPGRADE", "no"), "give name"},
		{"a name with a space", w("NAME", "my pkg"), "input name"},
		{"one bad name among good", w("NAME", "git, curl;echo INJECTED"), "input name"},
		{"a path", w("NAME", "/tmp/evil.deb"), "input name"},
		{"dot dot", w("NAME", "../evil"), "input name"},
		{"a dot", w("NAME", "."), "input name"},
		{"an empty version", w("NAME", "curl="), "input name"},
		{"a version not starting with a digit", w("NAME", "curl=abc"), "input name"},
		{"a version with a space", w("NAME", "curl=1 2"), "input name"},
		{"a version option", w("NAME", "curl=-1"), "input name"},
		{"an empty architecture", w("NAME", "curl:"), "input name"},
		{"an upper-case architecture", w("NAME", "curl:AMD64"), "input name"},
		{"two colons", w("NAME", "curl:amd64:i386"), "input name"},
		{"an empty name", w("NAME", "=1.0"), "input name"},
		// apt-get install -- libsemanage-common- removes libsemanage-common and passwd.
		{"a name ending in a dash", w("NAME", "libsemanage-common-"), "ends in -"},
		{"an arch ending in a dash", w("NAME", "curl:amd64-"), "ends in -"},
		{"a version ending in a dash", w("NAME", "curl=8.1-"), "ends in -"},
		{"a pattern ending in a dash", w("NAME", "lib*-"), "ends in -"},
		{"a pattern with a version", w("NAME", "lib*=1.0"), "input name"},
		{"a broken pattern", w("NAME", "lib[abc"), "input name"},
		{"at least a pattern", w("NAME", "curl>=1.*"), "input name"},
		{"latest with a pin", w("NAME", "curl=8.1", "STATE", "latest"), "state latest"},
		{"build-dep with a version", w("NAME", "curl=8.1", "STATE", "build-dep"), "build-dep"},
		{"build-dep with an arch", w("NAME", "curl:i386", "STATE", "build-dep"), "build-dep"},
		{"build-dep without names", none("STATE", "build-dep", "AUTOREMOVE", "true"), "input name is required"},
		{"state unknown", w("STATE", "removed"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"upgrade unknown", w("NAME", "", "UPGRADE", "maybe"), "input upgrade"},
		{"name and upgrade", w("UPGRADE", "dist"), "name and upgrade"},
		{"failOnAutoremove with absent", w("STATE", "absent", "AUTOREMOVE", "", "FAILONAUTOREMOVE", "true"), "failOnAutoremove"},
		{"failOnAutoremove with autoremove", w("FAILONAUTOREMOVE", "true"), "failOnAutoremove"},
		{"cacheValidTime letters", w("CACHEVALIDTIME", "abc"), "input cacheValidTime"},
		{"cacheValidTime negative", w("CACHEVALIDTIME", "-1"), "input cacheValidTime"},
		{"cacheValidTime huge", w("CACHEVALIDTIME", "99999999999999999999"), "input cacheValidTime"},
		{"cacheValidTime too long", w("CACHEVALIDTIME", "999999999"), "input cacheValidTime"},
		{"retries zero", w("UPDATECACHERETRIES", "0"), "input updateCacheRetries"},
		{"retries too many", w("UPDATECACHERETRIES", "101"), "input updateCacheRetries"},
		{"retries float", w("UPDATECACHERETRIES", "1.5"), "input updateCacheRetries"},
		{"max delay negative", w("UPDATECACHERETRYMAXDELAY", "-1"), "input updateCacheRetryMaxDelay"},
		{"lockTimeout negative", w("LOCKTIMEOUT", "-5"), "input lockTimeout"},
		{"lockTimeout letters", w("LOCKTIMEOUT", "soon"), "input lockTimeout"},
		{"policyRcD too big", w("POLICYRCD", "256"), "input policyRcD"},
		{"policyRcD negative", w("POLICYRCD", "-1"), "input policyRcD"},
		{"policyRcD letters", w("POLICYRCD", "deny"), "input policyRcD"},
		{"release with a space", w("DEFAULTRELEASE", "trixie backports"), "input defaultRelease"},
		{"release as an option", w("DEFAULTRELEASE", "-t"), "input defaultRelease"},
		{"dpkg option with dashes", w("DPKGOPTIONS", "--force-all"), "input dpkgOptions"},
		{"dpkg option with a space", w("DPKGOPTIONS", "force-confold force-all"), "input dpkgOptions"},
		{"dpkg option on two lines", w("DPKGOPTIONS", "force-confold\nforce-all"), "input dpkgOptions"},
		{"dpkg option upper case", w("DPKGOPTIONS", "Force-confold"), "input dpkgOptions"},
		{"deb not a deb", none("DEB", "evil.sh"), "input deb"},
		{"deb root", none("DEB", "/"), "input deb"},
		{"deb dot dot", none("DEB", ".."), "input deb"},
		{"deb missing", none("DEB", "../missing.deb"), "input deb"},
		{"deb a folder", none("DEB", "{dir}/folder.deb"), "input deb"},
		{"deb ftp", none("DEB", "ftp://example.com/x.deb"), "input deb"},
		{"deb plain http", none("DEB", "http://example.com/x.deb"), "input deb is a plain http URL"},
		{"deb plain http, upper case", none("DEB", "HTTP://example.com/x.deb"), "input deb is a plain http URL"},
		{"deb file URL", none("DEB", "file:///etc/passwd.deb"), "input deb"},
		{"deb URL without a host", none("DEB", "https:///x.deb"), "input deb"},
		{"deb on two lines", none("DEB", "{dir}/ok.deb\n/etc/x.deb"), "input deb"},
		{"deb and name", w("DEB", "{dir}/ok.deb"), "deb and name"},
		{"deb and upgrade", none("DEB", "{dir}/ok.deb", "UPGRADE", "full"), "deb and upgrade"},
		{"deb and absent", none("DEB", "{dir}/ok.deb", "STATE", "absent"), "state present"},
	}
	for _, b := range []string{"updateCache", "purge", "autoremove", "autoclean", "clean", "allowDowngrade", "allowChangeHeldPackages",
		"allowUnauthenticated", "force", "onlyUpgrade", "failOnAutoremove", "diff", "installRecommends"} {
		for _, v := range []string{"yes", "1", "maybe"} {
			cases = append(cases, negtest.Case{Name: b + " " + v, In: w(task.EnvName(b), v), Want: "the input " + b + " is \"" + v + "\""})
		}
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("DEFAULTRELEASE", base, "input defaultRelease")...)
	cases = append(cases, negtest.Inject("DPKGOPTIONS", base, "input dpkgOptions")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	cases = append(cases, negtest.Inject("UPGRADE", base, "input upgrade")...)
	cases = append(cases, negtest.Inject("POLICYRCD", base, "input policyRcD")...)
	return append(cases, negtest.Inject("DEB", none(), "input deb")...)
}

// prepare makes the fake machine for one case: a dpkg database, apt answers that would change packages,
// root, and a .deb file and a folder named like one in the sandbox.
func prepare(t *testing.T, dir string) (*fake, error) {
	if err := os.WriteFile(filepath.Join(dir, "ok.deb"), []byte("x"), 0o644); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.deb"), 0o755); err != nil {
		return nil, err
	}
	return &fake{t: t, fsRoot: dir, db: dbLine("git", "amd64", "1", inst, ""),
		sim:     map[string]string{"install": "Inst curl (1 x [amd64])\n", "autoremove": "Remv old [1]\n", "remove": "Remv git [1]\n"},
		answers: map[string]string{"dpkg-deb --field": "Package: x\nVersion: 1\nArchitecture: all\n"}}, nil
}

// Every bad input fails before anything runs: the fake would answer every simulation with a change.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
		f, err := prepare(t, dir)
		if err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.system())
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on any inputs: it never panics, and an error leaves no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("curl, git=1.0, libc6:i386, php*", "present", "", "", "stable", "force-confold", "0", "101")
	f.Add("", "", "pkg.deb", "", "", "", "", "")
	f.Add("", "", "", "dist", "", "", "3600", "")
	for _, c := range invalidCases() {
		f.Add(c.In["NAME"], c.In["STATE"], c.In["DEB"], c.In["UPGRADE"], c.In["DEFAULTRELEASE"], c.In["DPKGOPTIONS"], c.In["CACHEVALIDTIME"], c.In["POLICYRCD"])
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, name, state, deb, upgrade, release, dpkgOpts, cacheValid, policy string) {
		dir := t.TempDir()
		t.Chdir(dir)
		for k, v := range map[string]string{"NAME": name, "STATE": state, "DEB": deb, "UPGRADE": upgrade, "DEFAULTRELEASE": release,
			"DPKGOPTIONS": dpkgOpts, "CACHEVALIDTIME": cacheValid, "POLICYRCD": policy} {
			if strings.ContainsRune(v, 0) || os.Setenv("INPUT_"+k, v) != nil {
				t.Skip("the environment cannot hold this value")
			}
			t.Setenv("INPUT_"+k, v)
		}
		fk, err := prepare(t, dir)
		if err != nil {
			t.Fatal(err)
		}
		fk.answers["apt-cache pkgnames"] = "php8.4-cli\n"
		fk.answers["apt-cache madison"] = " git | 1.0 | http://x trixie/main amd64 Packages\n"
		fk.answers["apt-cache policy"] = "  Candidate: 2.0\n"
		r := &task.Run{}
		if err := run(r, fk.system()); err != nil && len(fk.calls) != 0 {
			t.Errorf("error %v after calls %q", err, fk.calls)
		}
		for _, c := range fk.calls {
			_, after, _ := strings.Cut(c, " -- ")
			for _, a := range strings.Fields(after) {
				if strings.HasPrefix(a, "-") {
					t.Errorf("a target starting with - reached apt-get: %q", c)
				}
			}
		}
	})
}
