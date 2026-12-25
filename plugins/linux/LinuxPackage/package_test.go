// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake has the given tools on PATH and packages installed, answers the upgrade query with sim, and
// records every call that would change the machine.
type fake struct {
	tools     string            // space separated
	installed map[string]string // package -> dpkg statuses, one per arch split by |; any value counts for rpm and apk; "provides:x" is a name only rpm --whatprovides sees
	sim       string
	simCode   int
	calls     []string
}

func (f *fake) has(name string) bool { return strings.Contains(" "+f.tools+" ", " "+name+" ") }

func (f *fake) run(name string, args ...string) (string, int, error) {
	line := name + " " + strings.Join(args, " ")
	pkg := args[len(args)-1]
	switch {
	case name == "dpkg-query":
		if s, ok := f.installed[pkg]; ok {
			sep := "" // dpkg-query writes the format once per arch, with no separator of its own
			if strings.HasSuffix(args[1], `\n`) {
				sep = "\n"
			}
			return strings.ReplaceAll(s, "|", sep) + sep, 0, nil
		}
		return "", 1, errors.New("no packages found")
	case name == "rpm", name == "apk" && args[0] == "info":
		if f.installed[pkg] != "" || slices.Contains(args, "--whatprovides") && f.installed["provides:"+pkg] != "" {
			return "", 0, nil
		}
		return "", 1, errors.New("not installed")
	case strings.Contains(line, " -s "), strings.Contains(line, "check-update"), strings.Contains(line, "list-updates"):
		if f.simCode != 0 {
			return f.sim, f.simCode, errors.New("exit code")
		}
		return f.sim, 0, nil
	}
	f.calls = append(f.calls, line)
	return "", 0, nil
}

const ok = "install ok installed"

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, tools string
		installed   map[string]string
		inputs      map[string]string
		sim         string
		simCode     int
		checkOnly   bool
		calls       string
		changed     bool
	}{
		{"install the missing one", "apt-get", map[string]string{"git": ok}, nil, "", 0, false, "apt-get -o DPkg::Lock::Timeout=600 install -y curl", true},
		{"all installed", "apt-get", map[string]string{"git": ok, "curl": ok}, nil, "", 0, false, "", false},
		{"config files left is not installed", "apt-get", map[string]string{"git": ok, "curl": "deinstall ok config-files"},
			map[string]string{"STATE": "absent"}, "", 0, false, "apt-get -o DPkg::Lock::Timeout=600 remove -y git", true},
		{"absent and none installed", "apt-get", nil, map[string]string{"STATE": "absent"}, "", 0, false, "", false},
		{"latest installs and upgrades", "apt-get", map[string]string{"git": ok}, map[string]string{"STATE": "latest"},
			"Inst git [1:2.47-1] (1:2.47-2 Debian:13/stable [amd64])\nConf git (1:2.47-2 Debian:13/stable [amd64])\n", 0, false,
			"apt-get -o DPkg::Lock::Timeout=600 install -y curl|apt-get -o DPkg::Lock::Timeout=600 install -y --only-upgrade git", true},
		{"latest and newest already", "apt-get", map[string]string{"git": ok, "curl": ok}, map[string]string{"STATE": "latest"},
			"git is already the newest version (1:2.47-2).\n", 0, false, "", false},
		{"dnf upgrade", "dnf yum", map[string]string{"git": "y", "curl": "y"}, map[string]string{"STATE": "latest"},
			"\ngit.x86_64   2.47.1-1.fc41   updates\n", 100, false, "dnf upgrade -y git", true},
		{"dnf wrapped line", "dnf", map[string]string{"git": "y", "curl": "y"}, map[string]string{"STATE": "latest"},
			"curl.x86_64\n      8.9.1-3.fc41   updates\n", 100, false, "dnf upgrade -y curl", true},
		{"dnf no updates", "dnf", map[string]string{"git": "y", "curl": "y"}, map[string]string{"STATE": "latest"}, "", 0, false, "", false},
		{"yum when no dnf", "yum", map[string]string{"git": "y"}, nil, "", 0, false, "yum install -y curl", true},
		{"zypper upgrade", "zypper", map[string]string{"git": "y", "curl": "y"}, map[string]string{"STATE": "latest"},
			"v | repo-oss | git | 2.46-1.1 | 2.47-1.1 | x86_64\nv | repo-oss | vim | 9.0 | 9.1 | x86_64\n", 0, false, "zypper -n update git", true},
		{"zypper remove", "zypper", map[string]string{"git": "y"}, map[string]string{"STATE": "absent"}, "", 0, false, "zypper -n remove git", true},
		{"apk add", "apk", map[string]string{"git": "y"}, nil, "", 0, false, "apk add curl", true},
		{"apk upgrade", "apk", map[string]string{"git": "y", "curl": "y"}, map[string]string{"STATE": "latest"},
			"(1/1) Upgrading curl (8.5.0-r0 -> 8.6.0-r0)\nOK: 10 MiB in 20 packages\n", 0, false, "apk add -u curl", true},
		{"checkOnly changes nothing", "apt-get", nil, map[string]string{"UPDATECACHE": "true"}, "", 0, true, "", true},
		{"cache update alone is no change", "apt-get", map[string]string{"git": ok, "curl": ok}, map[string]string{"UPDATECACHE": "true"},
			"", 0, false, "apt-get -o DPkg::Lock::Timeout=600 update", false},
		{"multi-arch with config files left on one arch", "apt-get", map[string]string{"git": ok, "curl": ok + "|deinstall ok config-files"}, nil, "", 0, false, "", false},
		{"rpm name provided by another package", "dnf", map[string]string{"git": "y", "provides:curl": "y"}, nil, "", 0, false, "", false},
		{"latest checks real names only", "dnf", map[string]string{"git": "y", "provides:curl": "y"}, map[string]string{"STATE": "latest"}, "", 0, false, "dnf install -y curl", true},
		{"absent removes real names only", "dnf", map[string]string{"git": "y", "provides:curl": "y"}, map[string]string{"STATE": "absent"}, "", 0, false, "dnf remove -y git", true},
		{"one call for all missing", "apt-get", nil, nil, "", 0, false, "apt-get -o DPkg::Lock::Timeout=600 install -y git curl", true},
		{"use yum where dnf is first", "dnf yum", map[string]string{"git": "y"}, map[string]string{"USE": "yum"}, "", 0, false, "yum install -y curl", true},
		{"use apt", "dnf apt-get", map[string]string{"git": ok}, map[string]string{"USE": "apt"}, "", 0, false, "apt-get -o DPkg::Lock::Timeout=600 install -y curl", true},
		{"use auto takes the first", "dnf yum", map[string]string{"git": "y"}, map[string]string{"USE": "auto"}, "", 0, false, "dnf install -y curl", true},
		{"use apk, checkOnly", "apt-get apk", map[string]string{"git": "y"}, map[string]string{"USE": "APK"}, "", 0, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAMES", "git, curl")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{tools: tt.tools, installed: tt.installed, sim: tt.sim, simCode: tt.simCode}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.run, f.has); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, tools string
		inputs      map[string]string
		want        string
	}{
		{"names required", "apt-get", map[string]string{}, "names is required"},
		{"option as a name", "apt-get", map[string]string{"NAMES": "curl, --purge"}, "not valid"},
		{"space in a name", "apt-get", map[string]string{"NAMES": "curl\nmy pkg"}, "not valid"},
		{"bad state", "apt-get", map[string]string{"NAMES": "curl", "STATE": "removed"}, "not one of"},
		{"no package manager", "", map[string]string{"NAMES": "curl"}, "no package manager"},
		{"use a manager not on PATH", "apt-get", map[string]string{"NAMES": "curl", "USE": "dnf"}, "use is dnf, but dnf is not on PATH"},
		{"use apt without apt-get", "apk", map[string]string{"NAMES": "curl", "USE": "apt"}, "apt-get is not on PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{tools: tt.tools}
			err := run(&task.Run{}, f.run, f.has)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestQueryError(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAMES", "curl")
	boom := errors.New("dpkg-query: database locked")
	sh := func(string, ...string) (string, int, error) { return "", 2, boom }
	if err := run(&task.Run{}, sh, func(n string) bool { return n == "apt-get" }); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}
