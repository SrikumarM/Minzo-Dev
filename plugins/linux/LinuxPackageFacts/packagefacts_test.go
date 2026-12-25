// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	dpkgOut = "bash\t5.2.37-2\tamd64\tii \nlibc6\t2.41-12\tamd64\tii \nlibc6\t2.41-12\ti386\tii \nold\t1.0\tall\trc \ntrig\t1:2.0-1\tall\tit \n"
	rpmOut  = "bash\t5.2.26\t3.el9\t(none)\tx86_64\nkernel\t5.14.0\t1.el9\t(none)\tx86_64\nkernel\t5.14.0\t2.el9\t(none)\tx86_64\ngpg-pubkey\tabc\tdef\t(none)\t(none)\nperl-IO\t1.0\t1\t2\tnoarch\n"
	apkFile = "C:Q1abc=\nP:musl\nV:1.2.5-r10\nA:x86_64\nS:1\n\nC:Q1def=\nP:busybox\nV:1.37.0-r18\nA:x86_64\nF:bin\nR:busybox\n\n"
)

var unescapeOut = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// machine fakes a machine: the programs on PATH with their output, and the databases in a sandbox.
// It returns the commands run.
func machine(t *testing.T, programs map[string]string, files bool) *[]string {
	t.Helper()
	dir := t.TempDir()
	oldA, oldP, oldG, oldC, oldL := apkDB, pacmanDB, portageDB, command, lookPath
	t.Cleanup(func() { apkDB, pacmanDB, portageDB, command, lookPath = oldA, oldP, oldG, oldC, oldL })
	apkDB, pacmanDB, portageDB = filepath.Join(dir, "apk"), filepath.Join(dir, "pacman"), filepath.Join(dir, "portage")
	if files {
		write := func(p, s string) {
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write(apkDB, apkFile)
		write(filepath.Join(pacmanDB, "ALPM_DB_VERSION"), "9\n")
		write(filepath.Join(pacmanDB, "glibc-2.41-1", "desc"), "%NAME%\nglibc\n\n%VERSION%\n2.41-1\n\n%ARCH%\nx86_64\n\n")
		write(filepath.Join(pacmanDB, "pkg-a-1:2.0.1-3", "desc"), "%NAME%\npkg-a\n\n%VERSION%\n1:2.0.1-3\n\n%ARCH%\nany\n")
		write(filepath.Join(portageDB, "sys-devel", "gcc-13.2.1_p20240113-r1", "PF"), "x")
		write(filepath.Join(portageDB, "media-fonts", "font-adobe-100dpi-1.0.4", "PF"), "x")
		write(filepath.Join(portageDB, "sys-apps", "-MERGING-foo-1.0", "PF"), "x")
	}
	var calls []string
	command = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if out, ok := programs[name]; ok && out != "FAIL" {
			return out, nil
		}
		return "", errors.New("exited with code 1: broken")
	}
	lookPath = func(name string) bool { _, ok := programs[name]; return ok }
	t.Setenv("MZ_TEMP", t.TempDir())
	return &calls
}

func facts(t *testing.T, inputs map[string]string) (map[string][]pkg, map[string]string, string, error) {
	t.Helper()
	for k, v := range inputs {
		t.Setenv("INPUT_"+k, v)
	}
	var out bytes.Buffer
	task.Out = &out
	err := run()
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[unescapeOut.Replace(k)] = unescapeOut.Replace(v)
		}
	}
	var res map[string][]pkg
	if err == nil {
		b, _ := os.ReadFile(outs["resultFile"])
		if jerr := json.Unmarshal(b, &res); jerr != nil {
			t.Fatalf("result %s: %v", b, jerr)
		}
	}
	return res, outs, out.String(), err
}

func one(n int) *int { return &n }

func TestManagers(t *testing.T) {
	tests := []struct {
		name     string
		programs map[string]string
		files    bool
		inputs   map[string]string
		calls    string
		want     map[string][]pkg
	}{
		{"apt", map[string]string{"dpkg-query": dpkgOut}, false, nil,
			"dpkg-query -W -f=${Package}\t${Version}\t${Architecture}\t${db:Status-Abbrev}\n",
			map[string][]pkg{
				"bash":  {{Name: "bash", Version: "5.2.37-2", Arch: "amd64", Source: "apt"}},
				"libc6": {{Name: "libc6", Version: "2.41-12", Arch: "amd64", Source: "apt"}, {Name: "libc6", Version: "2.41-12", Arch: "i386", Source: "apt"}},
				"trig":  {{Name: "trig", Version: "1:2.0-1", Arch: "all", Source: "apt"}},
			}},
		{"rpm", map[string]string{"rpm": rpmOut}, false, map[string]string{"MANAGER": "rpm"},
			"rpm -qa --qf %{NAME}\t%{VERSION}\t%{RELEASE}\t%{EPOCH}\t%{ARCH}\n",
			map[string][]pkg{
				"bash":       {{Name: "bash", Version: "5.2.26", Release: "3.el9", Arch: "x86_64", Source: "rpm"}},
				"kernel":     {{Name: "kernel", Version: "5.14.0", Release: "1.el9", Arch: "x86_64", Source: "rpm"}, {Name: "kernel", Version: "5.14.0", Release: "2.el9", Arch: "x86_64", Source: "rpm"}},
				"gpg-pubkey": {{Name: "gpg-pubkey", Version: "abc", Release: "def", Source: "rpm"}},
				"perl-IO":    {{Name: "perl-IO", Version: "1.0", Release: "1", Epoch: one(2), Arch: "noarch", Source: "rpm"}},
			}},
		{"apk", nil, true, map[string]string{"MANAGER": "apk"}, "", map[string][]pkg{
			"musl":    {{Name: "musl", Version: "1.2.5-r10", Arch: "x86_64", Source: "apk"}},
			"busybox": {{Name: "busybox", Version: "1.37.0-r18", Arch: "x86_64", Source: "apk"}},
		}},
		{"pacman", nil, true, map[string]string{"MANAGER": "pacman"}, "", map[string][]pkg{
			"glibc": {{Name: "glibc", Version: "2.41", Release: "1", Arch: "x86_64", Source: "pacman"}},
			"pkg-a": {{Name: "pkg-a", Version: "2.0.1", Release: "3", Epoch: one(1), Arch: "any", Source: "pacman"}},
		}},
		{"portage", nil, true, map[string]string{"MANAGER": "portage"}, "", map[string][]pkg{
			"sys-devel/gcc":                 {{Name: "sys-devel/gcc", Version: "13.2.1_p20240113", Release: "r1", Source: "portage"}},
			"media-fonts/font-adobe-100dpi": {{Name: "media-fonts/font-adobe-100dpi", Version: "1.0.4", Source: "portage"}},
		}},
		{"pkg", map[string]string{"pkg": "curl\t8.11.1\tFreeBSD:14:amd64\n\n"}, false, map[string]string{"MANAGER": "pkg"}, "pkg query %n\t%v\t%q\n",
			map[string][]pkg{"curl": {{Name: "curl", Version: "8.11.1", Arch: "FreeBSD:14:amd64", Source: "pkg"}}}},
		{"auto, first: apt wins over rpm and apk", map[string]string{"dpkg-query": "a\t1\tall\tii \n", "rpm": rpmOut}, true, map[string]string{"MANAGER": "auto"},
			"dpkg-query -W -f=${Package}\t${Version}\t${Architecture}\t${db:Status-Abbrev}\n",
			map[string][]pkg{"a": {{Name: "a", Version: "1", Arch: "all", Source: "apt"}}}},
		{"named order wins", map[string]string{"dpkg-query": dpkgOut}, true, map[string]string{"MANAGER": "APK, apt"}, "", map[string][]pkg{
			"musl":    {{Name: "musl", Version: "1.2.5-r10", Arch: "x86_64", Source: "apk"}},
			"busybox": {{Name: "busybox", Version: "1.37.0-r18", Arch: "x86_64", Source: "apk"}},
		}},
		{"all merges", map[string]string{"dpkg-query": "musl\t1.2\tamd64\tii \n"}, true, map[string]string{"MANAGER": "apt,apk", "STRATEGY": "all"},
			"dpkg-query -W -f=${Package}\t${Version}\t${Architecture}\t${db:Status-Abbrev}\n",
			map[string][]pkg{
				"musl":    {{Name: "musl", Version: "1.2", Arch: "amd64", Source: "apt"}, {Name: "musl", Version: "1.2.5-r10", Arch: "x86_64", Source: "apk"}},
				"busybox": {{Name: "busybox", Version: "1.37.0-r18", Arch: "x86_64", Source: "apk"}},
			}},
		{"missing named manager is skipped", nil, true, map[string]string{"MANAGER": "rpm,apk"}, "", map[string][]pkg{
			"musl":    {{Name: "musl", Version: "1.2.5-r10", Arch: "x86_64", Source: "apk"}},
			"busybox": {{Name: "busybox", Version: "1.37.0-r18", Arch: "x86_64", Source: "apk"}},
		}},
	}
	for _, tt := range tests {
		for _, checkOnly := range []string{"false", "true"} {
			t.Run(tt.name+"/checkOnly="+checkOnly, func(t *testing.T) {
				calls := machine(t, tt.programs, tt.files)
				in := map[string]string{"CHECKONLY": checkOnly}
				for k, v := range tt.inputs {
					in[k] = v
				}
				res, outs, log, err := facts(t, in)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(*calls, "|"); got != tt.calls {
					t.Fatalf("calls %q, want %q", got, tt.calls)
				}
				if !reflect.DeepEqual(res, tt.want) {
					t.Fatalf("packages\n%+v\nwant\n%+v", res, tt.want)
				}
				if outs["count"] != strconv.Itoa(len(tt.want)) || outs["json"] == "" {
					t.Fatalf("outputs %v", outs)
				}
				if warned := strings.Contains(log, "type=warning]The package manager rpm is not on this machine"); warned != (tt.name == "missing named manager is skipped") {
					t.Fatalf("warning %v: %s", warned, log)
				}
			})
		}
	}
}

func TestErrors(t *testing.T) {
	for _, tt := range []struct {
		name     string
		programs map[string]string
		files    bool
		inputs   map[string]string
		want     string
	}{
		{"nothing found", nil, false, nil, "no supported package manager found: tried apt, rpm, apk, pacman, portage"},
		{"named one missing", nil, true, map[string]string{"MANAGER": "rpm"}, "tried rpm"},
		{"query fails", map[string]string{"dpkg-query": "FAIL"}, false, nil, "read the apt packages: exited with code 1: broken"},
		{"odd query output", map[string]string{"rpm": "just one field\n"}, false, map[string]string{"MANAGER": "rpm"}, `unexpected line "just one field"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			machine(t, tt.programs, tt.files)
			_, outs, _, err := facts(t, tt.inputs)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %v, want %q", err, tt.want)
			}
			if len(outs) != 0 {
				t.Fatalf("outputs on error: %v", outs)
			}
		})
	}
}

func TestSplitVersion(t *testing.T) {
	for v, want := range map[string][3]string{"1:2.0-3": {"1", "2.0", "3"}, "2.0-3": {"", "2.0", "3"}, "2.0": {"", "2.0", ""}, "x:1-2": {"", "x:1", "2"}} {
		e, ver, rel := splitVersion(v)
		got := [3]string{"", ver, rel}
		if e != nil {
			got[0] = strconv.Itoa(*e)
		}
		if got != want {
			t.Errorf("splitVersion(%q) = %v, want %v", v, got, want)
		}
	}
}
