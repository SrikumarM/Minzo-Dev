// SPDX-License-Identifier: Apache-2.0

package dnffake

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Base is a valid set of inputs that the invalid cases change one or two of.
var Base = map[string]string{"NAME": "zsh", "STATE": "latest", "ENABLEREPO": "fedora", "LOCKTIMEOUT": "30"}

// Bools are the boolean inputs of both tasks.
var Bools = []string{"autoremove", "skipBroken", "updateCache", "updateOnly", "security", "bugfix", "disableGpgCheck", "allowDowngrade",
	"downloadOnly", "allowerasing", "cacheonly", "diff", "installWeakDeps", "sslverify", "validateCerts", "best", "nobest"}

// InvalidCases are the bad inputs both tasks refuse before they change anything.
func InvalidCases(backends bool) []negtest.Case {
	w := func(kv ...string) map[string]string { return negtest.With(Base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "input name is required"},
		{"name spaces", w("NAME", "   "), "input name is required"},
		{"name only a newline", w("NAME", "\n"), "input name is required"},
		{"name only commas", w("NAME", " , ,\n"), "input name is required"},
		{"name with a space", w("NAME", "my pkg"), "input name"},
		{"one bad name among good", w("NAME", "git, curl;echo INJECTED"), "input name"},
		{"relative path", w("NAME", "./foo.rpm"), "input name"},
		{"dot dot", w("NAME", "../evil"), "input name"},
		{"path in a name", w("NAME", "foo/bar"), "input name"},
		{"root folder", w("NAME", "/"), "input name"},
		{"unclean path", w("NAME", "/usr/../etc/shadow"), "input name"},
		{"trailing slash", w("NAME", "/usr/bin/"), "input name"},
		{"missing rpm file", w("NAME", "/nope/nope.rpm"), "does not exist"},
		{"ftp URL", w("NAME", "ftp://example.test/x.rpm"), "input name"},
		{"plain http URL", w("NAME", "http://example.test/x.rpm"), "plain http URL"},
		{"plain http URL, upper case", w("NAME", "HTTP://example.test/x.rpm"), "plain http URL"},
		{"file URL", w("NAME", "file:///etc/x.rpm"), "input name"},
		{"URL not an rpm", w("NAME", "https://example.test/x.sh"), "input name"},
		{"URL with a user", w("NAME", "https://u:p@example.test/x.rpm"), "input name"},
		{"URL with a query", w("NAME", "https://example.test/x.rpm?a=1"), "input name"},
		{"URL with a space", w("NAME", "https://example.test/a b.rpm"), "input name"},
		{"group alone", w("NAME", "@"), "input name"},
		{"group starting with a dash", w("NAME", "@-x"), "input name"},
		{"group injection", w("NAME", "@dev;echo INJECTED"), "input name"},
		{"module injection", w("NAME", "@nodejs:20;x"), "input name"},
		{"comparison without a version", w("NAME", "curl >= "), "input name"},
		{"comparison bad version", w("NAME", "curl >= -1"), "input name"},
		{"comparison two operators", w("NAME", "curl >= 1 < 2"), "input name"},
		{"too long", w("NAME", strings.Repeat("a", 1100)), "input name"},
		{"star with present", w("STATE", "present", "NAME", "*"), "input name *"},
		{"star among names", w("NAME", "*, git"), "input name *"},
		{"state unknown", w("STATE", "purged"), "input state"},
		{"state injection", w("STATE", "latest;echo INJECTED"), "input state"},
		{"lockTimeout word", w("LOCKTIMEOUT", "abc"), "input lockTimeout"},
		{"lockTimeout negative", w("LOCKTIMEOUT", "-1"), "input lockTimeout"},
		{"lockTimeout huge", w("LOCKTIMEOUT", "99999999999999999999"), "input lockTimeout"},
		{"lockTimeout too long", w("LOCKTIMEOUT", "90000"), "input lockTimeout"},
		{"lockTimeout fraction", w("LOCKTIMEOUT", "1.5"), "input lockTimeout"},
		{"repo with a space", w("ENABLEREPO", "my repo"), "input enablerepo"},
		{"repo option", w("DISABLEREPO", "-x"), "input disablerepo"},
		{"exclude path", w("EXCLUDE", "/etc/passwd"), "input exclude"},
		{"plugin injection", w("ENABLEPLUGIN", "a;b"), "input enablePlugin"},
		{"plugin option", w("DISABLEPLUGIN", "--x"), "input disablePlugin"},
		{"disableExcludes glob", w("DISABLEEXCLUDES", "*"), "input disableExcludes"},
		{"disableExcludes option", w("DISABLEEXCLUDES", "-x"), "input disableExcludes"},
		{"releasever option", w("RELEASEVER", "-1"), "input releasever"},
		{"releasever injection", w("RELEASEVER", "41;x"), "input releasever"},
		{"installroot relative", w("INSTALLROOT", "sysroot"), "input installroot"},
		{"installroot dot dot", w("INSTALLROOT", "/mnt/../etc"), "input installroot"},
		{"installroot missing", w("INSTALLROOT", "{dir}/nope"), "input installroot"},
		{"installroot a file", w("INSTALLROOT", "/etc/hostname"), "input installroot"},
		{"confFile relative", w("CONFFILE", "dnf.conf"), "input confFile"},
		{"confFile root", w("CONFFILE", "/"), "input confFile"},
		{"confFile missing", w("CONFFILE", "{dir}/nope.conf"), "input confFile"},
		{"confFile a folder", w("CONFFILE", "{dir}"), "input confFile"},
		{"downloadDir relative", w("DOWNLOADONLY", "true", "DOWNLOADDIR", "rpms"), "input downloadDir"},
		{"downloadDir root", w("DOWNLOADONLY", "true", "DOWNLOADDIR", "/"), "input downloadDir"},
		{"downloadDir without downloadOnly", w("DOWNLOADDIR", "/var/tmp"), "downloadDir is only used with downloadOnly"},
		{"name and list", w("LIST", "installed"), "name and list"},
		{"list unknown", w("NAME", "", "LIST", "everything else"), "input list"},
		{"list option", w("NAME", "", "LIST", "-x"), "input list"},
		{"list two lines", w("NAME", "", "LIST", "a\nb"), "input list"},
		{"best and nobest both on", w("BEST", "true", "NOBEST", "true"), "best and nobest"},
		{"best and nobest both off", w("BEST", "false", "NOBEST", "false"), "best and nobest"},
		{"autoremove with latest", w("AUTOREMOVE", "true"), "autoremove goes with state absent"},
		{"autoremove with present", w("AUTOREMOVE", "true", "STATE", "present"), "autoremove goes with state absent"},
		{"updateCache with cacheonly", w("UPDATECACHE", "true", "CACHEONLY", "true"), "updateCache and cacheonly"},
		{"downloadOnly with absent", w("DOWNLOADONLY", "true", "STATE", "absent"), "downloadOnly goes with"},
		{"security with present", w("SECURITY", "true", "STATE", "present"), "go with state latest"},
		{"updateOnly with absent", w("UPDATEONLY", "true", "STATE", "absent"), "go with state latest"},
	}
	for _, b := range Bools {
		cases = append(cases, negtest.Case{Name: b + " yes", In: w(task.EnvName(b), "yes"), Want: "input " + b + " is \"yes\", not true or false"},
			negtest.Case{Name: b + " 1", In: w(task.EnvName(b), "1"), Want: "input " + b + " is \"1\""})
	}
	if backends {
		cases = append(cases, negtest.Case{Name: "useBackend unknown", In: w("USEBACKEND", "dnf6"), Want: "input useBackend"},
			negtest.Case{Name: "useBackend injection", In: w("USEBACKEND", "dnf;x"), Want: "input useBackend"})
	} else {
		cases = append(cases, negtest.Case{Name: "module with dnf5", In: w("NAME", "@nodejs:20"), Want: "dnf5 does not install modules"})
	}
	cases = append(cases, negtest.Inject("NAME", Base, "input name")...)
	cases = append(cases, negtest.Inject("ENABLEREPO", Base, "input enablerepo")...)
	cases = append(cases, negtest.Inject("EXCLUDE", Base, "input exclude")...)
	cases = append(cases, negtest.Inject("RELEASEVER", Base, "input releasever")...)
	cases = append(cases, negtest.Inject("INSTALLROOT", Base, "input installroot")...)
	cases = append(cases, negtest.Inject("DISABLEEXCLUDES", Base, "input disableExcludes")...)
	return cases
}

// Machine is a root machine with dnf 4 or dnf5 where git and curl are installed and git has an update.
func Machine(dnf5 bool) *Fake {
	tools := map[string]string{"dnf": "4.14.0"}
	if dnf5 {
		tools = map[string]string{"dnf5": "dnf5 version 5.2.8.1", "dnf": "dnf5 version 5.2.8.1"}
	}
	return &Fake{Tools: tools, Root: true, Updates: []string{"git"}, Unneeded: []string{"libfoo"},
		Installed: map[string][]string{"git": {"0:2.47.1-1.fc41"}, "curl": {"0:8.6.0-1.fc41"}}}
}

// RunInvalid runs InvalidCases against one task.
func RunInvalid(t *testing.T, o dnfcore.Options, dnf5 bool) {
	negtest.Run(t, InvalidCases(o.Backends), func(t *testing.T, dir string) (string, negtest.Try) {
		f := Machine(dnf5)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := dnfcore.Run(r, f.System(), o)
			return r.Changed, f.Calls, err
		}
	})
}

// FuzzOne runs the task once on fuzzed inputs: it must not panic, and after an error, or in a check,
// nothing has changed.
func FuzzOne(t *testing.T, o dnfcore.Options, dnf5 bool, name, state, list, repo, lock, flags string) {
	task.Out = io.Discard
	in := map[string]string{"NAME": name, "STATE": state, "LIST": list, "ENABLEREPO": repo, "LOCKTIMEOUT": lock}
	// flags turns booleans on or gives them odd values: one byte per boolean input.
	for i, b := range Bools {
		if i >= len(flags) {
			break
		}
		switch flags[i] % 4 {
		case 1:
			in[task.EnvName(b)] = "true"
		case 2:
			in[task.EnvName(b)] = "false"
		case 3:
			in[task.EnvName(b)] = string(flags[i])
		}
	}
	env := func(k string) string {
		if k == "MZ_TEMP" {
			return k
		}
		return "INPUT_" + k
	}
	defer func() {
		for k := range in {
			os.Unsetenv(env(k))
		}
	}()
	in["MZ_TEMP"] = t.TempDir() // set with the inputs, without the INPUT_ prefix
	for k, v := range in {
		if err := os.Setenv(env(k), v); err != nil {
			return // the environment cannot hold a NUL byte, so the agent never passes one
		}
	}
	f := Machine(dnf5)
	f.Root = len(flags)%2 == 0
	for _, checkOnly := range []bool{true, false} {
		f.Calls = nil
		r := &task.Run{CheckOnly: checkOnly}
		err := dnfcore.Run(r, f.System(), o)
		// A metadata refresh changes no package; every other call is a change. The fake's changes never
		// fail, so every error comes before the first change.
		var changes []string
		for _, c := range f.Calls {
			if !strings.HasSuffix(c, " makecache") {
				changes = append(changes, c)
			}
		}
		if err != nil && len(changes) != 0 {
			t.Fatalf("calls %q after error %v", changes, err)
		}
		if checkOnly && len(f.Calls) != 0 {
			t.Fatalf("checkOnly made calls %q", f.Calls)
		}
		if err == nil && !checkOnly && len(changes) > 0 && !r.Changed {
			t.Fatalf("calls %q but changed is false", changes)
		}
	}
}
