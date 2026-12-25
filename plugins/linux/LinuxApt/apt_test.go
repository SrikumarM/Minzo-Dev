// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine with a dpkg database and canned apt answers. It records every query and every
// call that would change the machine.
type fake struct {
	db      string            // dpkg-query lines: key, name, arch, version, status, provides; | splits the fields
	sim     map[string]string // the simulated output of apt-get, by its command word (install, remove, upgrade, ...)
	simErr  error
	answers map[string]string // other queries by program and first argument: "apt-cache madison", "dpkg-deb --field"
	missing string            // programs not on PATH, space separated
	notRoot bool
	fails   int   // how many apt-get update calls fail before one works
	callErr error // the error of every other changing call
	fsRoot  string
	fetched []string
	queries []string
	calls   []string
	sleeps  []time.Duration
	during  func(t *testing.T) // runs inside each changing call
	t       *testing.T
}

const (
	inst = "install ok installed"
	rc   = "deinstall ok config-files"
)

// dbLine is one dpkg-query line.
func dbLine(key, arch, version, status, provides string) string {
	name, _, _ := strings.Cut(key, ":")
	return strings.Join([]string{key, name, arch, version, status, provides}, "\t") + "\n"
}

// word is the apt-get command word: the first argument that is not an option or an option's value.
func word(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-o" || a == "-t":
			i++
		case !strings.HasPrefix(a, "-"):
			return a
		}
	}
	return ""
}

func (f *fake) system() system {
	return system{
		query: func(name string, args ...string) (string, error) {
			line := name + " " + strings.Join(args, " ")
			f.queries = append(f.queries, line)
			switch {
			case name == "dpkg-query":
				return f.db, nil
			case name == "apt-get":
				if !slices.Contains(args, "-s") {
					f.t.Fatalf("a query without -s: %s", line)
				}
				return f.sim[word(args)], f.simErr
			}
			key := name + " " + args[0]
			if name == "apt-cache" {
				key = name + " " + word(args)
			}
			if v, ok := f.answers[key]; ok {
				return v, nil
			}
			return "", errors.New(line + ": exit code 1: not answered")
		},
		change: func(name string, args ...string) error {
			line := name + " " + strings.Join(args, " ")
			f.calls = append(f.calls, line)
			if f.during != nil {
				f.during(f.t)
			}
			if word(args) == "update" && f.fails > 0 {
				f.fails--
				return errors.New("apt-get update: exit code 100: temporary failure")
			}
			return f.callErr
		},
		has:   func(name string) bool { return !strings.Contains(" "+f.missing+" ", " "+name+" ") },
		root:  func() bool { return !f.notRoot },
		sleep: func(d time.Duration) { f.sleeps = append(f.sleeps, d) },
		fetch: func(url, dest string) error {
			f.fetched = append(f.fetched, url)
			return os.WriteFile(dest, []byte("deb"), 0o644)
		},
		fsRoot: f.fsRoot,
	}
}

// try runs the task with the inputs (names as task.EnvName makes them) and returns the run, its error and log.
func try(t *testing.T, f *fake, in map[string]string, checkOnly bool) (*task.Run, error, string) {
	t.Helper()
	f.t = t
	if f.fsRoot == "" {
		f.fsRoot = t.TempDir()
	}
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
	var log bytes.Buffer
	task.Out = &log
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, f.system())
	return r, err, log.String()
}

const opts = "apt-get -q -y -o DPkg::Lock::Timeout=60 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "

func TestPackages(t *testing.T) {
	db := dbLine("git", "amd64", "1:2.47.3-0+deb13u1", inst, "") +
		dbLine("curl", "amd64", "8.14.1-2", inst, "") +
		dbLine("vim", "amd64", "2:9.1.1230-2", rc, "") +
		dbLine("libc6:amd64", "amd64", "2.41-12", inst, "") +
		dbLine("libc6:i386", "i386", "2.41-12", inst, "") +
		dbLine("exim4-daemon-light", "amd64", "4.98-1", inst, "mail-transport-agent, exim4-localscanapi-6.0") +
		dbLine("php8.4-cli", "amd64", "8.4.11-1", inst, "") +
		dbLine("php8.4-xml", "amd64", "8.4.11-1", rc, "")
	instNginx := "Inst nginx (1.26.3-3 Debian:13/stable [amd64])\nConf nginx (1.26.3-3 Debian:13/stable [amd64])\n"
	tests := []struct {
		name      string
		in        map[string]string
		sim       map[string]string
		answers   map[string]string
		checkOnly bool
		calls     []string
		changed   bool
		err       string
	}{
		{name: "installs a missing package", in: map[string]string{"NAME": "nginx, git"}, sim: map[string]string{"install": instNginx},
			calls: []string{opts + "install -- nginx"}, changed: true},
		{name: "all installed", in: map[string]string{"NAME": "git\ncurl"}},
		{name: "checkOnly installs nothing", in: map[string]string{"NAME": "nginx"}, sim: map[string]string{"install": instNginx},
			checkOnly: true, changed: true},
		{name: "apt sees nothing to do", in: map[string]string{"NAME": "nginx"}},
		{name: "config files left is not installed", in: map[string]string{"NAME": "vim"},
			sim: map[string]string{"install": "Inst vim (2:9.1.1230-2 Debian:13/stable [amd64])\n"}, calls: []string{opts + "install -- vim"}, changed: true},
		{name: "a virtual package an installed one provides", in: map[string]string{"NAME": "mail-transport-agent"}},
		{name: "an architecture", in: map[string]string{"NAME": "libc6:i386, zlib1g:i386"},
			sim: map[string]string{"install": "Inst zlib1g:i386 (1:1.3.dfsg+really1.3.1-1+b1 Debian:13/stable [i386])\n"}, calls: []string{opts + "install -- zlib1g:i386"}, changed: true},
		{name: "a pinned version that is installed", in: map[string]string{"NAME": "curl=8.14.1-2"}},
		{name: "a version pattern that matches", in: map[string]string{"NAME": "curl=8.14*"}},
		{name: "a pinned upgrade", in: map[string]string{"NAME": "curl=8.14.1-3"}, sim: map[string]string{"install": "Inst curl [8.14.1-2] (8.14.1-3 Debian:13/stable [amd64])\n"},
			calls: []string{opts + "install -- curl=8.14.1-3"}, changed: true},
		{name: "a pinned downgrade fails", in: map[string]string{"NAME": "curl=8.13.0-1"}, err: "set allowDowngrade"},
		{name: "a pinned downgrade allowed", in: map[string]string{"NAME": "curl=8.13.0-1", "ALLOWDOWNGRADE": "true"},
			sim:   map[string]string{"install": "Inst curl [8.14.1-2] (8.13.0-1 Debian:12/oldstable [amd64])\n"},
			calls: []string{strings.Replace(opts, "force-confold ", "force-confold --allow-downgrades ", 1) + "install -- curl=8.13.0-1"}, changed: true},
		{name: "a version pattern picks the newest match", in: map[string]string{"NAME": "nginx=1.2*"},
			answers: map[string]string{"apt-cache madison": " nginx | 1.22.1-9 | http://deb.debian.org/debian bookworm/main amd64 Packages\n" +
				" nginx | 1.26.3-3 | http://deb.debian.org/debian trixie/main amd64 Packages\n nginx | 1.29.0-1 | http://deb.debian.org/debian sid/main Sources\n" +
				" nginx | 1.30.0-1 | http://deb.debian.org/debian sid/main amd64 Packages\n"},
			sim: map[string]string{"install": instNginx}, calls: []string{opts + "install -- nginx=1.26.3-3"}, changed: true},
		{name: "a version pattern with no match", in: map[string]string{"NAME": "nginx=3.*"},
			answers: map[string]string{"apt-cache madison": " nginx | 1.26.3-3 | http://deb.debian.org/debian trixie/main amd64 Packages\n"}, err: "no version of nginx matches 3.*"},
		{name: "at least, installed", in: map[string]string{"NAME": "curl>=8.0"}},
		{name: "at least, not installed", in: map[string]string{"NAME": "nginx>=1.20"}, answers: map[string]string{"apt-cache policy": "nginx:\n  Installed: (none)\n  Candidate: 1.26.3-3\n"},
			sim: map[string]string{"install": instNginx}, calls: []string{opts + "install -- nginx"}, changed: true},
		{name: "at least, too old in the repositories", in: map[string]string{"NAME": "nginx>=2"}, answers: map[string]string{"apt-cache policy": "nginx:\n  Candidate: 1.26.3-3\n"},
			err: "older than 2"},
		{name: "at least, nothing to install", in: map[string]string{"NAME": "nginx>=1"}, answers: map[string]string{"apt-cache policy": "nginx:\n  Candidate: (none)\n"},
			err: "no version of nginx can be installed"},
		{name: "a name pattern", in: map[string]string{"NAME": "php8.4-*"}, answers: map[string]string{"apt-cache pkgnames": "php8.4-cli\nphp8.4-xml\nphp8.4-curl\nphp-common\n"},
			sim:   map[string]string{"install": "Inst php8.4-curl (8.4.11-1 Debian:13/stable [amd64])\nInst php8.4-xml (8.4.11-1 Debian:13/stable [amd64])\n"},
			calls: []string{opts + "install -- php8.4-curl php8.4-xml"}, changed: true},
		{name: "a name pattern with no match", in: map[string]string{"NAME": "nothing*"}, answers: map[string]string{"apt-cache pkgnames": "curl\n"}, err: `no package matches "nothing*"`},
		{name: "onlyUpgrade", in: map[string]string{"NAME": "nginx", "ONLYUPGRADE": "true"}, calls: nil},
		{name: "fixed", in: map[string]string{"NAME": "nginx", "STATE": "fixed"}, sim: map[string]string{"install": instNginx},
			calls: []string{opts + "install --fix-broken -- nginx"}, changed: true},
		{name: "fixed alone", in: map[string]string{"STATE": "fixed"}, sim: map[string]string{"install": "Inst libfoo (1 Debian:13/stable [amd64])\n"},
			calls: []string{opts + "install --fix-broken"}, changed: true},
		{name: "fixed with nothing broken", in: map[string]string{"STATE": "fixed", "NAME": "git"}},

		{name: "latest upgrades", in: map[string]string{"NAME": "curl, nginx", "STATE": "latest"},
			sim:   map[string]string{"install": "Inst curl [8.14.1-2] (8.14.1-3 Debian:13/stable [amd64])\n" + instNginx},
			calls: []string{opts + "install -- curl nginx"}, changed: true},
		{name: "latest and newest already", in: map[string]string{"NAME": "curl", "STATE": "latest"}},
		{name: "latest only upgrades", in: map[string]string{"NAME": "curl", "STATE": "latest", "ONLYUPGRADE": "true"},
			sim:   map[string]string{"install": "Inst curl [8.14.1-2] (8.14.1-3 Debian:13/stable [amd64])\n"},
			calls: []string{opts + "install --only-upgrade -- curl"}, changed: true},
		{name: "latest at least", in: map[string]string{"NAME": "curl>=9", "STATE": "latest"}, answers: map[string]string{"apt-cache policy": "  Candidate: 8.14.1-3\n"}, err: "older than 9"},

		{name: "absent", in: map[string]string{"NAME": "curl, nginx, vim", "STATE": "absent"}, sim: map[string]string{"remove": "Remv curl [8.14.1-2]\n"},
			calls: []string{opts + "remove -- curl"}, changed: true},
		{name: "absent and none installed", in: map[string]string{"NAME": "nginx, vim", "STATE": "absent"}},
		{name: "absent purges config files", in: map[string]string{"NAME": "curl, vim", "STATE": "absent", "PURGE": "true"},
			sim: map[string]string{"purge": "Purg curl [8.14.1-2]\nPurg vim\n"}, calls: []string{opts + "purge -- curl vim"}, changed: true},
		{name: "absent of a version that is not installed", in: map[string]string{"NAME": "curl=8.0-1", "STATE": "absent"}},
		{name: "absent of the installed version", in: map[string]string{"NAME": "curl=8.14.1-2", "STATE": "absent"}, sim: map[string]string{"remove": "Remv curl [8.14.1-2]\n"},
			calls: []string{opts + "remove -- curl"}, changed: true},
		{name: "absent of every architecture", in: map[string]string{"NAME": "libc6", "STATE": "absent"}, sim: map[string]string{"remove": "Remv libc6:i386 [2.41-12]\n"},
			calls: []string{opts + "remove -- libc6:amd64 libc6:i386"}, changed: true},
		{name: "absent of one architecture", in: map[string]string{"NAME": "libc6:i386", "STATE": "absent"}, sim: map[string]string{"remove": "Remv libc6:i386 [2.41-12]\n"},
			calls: []string{opts + "remove -- libc6:i386"}, changed: true},
		{name: "absent of a pattern among installed ones", in: map[string]string{"NAME": "php8.4-*", "STATE": "absent"}, sim: map[string]string{"remove": "Remv php8.4-cli [8.4.11-1]\n"},
			calls: []string{opts + "remove -- php8.4-cli"}, changed: true},
		{name: "absent of a pattern that matches nothing", in: map[string]string{"NAME": "nothing*", "STATE": "absent"}},

		{name: "build-dep", in: map[string]string{"NAME": "nginx", "STATE": "build-dep"}, sim: map[string]string{"build-dep": "Inst debhelper (13.24 Debian:13/stable [all])\n"},
			calls: []string{opts + "build-dep -- nginx"}, changed: true},
		{name: "build-dep met", in: map[string]string{"NAME": "nginx", "STATE": "build-dep"}},

		{name: "the simulation fails", in: map[string]string{"NAME": "nginx"}, err: "Unable to locate"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{db: db, sim: tc.sim, answers: tc.answers}
			if tc.name == "the simulation fails" {
				f.simErr = errors.New("apt-get -s install: exit code 100: E: Unable to locate package nginx")
			}
			r, err, log := try(t, f, tc.in, tc.checkOnly)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error %v, want %q", err, tc.err)
				}
			} else if err != nil {
				t.Fatalf("error %v\n%s", err, log)
			}
			if !slices.Equal(f.calls, tc.calls) {
				t.Errorf("calls\n%q\nwant\n%q", f.calls, tc.calls)
			}
			if r.Changed != tc.changed {
				t.Errorf("changed %v, want %v\n%s", r.Changed, tc.changed, log)
			}
		})
	}
}

func TestOptionsReachApt(t *testing.T) {
	in := map[string]string{
		"NAME": "nginx", "DEFAULTRELEASE": "trixie-backports", "INSTALLRECOMMENDS": "false", "FAILONAUTOREMOVE": "true",
		"ALLOWCHANGEHELDPACKAGES": "true", "ALLOWUNAUTHENTICATED": "true", "DPKGOPTIONS": "force-confnew, path-exclude=/usr/share/doc/*", "LOCKTIMEOUT": "5",
	}
	f := &fake{sim: map[string]string{"install": "Inst nginx (1 x [amd64])\n"}}
	if _, err, _ := try(t, f, in, false); err != nil {
		t.Fatal(err)
	}
	want := "apt-get -q -y -o DPkg::Lock::Timeout=5 -o Dpkg::Options::=--force-confnew -o Dpkg::Options::=--path-exclude=/usr/share/doc/* " +
		"-t trixie-backports --allow-change-held-packages --allow-unauthenticated -o APT::Install-Recommends=no --no-remove install -- nginx"
	if !slices.Equal(f.calls, []string{want}) {
		t.Errorf("calls %q\nwant %q", f.calls, want)
	}
	if sim := strings.Replace(want, " -y ", " -s ", 1); !slices.Contains(f.queries, sim) {
		t.Errorf("the simulation %q is not among %q", sim, f.queries)
	}

	f = &fake{sim: map[string]string{"install": "Inst nginx (1 x [amd64])\n"}}
	if _, err, _ := try(t, f, map[string]string{"NAME": "nginx", "FORCE": "true", "INSTALLRECOMMENDS": "true", "DPKGOPTIONS": "", "FAILONAUTOREMOVE": "", "LOCKTIMEOUT": "",
		"ALLOWCHANGEHELDPACKAGES": "", "ALLOWUNAUTHENTICATED": "", "DEFAULTRELEASE": ""}, false); err != nil {
		t.Fatal(err)
	}
	want = opts + "--allow-downgrades --allow-change-held-packages --allow-unauthenticated --allow-remove-essential -o APT::Install-Recommends=yes install -- nginx"
	if !slices.Equal(f.calls, []string{want}) {
		t.Errorf("calls %q\nwant %q", f.calls, want)
	}
}

func TestNeedsRoot(t *testing.T) {
	f := &fake{notRoot: true, sim: map[string]string{"install": "Inst nginx (1 x [amd64])\n"}}
	r, err, _ := try(t, f, map[string]string{"NAME": "nginx"}, false)
	if err == nil || err.Error() != errNoRoot.Error() || r.Changed || len(f.calls) != 0 {
		t.Fatalf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
	// checkOnly works without root, and does not update the lists.
	f = &fake{notRoot: true, sim: map[string]string{"install": "Inst nginx (1 x [amd64])\n"}}
	r, err, log := try(t, f, map[string]string{"NAME": "nginx", "UPDATECACHE": "true"}, true)
	if err != nil || !r.Changed || len(f.calls) != 0 || !strings.Contains(log, "Would update the package lists") {
		t.Fatalf("err %v changed %v calls %q\n%s", err, r.Changed, f.calls, log)
	}
	// Even a cache update alone needs root.
	f = &fake{notRoot: true}
	if _, err, _ = try(t, f, map[string]string{"UPDATECACHE": "true"}, false); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("err %v", err)
	}
}

func TestMissingTools(t *testing.T) {
	for _, c := range []struct{ missing, in, want string }{
		{"apt-get", "curl", "needs apt-get and dpkg-query"},
		{"dpkg-query", "curl", "needs apt-get and dpkg-query"},
		{"apt-cache", "nginx=1.*", "apt-cache is not on PATH"},
		{"apt-cache", "nginx>=1", "apt-cache is not on PATH"},
	} {
		f := &fake{missing: c.missing}
		if _, err, _ := try(t, f, map[string]string{"NAME": c.in}, false); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s missing: err %v, want %q", c.missing, err, c.want)
		}
		if len(f.calls) != 0 {
			t.Errorf("calls %q", f.calls)
		}
	}
	dir := t.TempDir()
	deb := filepath.Join(dir, "x.deb")
	os.WriteFile(deb, []byte("x"), 0o644)
	f := &fake{missing: "dpkg-deb"}
	if _, err, _ := try(t, f, map[string]string{"DEB": deb, "NAME": ""}, false); err == nil || !strings.Contains(err.Error(), "dpkg-deb is not on PATH") {
		t.Errorf("err %v", err)
	}
}

func TestChangeFails(t *testing.T) {
	f := &fake{sim: map[string]string{"install": "Inst nginx (1 x [amd64])\n"}, callErr: errors.New("apt-get install: exit code 100: E: broken")}
	r, err, _ := try(t, f, map[string]string{"NAME": "nginx"}, false)
	if err == nil || !strings.Contains(err.Error(), "E: broken") || !r.Changed {
		t.Fatalf("err %v changed %v", err, r.Changed)
	}
}

func TestDeb(t *testing.T) {
	dir := t.TempDir()
	deb := filepath.Join(dir, "hello_2.10-5_amd64.deb")
	if err := os.WriteFile(deb, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"dpkg-deb --field": "Package: hello\nVersion: 2.10-5\nArchitecture: amd64\n"}
	sim := map[string]string{"install": "Inst hello (2.10-5 local-deb [amd64])\n"}
	tests := []struct {
		name, db string
		in       map[string]string
		calls    []string
		changed  bool
		err      string
	}{
		{name: "not installed", calls: []string{opts + "install -- " + deb}, changed: true},
		{name: "the same version installed", db: dbLine("hello", "amd64", "2.10-5", inst, "")},
		{name: "an older version installed", db: dbLine("hello", "amd64", "2.10-3", inst, ""), calls: []string{opts + "install -- " + deb}, changed: true},
		{name: "a newer version installed", db: dbLine("hello", "amd64", "2.12-1", inst, ""), err: "set allowDowngrade"},
		{name: "a newer version installed, downgrade allowed", db: dbLine("hello", "amd64", "2.12-1", inst, ""), in: map[string]string{"ALLOWDOWNGRADE": "true"},
			calls: []string{strings.Replace(opts, "force-confold ", "force-confold --allow-downgrades ", 1) + "install -- " + deb}, changed: true},
		{name: "onlyUpgrade and not installed", in: map[string]string{"ONLYUPGRADE": "true"}},
		{name: "a relative path", in: map[string]string{"DEB": filepath.Base(deb)}, calls: []string{opts + "install -- " + deb}, changed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(dir)
			in := map[string]string{"DEB": deb}
			for k, v := range tc.in {
				in[k] = v
			}
			f := &fake{db: tc.db, sim: sim, answers: fields}
			r, err, log := try(t, f, in, false)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error %v, want %q", err, tc.err)
				}
			} else if err != nil {
				t.Fatalf("error %v\n%s", err, log)
			}
			if !slices.Equal(f.calls, tc.calls) || r.Changed != tc.changed {
				t.Errorf("calls %q changed %v; want %q %v", f.calls, r.Changed, tc.calls, tc.changed)
			}
		})
	}

	t.Run("a URL", func(t *testing.T) {
		f := &fake{sim: sim, answers: fields}
		r, err, _ := try(t, f, map[string]string{"DEB": "https://example.com/pool/hello.deb"}, true)
		if err != nil || !r.Changed || len(f.calls) != 0 || !slices.Equal(f.fetched, []string{"https://example.com/pool/hello.deb"}) {
			t.Fatalf("err %v changed %v calls %q fetched %q", err, r.Changed, f.calls, f.fetched)
		}
		if q := f.queries[len(f.queries)-1]; !strings.Contains(q, "install -- /") || !strings.HasSuffix(q, "/package.deb") {
			t.Errorf("the simulation %q does not install the download", q)
		}
	})
	t.Run("odd fields in the file", func(t *testing.T) {
		f := &fake{sim: sim, answers: map[string]string{"dpkg-deb --field": "Package: -evil\nVersion: 1\nArchitecture: amd64\n"}}
		if _, err, _ := try(t, f, map[string]string{"DEB": deb}, false); err == nil || !strings.Contains(err.Error(), "not a valid package") || len(f.calls) != 0 {
			t.Fatalf("err %v calls %q", err, f.calls)
		}
	})
}

func TestUpgradeAndCleanUp(t *testing.T) {
	tests := []struct {
		name  string
		in    map[string]string
		sim   map[string]string
		debs  []string // files under the archives folder
		calls []string
	}{
		{name: "safe", in: map[string]string{"UPGRADE": "safe"}, sim: map[string]string{"upgrade": "Inst curl [1] (2 x [amd64])\n"}, calls: []string{opts + "upgrade --with-new-pkgs"}},
		{name: "yes", in: map[string]string{"UPGRADE": "yes"}, sim: map[string]string{"upgrade": "Inst curl [1] (2 x [amd64])\n"}, calls: []string{opts + "upgrade --with-new-pkgs"}},
		{name: "full", in: map[string]string{"UPGRADE": "full"}, sim: map[string]string{"dist-upgrade": "Inst curl [1] (2 x [amd64])\n"}, calls: []string{opts + "dist-upgrade"}},
		{name: "dist with no remove", in: map[string]string{"UPGRADE": "dist", "FAILONAUTOREMOVE": "true"}, sim: map[string]string{"dist-upgrade": "Inst curl [1] (2 x [amd64])\n"},
			calls: []string{opts + "--no-remove dist-upgrade"}},
		{name: "up to date", in: map[string]string{"UPGRADE": "dist"}},
		{name: "no", in: map[string]string{"UPGRADE": "no", "AUTOREMOVE": "true"}},
		{name: "autoremove", in: map[string]string{"AUTOREMOVE": "true"}, sim: map[string]string{"autoremove": "Remv libold [1]\n"}, calls: []string{opts + "autoremove"}},
		{name: "autoremove and purge", in: map[string]string{"AUTOREMOVE": "true", "PURGE": "true"}, sim: map[string]string{"autoremove": "Purg libold [1]\n"},
			calls: []string{opts + "autoremove --purge"}},
		{name: "absent then autoremove", in: map[string]string{"NAME": "curl", "STATE": "absent", "AUTOREMOVE": "true"},
			sim: map[string]string{"remove": "Remv curl [1]\n", "autoremove": "Remv libcurl4t64 [1]\n"}, calls: []string{opts + "remove -- curl", opts + "autoremove"}},
		{name: "autoclean", in: map[string]string{"AUTOCLEAN": "true"}, sim: map[string]string{"autoclean": "Del curl 8.14.1-1 [300 kB]\n"}, calls: []string{opts + "autoclean"}},
		{name: "autoclean, nothing old", in: map[string]string{"AUTOCLEAN": "true"}},
		{name: "clean", in: map[string]string{"CLEAN": "true"}, debs: []string{"curl_8.14.1-2_amd64.deb", "partial/x.deb"},
			calls: []string{"apt-get -q -o DPkg::Lock::Timeout=60 clean"}},
		{name: "clean, nothing there", in: map[string]string{"CLEAN": "true"}, debs: []string{"lock"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{fsRoot: t.TempDir(), sim: tc.sim, db: dbLine("curl", "amd64", "1", inst, ""),
				answers: map[string]string{"apt-config shell": "D='/var/cache/apt/archives/'\n"}}
			for _, d := range tc.debs {
				p := filepath.Join(f.fsRoot, "var/cache/apt/archives", d)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, nil, 0o644)
			}
			r, err, log := try(t, f, tc.in, false)
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			if !slices.Equal(f.calls, tc.calls) || r.Changed != (len(tc.calls) > 0) {
				t.Errorf("calls %q changed %v; want %q", f.calls, r.Changed, tc.calls)
			}
			// checkOnly says the same and calls nothing.
			f.calls = nil
			if r, err, _ = try(t, f, tc.in, true); err != nil || len(f.calls) != 0 || r.Changed != (len(tc.calls) > 0) {
				t.Errorf("checkOnly: err %v calls %q changed %v", err, f.calls, r.Changed)
			}
		})
	}
}

func TestUpdateCache(t *testing.T) {
	update := "apt-get -q -o DPkg::Lock::Timeout=60 update"
	outputs := func(log string) string {
		var out []string
		for _, l := range strings.Split(log, "\n") {
			if strings.HasPrefix(l, "##mz[task.setvariable variable=cache") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}

	f := &fake{}
	r, err, log := try(t, f, map[string]string{"UPDATECACHE": "true"}, false)
	if err != nil || r.Changed || !slices.Equal(f.calls, []string{update}) || !strings.Contains(outputs(log), "cacheUpdated;isOutput=true]true") {
		t.Fatalf("err %v changed %v calls %q\n%s", err, r.Changed, f.calls, log)
	}

	// Lists newer than cacheValidTime are kept.
	f = &fake{fsRoot: t.TempDir()}
	lists := filepath.Join(f.fsRoot, "var/lib/apt/lists")
	os.MkdirAll(lists, 0o755)
	_, err, log = try(t, f, map[string]string{"CACHEVALIDTIME": "3600"}, false)
	if err != nil || len(f.calls) != 0 || !strings.Contains(outputs(log), "cacheUpdated;isOutput=true]false") {
		t.Fatalf("fresh lists: err %v calls %q\n%s", err, f.calls, log)
	}
	// Older ones are updated; cacheValidTime alone turns updateCache on.
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(lists, old, old)
	_, err, _ = try(t, f, map[string]string{"CACHEVALIDTIME": "3600"}, false)
	if err != nil || !slices.Equal(f.calls, []string{update}) {
		t.Fatalf("old lists: err %v calls %q", err, f.calls)
	}
	// The stamp file wins over the folder.
	stamp := filepath.Join(f.fsRoot, "var/lib/apt/periodic/update-success-stamp")
	os.MkdirAll(filepath.Dir(stamp), 0o755)
	os.WriteFile(stamp, nil, 0o644)
	f.calls = nil
	_, err, log = try(t, f, map[string]string{"CACHEVALIDTIME": "3600"}, false)
	if err != nil || len(f.calls) != 0 {
		t.Fatalf("stamp: err %v calls %q", err, f.calls)
	}
	if !strings.Contains(outputs(log), "cacheUpdateTime;isOutput=true]") || strings.Contains(outputs(log), "cacheUpdateTime;isOutput=true]0") {
		t.Errorf("no cache time:\n%s", outputs(log))
	}

	// Failed updates are tried again, waiting longer each time up to the longest wait.
	f = &fake{fails: 3}
	if _, err, _ = try(t, f, map[string]string{"UPDATECACHE": "true", "UPDATECACHERETRYMAXDELAY": "3"}, false); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 4 || len(f.sleeps) != 3 {
		t.Fatalf("calls %q sleeps %v", f.calls, f.sleeps)
	}
	if f.sleeps[0] < time.Second || f.sleeps[0] >= 2*time.Second || f.sleeps[1] < 2*time.Second || f.sleeps[2] != 3*time.Second {
		t.Errorf("sleeps %v", f.sleeps)
	}
	f = &fake{fails: 9}
	if _, err, _ = try(t, f, map[string]string{"UPDATECACHE": "true", "UPDATECACHERETRIES": "2"}, false); err == nil || !strings.Contains(err.Error(), "after 2 tries") || len(f.calls) != 2 {
		t.Fatalf("err %v calls %q", err, f.calls)
	}
}

func TestPolicyRcD(t *testing.T) {
	sim := map[string]string{"install": "Inst nginx (1 x [amd64])\n"}
	for _, before := range []string{"", "#!/bin/sh\nexit 0\n"} {
		f := &fake{fsRoot: t.TempDir(), sim: sim}
		p := filepath.Join(f.fsRoot, "usr/sbin/policy-rc.d")
		os.MkdirAll(filepath.Dir(p), 0o755)
		if before != "" {
			os.WriteFile(p, []byte(before), 0o700)
		}
		var during []byte
		f.during = func(t *testing.T) {
			var err error
			if during, err = os.ReadFile(p); err != nil {
				t.Errorf("no policy-rc.d during the change: %v", err)
			}
			if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o755 {
				t.Errorf("mode %v", fi.Mode())
			}
		}
		if _, err, _ := try(t, f, map[string]string{"NAME": "nginx", "POLICYRCD": "101"}, false); err != nil {
			t.Fatal(err)
		}
		if string(during) != "#!/bin/sh\nexit 101\n" {
			t.Errorf("policy-rc.d during the change: %q", during)
		}
		data, err := os.ReadFile(p)
		switch {
		case before == "" && err == nil:
			t.Errorf("policy-rc.d left behind: %q", data)
		case before != "" && string(data) != before:
			t.Errorf("policy-rc.d not put back: %q %v", data, err)
		case before != "":
			if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o700 {
				t.Errorf("mode not put back: %v", fi.Mode())
			}
		}
		// checkOnly writes nothing.
		f.during = nil
		snap := before
		if _, err, _ := try(t, f, map[string]string{"NAME": "nginx", "POLICYRCD": "101"}, true); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(p); string(data) != snap {
			t.Errorf("checkOnly touched policy-rc.d: %q", data)
		}
	}
	// It is put back after a failed change too.
	f := &fake{fsRoot: t.TempDir(), sim: sim, callErr: errors.New("boom")}
	p := filepath.Join(f.fsRoot, "usr/sbin/policy-rc.d")
	os.MkdirAll(filepath.Dir(p), 0o755)
	if _, err, _ := try(t, f, map[string]string{"NAME": "nginx", "POLICYRCD": "101"}, false); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Lstat(p); err == nil {
		t.Error("policy-rc.d left behind after a failure")
	}
}

func TestDiff(t *testing.T) {
	f := &fake{db: dbLine("curl", "amd64", "8.14.1-2", inst, ""), sim: map[string]string{"install": "Inst curl [8.14.1-2] (8.14.1-3 Debian:13/stable [amd64])\nConf curl (8.14.1-3 Debian:13/stable [amd64])\nInst libcurl4t64 (8.14.1-3 Debian:13/stable [amd64])\n"}}
	_, err, log := try(t, f, map[string]string{"NAME": "curl", "STATE": "latest", "DIFF": "true"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-curl 8.14.1-2", "+curl 8.14.1-3", "+libcurl4t64 8.14.1-3"} {
		if !strings.Contains(log, "\n"+want+"\n") {
			t.Errorf("no %q in\n%s", want, log)
		}
	}
	f = &fake{db: dbLine("curl", "amd64", "8.14.1-2", inst, ""), sim: map[string]string{"remove": "Remv curl [8.14.1-2]\n"}}
	if _, _, log = try(t, f, map[string]string{"NAME": "curl", "STATE": "absent", "DIFF": "true"}, true); !strings.Contains(log, "\n-curl 8.14.1-2\n") {
		t.Errorf("no removal in\n%s", log)
	}
}

func TestPlanSummary(t *testing.T) {
	p := parsePlan("NOTE: This is only a simulation!\nInst a (1 x [amd64])\nConf a (1 x [amd64])\nRemv b [2]\nPurg c [3]\nInst d [1] (2 x [all])\n")
	if got := p.summary(); got != "2 to install or upgrade, 1 to remove, 1 to purge" {
		t.Errorf("summary %q", got)
	}
}
