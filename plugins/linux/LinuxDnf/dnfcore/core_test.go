// SPDX-License-Identifier: Apache-2.0

package dnfcore_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore"
	"minzo.dev/plugins/linux/LinuxDnf/dnfcore/dnffake"
)

var (
	dnf4      = map[string]string{"dnf": "4.14.0\n  Installed: dnf-0:4.14.0-9.el9.noarch"}
	dnf5      = map[string]string{"dnf5": "dnf5 version 5.2.8.1", "dnf": "dnf5 version 5.2.8.1"}
	linuxDnf  = dnfcore.Options{Task: "LinuxDnf", Backends: true}
	linuxDnf5 = dnfcore.Options{Task: "LinuxDnf5"}
)

// machine is a Fedora-like fake as root with git and curl 8.6.0 installed.
func machine(tools map[string]string) *dnffake.Fake {
	return &dnffake.Fake{Tools: tools, Root: true, Installed: map[string][]string{
		"git": {"0:2.47.1-1.fc41"}, "curl": {"0:8.6.0-1.fc41"},
	}}
}

// try sets the inputs and runs the task once, returning the run, its error and the log.
func try(t *testing.T, f *dnffake.Fake, o dnfcore.Options, checkOnly bool, kv ...string) (*task.Run, string, error) {
	t.Helper()
	var log bytes.Buffer
	task.Out = &log
	t.Cleanup(func() { task.Out = io.Discard })
	t.Setenv("MZ_TEMP", t.TempDir())
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := dnfcore.Run(r, f.System(), o)
	return r, log.String(), err
}

func TestRun(t *testing.T) {
	rpmFile := filepath.Join(t.TempDir(), "foo-1.0-1.x86_64.rpm")
	if err := os.WriteFile(rpmFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		tools   map[string]string
		setup   func(f *dnffake.Fake)
		in      []string
		calls   string
		changed bool
	}{
		{"install the missing one", dnf4, nil, []string{"NAME", "git, curl, zsh"}, "dnf -y install -- zsh", true},
		{"all installed", dnf4, nil, []string{"NAME", "git\ncurl"}, "", false},
		{"installed spelled with arch", dnf4, nil, []string{"NAME", "curl.x86_64"}, "", false},
		{"provided by another package", dnf4, func(f *dnffake.Fake) { f.Provides = map[string]string{"webserver": "git"} },
			[]string{"NAME", "webserver"}, "", false},
		{"state installed is present", dnf4, nil, []string{"NAME", "zsh", "STATE", "installed"}, "dnf -y install -- zsh", true},
		{"absent removes real names only", dnf4, func(f *dnffake.Fake) { f.Provides = map[string]string{"webserver": "curl"} },
			[]string{"NAME", "git, webserver", "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- git", true},
		{"state removed is absent", dnf4, nil, []string{"NAME", "git", "STATE", "removed"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- git", true},
		{"absent and none installed", dnf4, nil, []string{"NAME", "zsh", "STATE", "absent"}, "", false},
		{"absent glob", dnf4, nil, []string{"NAME", "cu*", "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- cu*", true},
		{"present glob installed", dnf4, nil, []string{"NAME", "g?t"}, "", false},
		{"present glob missing", dnf4, nil, []string{"NAME", "zs*"}, "dnf -y install -- zs*", true},
		{"latest upgrades", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "git, curl", "STATE", "latest"}, "dnf -y upgrade -- git", true},
		{"latest newest already", dnf4, nil, []string{"NAME", "git, curl", "STATE", "latest"}, "", false},
		{"latest installs and upgrades", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "git, zsh", "STATE", "latest"}, "dnf -y install -- zsh|dnf -y upgrade -- git", true},
		{"latest updateOnly installs nothing", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "git, zsh", "STATE", "latest", "UPDATEONLY", "true"}, "dnf -y upgrade -- git", true},
		{"latest security only", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git", "curl"}; f.Security = []string{"curl"} },
			[]string{"NAME", "git, curl", "STATE", "latest", "SECURITY", "true"}, "dnf -y upgrade --security -- curl", true},
		{"latest bugfix", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "git", "STATE", "latest", "BUGFIX", "true"}, "dnf -y upgrade --bugfix -- git", true},
		{"latest of a provide upgrades the provider", dnf4, func(f *dnffake.Fake) {
			f.Provides = map[string]string{"webserver": "git"}
			f.Updates = []string{"git"}
		}, []string{"NAME", "webserver", "STATE", "latest"}, "dnf -y upgrade -- git", true},
		{"star upgrades everything", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "*", "STATE", "latest"}, "dnf -y upgrade", true},
		{"star with nothing to upgrade", dnf4, nil, []string{"NAME", "*", "STATE", "latest"}, "", false},
		{"newer installed stays without allowDowngrade", dnf4, nil, []string{"NAME", "curl-8.2.0"}, "", false},
		{"allowDowngrade downgrades", dnf4, nil, []string{"NAME", "curl-8.2.0", "ALLOWDOWNGRADE", "true"}, "dnf -y install -- curl-8.2.0", true},
		{"older installed is upgraded to the version", dnf4, nil, []string{"NAME", "curl-9.0-1.fc41"}, "dnf -y install -- curl-9.0-1.fc41", true},
		{"the version asked for is installed", dnf4, nil, []string{"NAME", "curl-8.6.0"}, "", false},
		{"latest leaves a pinned version", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"curl"} },
			[]string{"NAME", "curl-8.6.0", "STATE", "latest"}, "", false},
		{"compare satisfied", dnf4, nil, []string{"NAME", "curl >= 8.0"}, "", false},
		{"compare without spaces", dnf4, nil, []string{"NAME", "curl>=9"}, "dnf -y install -- curl >= 9", true},
		{"compare not installed", dnf4, nil, []string{"NAME", "zsh >= 5"}, "dnf -y install -- zsh >= 5", true},
		{"compare upper bound and newer installed", dnf4, nil, []string{"NAME", "curl < 8"}, "", false},
		{"compare latest upgrades", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"curl"} },
			[]string{"NAME", "curl >= 8", "STATE", "latest"}, "dnf -y upgrade -- curl", true},
		{"compare absent", dnf4, nil, []string{"NAME", "curl >= 8", "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- curl-8.6.0-1.fc41", true},
		{"compare absent keeps the versions that do not match", dnf4, func(f *dnffake.Fake) {
			f.Installed["kernel"] = []string{"0:5.14.0-1.el9", "0:6.1.0-1.el9", "0:5.15.0-2.el9"}
		}, []string{"NAME", "kernel < 6.0", "STATE", "absent"},
			"dnf -y remove --setopt=clean_requirements_on_remove=False -- kernel-5.14.0-1.el9 kernel-5.15.0-2.el9", true},
		{"compare absent not matching", dnf4, nil, []string{"NAME", "curl >= 9", "STATE", "absent"}, "", false},
		{"path provided", dnf4, func(f *dnffake.Fake) { f.Provides = map[string]string{"/usr/bin/git": "git"} },
			[]string{"NAME", "/usr/bin/git"}, "", false},
		{"path not provided", dnf4, nil, []string{"NAME", "/usr/bin/cowsay"}, "dnf -y install -- /usr/bin/cowsay", true},
		{"path absent removes its package", dnf4, func(f *dnffake.Fake) { f.Provides = map[string]string{"/usr/bin/git": "git"} },
			[]string{"NAME", "/usr/bin/git", "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- git", true},
		{"rpm file not installed", dnf4, func(f *dnffake.Fake) { f.Files = map[string]string{rpmFile: "foo\t0:1.0-1\tx86_64"} },
			[]string{"NAME", rpmFile}, "dnf -y install -- " + rpmFile, true},
		{"rpm file installed", dnf4, func(f *dnffake.Fake) {
			f.Files = map[string]string{rpmFile: "foo\t0:1.0-1\tx86_64"}
			f.Installed["foo"] = []string{"0:1.0-1"}
		}, []string{"NAME", rpmFile}, "", false},
		{"rpm file older than installed", dnf4, func(f *dnffake.Fake) {
			f.Files = map[string]string{rpmFile: "foo\t0:1.0-1\tx86_64"}
			f.Installed["foo"] = []string{"1:0.5-1"}
		}, []string{"NAME", rpmFile}, "", false},
		{"rpm file absent", dnf4, func(f *dnffake.Fake) {
			f.Files = map[string]string{rpmFile: "foo\t0:1.0-1\tx86_64"}
			f.Installed["foo"] = []string{"0:1.0-1"}
		}, []string{"NAME", rpmFile, "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- foo-1.0-1.x86_64", true},
		{"group installed by name", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"} },
			[]string{"NAME", "@development tools"}, "", false},
		{"group installed by id", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"} },
			[]string{"NAME", "@development"}, "", false},
		{"group missing", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"} },
			[]string{"NAME", "@Container Management"}, "dnf -y install -- @Container Management", true},
		{"group absent", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"} },
			[]string{"NAME", "@development", "STATE", "absent"}, "dnf -y remove --setopt=clean_requirements_on_remove=False -- @development", true},
		{"group latest with changes", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"}; f.GroupUpgrade = true },
			[]string{"NAME", "@development", "STATE", "latest"}, "dnf -y upgrade -- @development", true},
		{"group latest without changes", dnf4, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development"} },
			[]string{"NAME", "@development", "STATE", "latest"}, "", false},
		{"dnf5 group installed", dnf5, func(f *dnffake.Fake) { f.Groups = []string{"Development Tools|development-tools"} },
			[]string{"NAME", "@Development Tools"}, "", false},
		{"dnf5 group missing", dnf5, nil, []string{"NAME", "@development-tools"}, "dnf -y install -- @development-tools", true},
		{"module profile installed", dnf4, func(f *dnffake.Fake) { f.Modules = "postgresql  9.6 [e]  client [i], server [d]  PostgreSQL\n" },
			[]string{"NAME", "@postgresql:9.6/client"}, "", false},
		{"module other profile", dnf4, func(f *dnffake.Fake) { f.Modules = "postgresql  9.6 [e]  client [i], server [d]  PostgreSQL\n" },
			[]string{"NAME", "@postgresql:9.6/server"}, "dnf -y install -- @postgresql:9.6/server", true},
		{"module other stream", dnf4, func(f *dnffake.Fake) { f.Modules = "postgresql  9.6 [e]  client [i]  PostgreSQL\n" },
			[]string{"NAME", "@postgresql:15"}, "dnf -y install -- @postgresql:15", true},
		{"module default profile installed", dnf4, func(f *dnffake.Fake) {
			f.Modules = "nodejs  20 [d][e]  common [d] [i], development, minimal, s2i  Javascript runtime\n"
		}, []string{"NAME", "@nodejs:20/common"}, "", false},
		{"module default profile not installed", dnf4, func(f *dnffake.Fake) {
			f.Modules = "nodejs  20 [d][e]  common [d], development, minimal [i], s2i  Javascript runtime\n"
		}, []string{"NAME", "@nodejs:20/common"}, "dnf -y install -- @nodejs:20/common", true},
		{"module not installed", dnf4, nil, []string{"NAME", "@nodejs:20"}, "dnf -y install -- @nodejs:20", true},
		// rpm -q curl-8.6.0 finds curl 8.6.0: that is a version of curl, not a package named curl-8.6.0.
		{"older release installed is upgraded to the release", dnf4, nil, []string{"NAME", "curl-8.6.0-2.fc41"},
			"dnf -y install -- curl-8.6.0-2.fc41", true},
		{"newer release installed stays without allowDowngrade", dnf4, func(f *dnffake.Fake) {
			f.Installed["pkg"] = []string{"0:1.2-15.el9"}
		}, []string{"NAME", "pkg-1.2-14.el9"}, "", false},
		{"autoremove alone", dnf4, func(f *dnffake.Fake) { f.Unneeded = []string{"libfoo", "libbar"} },
			[]string{"AUTOREMOVE", "true"}, "dnf -y autoremove", true},
		{"autoremove with nothing unneeded", dnf4, nil, []string{"AUTOREMOVE", "true"}, "", false},
		{"absent with autoremove", dnf4, func(f *dnffake.Fake) { f.Unneeded = []string{"libfoo"} },
			[]string{"NAME", "git", "STATE", "absent", "AUTOREMOVE", "true"}, "dnf -y remove -- git|dnf -y autoremove", true},
		{"cache refresh alone is no change", dnf4, nil, []string{"UPDATECACHE", "true"}, "dnf --refresh makecache", false},
		{"cache refresh then install", dnf4, nil, []string{"NAME", "zsh", "UPDATECACHE", "true"}, "dnf --refresh makecache|dnf -y install -- zsh", true},
		{"download only", dnf4, nil, []string{"NAME", "zsh", "DOWNLOADONLY", "true", "DOWNLOADDIR", "/var/tmp/rpms"},
			"dnf -y install --downloadonly --downloaddir=/var/tmp/rpms -- zsh", true},
		{"dnf5 download only", dnf5, nil, []string{"NAME", "zsh", "DOWNLOADONLY", "true", "DOWNLOADDIR", "/var/tmp/rpms"},
			"dnf -y install --downloadonly --setopt=destdir=/var/tmp/rpms -- zsh", true},
		{"allowerasing on upgrade", dnf4, func(f *dnffake.Fake) { f.Updates = []string{"git"} },
			[]string{"NAME", "git", "STATE", "latest", "ALLOWERASING", "true"}, "dnf -y upgrade --allowerasing -- git", true},
		{"best on", dnf4, nil, []string{"NAME", "zsh", "BEST", "true"}, "dnf --best -y install -- zsh", true},
		{"nobest on", dnf4, nil, []string{"NAME", "zsh", "NOBEST", "true"}, "dnf --nobest -y install -- zsh", true},
		{"best and nobest agree", dnf5, nil, []string{"NAME", "zsh", "BEST", "false", "NOBEST", "true"}, "dnf --no-best -y install -- zsh", true},
		{"dnf5 skip broken", dnf5, nil, []string{"NAME", "zsh", "SKIPBROKEN", "true"}, "dnf --setopt=skip_broken=True -y install -- zsh", true},
		{"dnf4 skip broken", dnf4, nil, []string{"NAME", "zsh", "SKIPBROKEN", "true"}, "dnf --skip-broken -y install -- zsh", true},
		{"lock timeout ignored by dnf5", dnf5, func(f *dnffake.Fake) { f.Lock = []int{77, 77, 77} },
			[]string{"NAME", "zsh", "LOCKTIMEOUT", "0"}, "dnf -y install -- zsh", true},
		{"backend auto runs dnf5 where dnf is dnf5", dnf5, nil, []string{"NAME", "zsh", "DISABLEREPO", "*", "ENABLEREPO", "fedora"},
			"dnf --disable-repo=* --enable-repo=fedora -y install -- zsh", true},
		{"backend dnf4 runs dnf-3", map[string]string{"dnf": "dnf5 version 5.2.8.1", "dnf-3": "4.21.1"}, nil,
			[]string{"NAME", "zsh", "USEBACKEND", "dnf4"}, "dnf-3 -y install -- zsh", true},
		{"backend yum means dnf 4", dnf4, nil, []string{"NAME", "zsh", "USEBACKEND", "yum"}, "dnf -y install -- zsh", true},
		{"backend dnf5", map[string]string{"dnf": "4.14.0", "dnf5": "dnf5 version 5.2.8.1"}, nil,
			[]string{"NAME", "zsh", "USEBACKEND", "dnf5", "DISABLEGPGCHECK", "true"}, "dnf5 --no-gpgchecks -y install -- zsh", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := machine(tt.tools)
			if tt.setup != nil {
				tt.setup(f)
			}
			r, log, err := try(t, f, linuxDnf, false, tt.in...)
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			if got := strings.Join(f.Calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v\n%s", got, r.Changed, tt.calls, tt.changed, log)
			}

			// A check makes no change and predicts the run.
			f2 := machine(tt.tools)
			if tt.setup != nil {
				tt.setup(f2)
			}
			r2, log, err := try(t, f2, linuxDnf, true, tt.in...)
			if err != nil {
				t.Fatalf("checkOnly: %v\n%s", err, log)
			}
			if len(f2.Calls) != 0 || r2.Changed != tt.changed {
				t.Errorf("checkOnly: calls %q changed %v, want none and %v", f2.Calls, r2.Changed, tt.changed)
			}
		})
	}
}

// Every option reaches dnf in its own spelling, in the same order for both versions, and the queries
// get the same options as the change, so a check sees what the run will.
func TestOptions(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "dnf.conf")
	if err := os.WriteFile(conf, []byte("[main]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	in := []string{"NAME", "zsh", "CONFFILE", conf, "INSTALLROOT", root, "RELEASEVER", "41", "DISABLEREPO", "*", "ENABLEREPO", "fedora, updates",
		"EXCLUDE", "kernel*", "DISABLEEXCLUDES", "main", "ENABLEPLUGIN", "versionlock", "DISABLEPLUGIN", "subscription-manager",
		"CACHEONLY", "true", "SSLVERIFY", "false", "DISABLEGPGCHECK", "true", "NOBEST", "true", "INSTALLWEAKDEPS", "false",
		"SKIPBROKEN", "true", "ALLOWERASING", "true"}
	for _, tt := range []struct {
		name  string
		tools map[string]string
		o     dnfcore.Options
		want  string
	}{
		{"dnf 4", dnf4, linuxDnf, "dnf --config=" + conf + " --installroot=" + root + " --releasever=41 --disablerepo=* --enablerepo=fedora --enablerepo=updates" +
			" --exclude=kernel* --disableexcludes=main --enableplugin=versionlock --disableplugin=subscription-manager --cacheonly" +
			" --setopt=sslverify=False --nogpgcheck --nobest --setopt=install_weak_deps=False --skip-broken -y install --allowerasing -- zsh"},
		{"dnf5", dnf5, linuxDnf5, "dnf5 --config=" + conf + " --installroot=" + root + " --releasever=41 --disable-repo=* --enable-repo=fedora --enable-repo=updates" +
			" --exclude=kernel* --setopt=disable_excludes=main --enable-plugin=versionlock --disable-plugin=subscription-manager --cacheonly" +
			" --setopt=sslverify=False --no-gpgchecks --no-best --setopt=install_weak_deps=False --setopt=skip_broken=True -y install --allowerasing -- zsh"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := machine(tt.tools)
			_, log, err := try(t, f, tt.o, false, in...)
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			if got := strings.Join(f.Calls, "|"); got != tt.want {
				t.Errorf("calls\n%s\nwant\n%s", got, tt.want)
			}
			for _, q := range f.Queries {
				if strings.HasPrefix(q, "rpm ") && !strings.HasPrefix(q, "rpm --root "+root+" ") {
					t.Errorf("rpm query outside the install root: %s", q)
				}
			}
		})
	}
	// The update check gets the options too.
	f := machine(dnf4)
	f.Updates = []string{"git"}
	if _, log, err := try(t, f, linuxDnf, false, "NAME", "git", "STATE", "latest", "ENABLEREPO", "updates-testing", "EXCLUDE", "kernel*"); err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	if !strings.Contains(strings.Join(f.Queries, "\n"), "dnf --enablerepo=updates-testing --exclude=kernel* -q check-update -- git") {
		t.Errorf("queries %q", f.Queries)
	}
}

func TestURL(t *testing.T) {
	const u = "https://repo.example.test/pool/foo-1.0-1.x86_64.rpm"
	f := machine(dnf4)
	f.URLFiles = map[string]string{u: "foo\t0:1.0-1\tx86_64"}
	r, log, err := try(t, f, linuxDnf, false, "NAME", u, "VALIDATECERTS", "false")
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	if len(f.Calls) != 1 || !strings.HasPrefix(f.Calls[0], "dnf -y install -- ") || !strings.HasSuffix(f.Calls[0], "/foo-1.0-1.x86_64.rpm") || !r.Changed {
		t.Errorf("calls %q changed %v", f.Calls, r.Changed)
	}
	f = machine(dnf4)
	f.URLFiles = map[string]string{u: "foo\t0:1.0-1\tx86_64"}
	f.Installed["foo"] = []string{"0:1.0-1"}
	if r, _, err := try(t, f, linuxDnf, false, "NAME", u); err != nil || r.Changed || len(f.Calls) != 0 {
		t.Errorf("installed URL: err %v changed %v calls %q", err, r.Changed, f.Calls)
	}
	f = machine(dnf4)
	if _, _, err := try(t, f, linuxDnf, false, "NAME", "https://repo.example.test/missing.rpm"); err == nil || !strings.Contains(err.Error(), "download") {
		t.Errorf("err %v", err)
	}
}

func TestRoot(t *testing.T) {
	f := machine(dnf4)
	f.Root = false
	r, _, err := try(t, f, linuxDnf, false, "NAME", "zsh")
	if err == nil || err.Error() != "needs root: run the agent as root" || r.Changed || len(f.Calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.Calls)
	}
	// Nothing to change needs no root.
	if r, _, err := try(t, f, linuxDnf, false, "NAME", "git"); err != nil || r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
	// A check needs no root.
	if r, _, err := try(t, f, linuxDnf, true, "NAME", "zsh"); err != nil || !r.Changed || len(f.Calls) != 0 {
		t.Errorf("checkOnly: err %v changed %v calls %q", err, r.Changed, f.Calls)
	}
	// Without root a check cannot ask dnf about a group upgrade, so it says it would, with a warning.
	f.Groups = []string{"Development Tools|development"}
	r, log, err := try(t, f, linuxDnf, true, "NAME", "@development", "STATE", "latest")
	if err != nil || !r.Changed || !strings.Contains(log, "type=warning") {
		t.Errorf("group check: err %v changed %v\n%s", err, r.Changed, log)
	}
	if _, _, err := try(t, f, linuxDnf, false, "NAME", "@development", "STATE", "latest"); err == nil || !strings.Contains(err.Error(), "needs root") || len(f.Calls) != 0 {
		t.Errorf("group run: err %v calls %q", err, f.Calls)
	}
	// The cache refresh is skipped with a warning.
	r, log, err = try(t, f, linuxDnf, false, "NAME", "", "STATE", "", "UPDATECACHE", "true")
	if err != nil || r.Changed || len(f.Calls) != 0 || !strings.Contains(log, "updateCache is skipped") {
		t.Errorf("refresh: err %v changed %v calls %q\n%s", err, r.Changed, f.Calls, log)
	}
}

func TestLock(t *testing.T) {
	f := machine(dnf4)
	f.Lock = []int{55, 55, 0}
	if _, _, err := try(t, f, linuxDnf, false, "NAME", "zsh"); err != nil || len(f.Calls) != 1 || f.Slept.Seconds() != 2 {
		t.Errorf("err %v calls %q slept %v", err, f.Calls, f.Slept)
	}
	f = machine(dnf4)
	f.Lock = []int{55, 55, 55, 55}
	r, _, err := try(t, f, linuxDnf, false, "NAME", "zsh", "LOCKTIMEOUT", "2")
	if err == nil || !strings.Contains(err.Error(), "lockTimeout") || len(f.Calls) != 0 || r.Changed {
		t.Errorf("err %v calls %q changed %v", err, f.Calls, r.Changed)
	}
	// A check does not wait.
	f = machine(dnf4)
	f.Lock = []int{55, 55, 55, 55}
	if _, _, err := try(t, f, linuxDnf, true, "NAME", "zsh", "LOCKTIMEOUT", "0"); err != nil || f.Slept != 0 {
		t.Errorf("checkOnly: err %v slept %v", err, f.Slept)
	}
}

func TestTools(t *testing.T) {
	for _, tt := range []struct {
		name  string
		tools map[string]string
		o     dnfcore.Options
		in    []string
		want  string
	}{
		{"no dnf", map[string]string{}, linuxDnf, nil, "dnf is not on PATH"},
		{"LinuxDnf5 on dnf 4", dnf4, linuxDnf5, nil, "use LinuxDnf"},
		{"LinuxDnf5 without dnf", map[string]string{}, linuxDnf5, nil, "dnf5 is not on PATH"},
		{"dnf4 wanted, only dnf5", dnf5, linuxDnf, []string{"USEBACKEND", "dnf4"}, "dnf 4 is not on PATH"},
		{"dnf5 wanted, only dnf 4", dnf4, linuxDnf, []string{"USEBACKEND", "dnf5"}, "dnf5 is not on PATH"},
		{"unknown version", map[string]string{"dnf": "3.0"}, linuxDnf, nil, "does not say"},
		{"module with dnf5", dnf5, linuxDnf, []string{"NAME", "@nodejs:20"}, "dnf5 does not install modules"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := machine(tt.tools)
			in := append([]string{"NAME", "zsh"}, tt.in...)
			if _, _, err := try(t, f, tt.o, false, in...); err == nil || !strings.Contains(err.Error(), tt.want) || len(f.Calls) != 0 {
				t.Errorf("err %v calls %q, want %q", err, f.Calls, tt.want)
			}
		})
	}
	f := machine(dnf4)
	f.NoRPM = true
	if _, _, err := try(t, f, linuxDnf, false, "NAME", "zsh"); err == nil || !strings.Contains(err.Error(), "rpm is not on PATH") {
		t.Errorf("err %v", err)
	}
}

func TestOutputs(t *testing.T) {
	f := machine(dnf4)
	f.Updates = []string{"git"}
	_, log, err := try(t, f, linuxDnf, false, "NAME", "git, zsh", "STATE", "latest", "DIFF", "true")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`variable=results;isOutput=true]["Installed: zsh","Upgraded: git"%5D`,
		"--- packages (before)", "-zsh: not installed", "+zsh: installed", "-git: installed, an update is available", "+git: upgraded",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	// No diff without the input.
	f = machine(dnf4)
	if _, log, _ := try(t, f, linuxDnf, false, "NAME", "zsh", "DIFF", "false"); strings.Contains(log, "(before)") {
		t.Errorf("a diff without diff: %s", log)
	}
}

func TestList(t *testing.T) {
	for _, tt := range []struct {
		name, list, count string
		want              string
	}{
		{"installed", "installed", "2", `"name":"curl","epoch":"0","version":"8.6.0","release":"1.fc41","arch":"x86_64","repo":"@System","yumstate":"installed"`},
		{"updates", "updates", "1", `"name":"git","epoch":"0","version":"9.9"`},
		{"available", "available", "1", `"name":"zsh"`},
		{"one name", "curl", "1", `"name":"curl"`},
		{"repos", "repos", "2", `{"repoid":"fedora","name":"Fedora 41 - x86_64","state":"enabled"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, tools := range []map[string]string{dnf4, dnf5} {
				f := machine(tools)
				f.Updates, f.Available = []string{"git"}, []string{"zsh"}
				r, log, err := try(t, f, linuxDnf, false, "LIST", tt.list)
				if err != nil || r.Changed || len(f.Calls) != 0 {
					t.Fatalf("err %v changed %v calls %q", err, r.Changed, f.Calls)
				}
				if !strings.Contains(log, tt.want) || !strings.Contains(log, "variable=count;isOutput=true]"+tt.count) || !strings.Contains(log, "variable=resultFile") {
					t.Errorf("log lacks %s or count %s:\n%s", tt.want, tt.count, log)
				}
			}
		})
	}
}

func TestFailures(t *testing.T) {
	boom := errors.New("Transaction check error")
	f := machine(dnf4)
	f.ExecErr = boom
	r, _, err := try(t, f, linuxDnf, false, "NAME", "zsh")
	if !errors.Is(err, boom) || !r.Changed {
		t.Errorf("err %v changed %v: a failed change still counts as a change", err, r.Changed)
	}
	f = machine(dnf4)
	f.QueryErr = errors.New("Failed to download metadata for repo")
	if _, _, err := try(t, f, linuxDnf, false, "NAME", "git", "STATE", "latest"); err == nil || !strings.Contains(err.Error(), "metadata") || len(f.Calls) != 0 {
		t.Errorf("err %v calls %q", err, f.Calls)
	}
	f = machine(dnf4)
	f.Files = map[string]string{}
	p := filepath.Join(t.TempDir(), "bad.rpm")
	os.WriteFile(p, nil, 0o644)
	if _, _, err := try(t, f, linuxDnf, false, "NAME", p); err == nil || !strings.Contains(err.Error(), "read the package file") {
		t.Errorf("err %v", err)
	}
}

// A second run on the machine the first one left reports no change.
func TestTwice(t *testing.T) {
	f := machine(dnf4)
	if r, _, err := try(t, f, linuxDnf, false, "NAME", "zsh"); err != nil || !r.Changed {
		t.Fatal(err)
	}
	f.Installed["zsh"] = []string{"0:5.9-1.fc41"} // what the install did
	f.Calls = nil
	if r, _, err := try(t, f, linuxDnf, false, "NAME", "zsh"); err != nil || r.Changed || len(f.Calls) != 0 {
		t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.Calls)
	}
}
