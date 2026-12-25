// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

const (
	mountinfo = `22 1 8:1 / / rw,relatime shared:1 - ext4 {dev} rw,errors=remount-ro
23 22 0:5 / /proc rw,nosuid - proc proc rw
24 22 8:2 / /mnt/my\040disk rw - xfs /dev/sdb1 rw,noquota
25 22 0:30 / /mnt/stack rw - tmpfs tmpfs rw,size=1024k
26 25 0:31 / /mnt/stack ro - tmpfs other ro
bad line
`
	procMounts = "/dev/sda1 / ext4 rw,relatime 0 0\nnfs:/x /mnt/nfs nfs4 rw 0 0\n"
	fstab      = `# comment
UUID=1111-2222 / ext4 errors=remount-ro 0 1
/dev/sdc1 /data ext4 defaults,noauto 0 2
/swap none swap
`
	mountOut = "/dev/sda1 on / type ext4 (rw,relatime)\n/dev/sde1 on /mnt/from mount type vfat (rw)\n"
)

var unescapeOut = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// sandbox writes the source files into a temp folder, points the task at them and fakes statfs and mount.
// It returns the folder and the mount points statfs was asked about.
func sandbox(t *testing.T) (string, *[]string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	dev := write("dev/sda1", "")
	info := write("proc/self/mountinfo", strings.ReplaceAll(mountinfo, "{dev}", dev))
	mounts := write("proc/mounts", procMounts)
	mtab := filepath.Join(dir, "etc/mtab")
	os.MkdirAll(filepath.Dir(mtab), 0o755)
	if err := os.Symlink(mounts, mtab); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	ft := write("etc/fstab", fstab)
	uuid := filepath.Join(dir, "dev/disk/by-uuid")
	os.MkdirAll(uuid, 0o755)
	os.Symlink(dev, filepath.Join(uuid, "abcd-ef"))
	oldD, oldS, oldU, oldF, oldM := dynamicFiles, staticFiles, byUUID, statfs, mountList
	t.Cleanup(func() { dynamicFiles, staticFiles, byUUID, statfs, mountList = oldD, oldS, oldU, oldF, oldM })
	dynamicFiles, staticFiles, byUUID = []string{info, mounts, mtab}, []string{ft}, uuid
	var asked []string
	statfs = func(m string) (*Size, error) {
		asked = append(asked, m)
		if m == "/proc" {
			return nil, errors.New("permission denied")
		}
		return &Size{SizeTotal: 4096, BlockSize: 4096, BlockTotal: 1}, nil
	}
	mountList = func(string, time.Duration) (string, error) { return mountOut, nil }
	t.Setenv("MZ_TEMP", t.TempDir())
	return dir, &asked
}

// facts runs the task and returns its result, its outputs and its log.
func facts(t *testing.T, inputs map[string]string) (result, map[string]string, string, error) {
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
	var res result
	if err == nil {
		b, _ := os.ReadFile(outs["resultFile"])
		if jerr := json.Unmarshal(b, &res); jerr != nil {
			t.Fatalf("result file %s: %v", b, jerr)
		}
	}
	return res, outs, out.String(), err
}

func keys(m map[string]*mount) string { return strings.Join(slices.Sorted(maps.Keys(m)), "|") }

func TestAllSources(t *testing.T) {
	for _, checkOnly := range []string{"false", "true"} {
		dir, asked := sandbox(t)
		res, outs, log, err := facts(t, map[string]string{"CHECKONLY": checkOnly})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := keys(res.MountPoints), "/|/data|/mnt/from mount|/mnt/my disk|/mnt/nfs|/mnt/stack|/proc|none"; got != want {
			t.Fatalf("mount points %s, want %s", got, want)
		}
		root := res.MountPoints["/"]
		if root.Device != filepath.Join(dir, "dev/sda1") || root.Fstype != "ext4" || root.Options != "rw,relatime,errors=remount-ro" ||
			root.Source != filepath.Join(dir, "proc/self/mountinfo") || root.UUID != "abcd-ef" || root.Size == nil || root.SizeTotal != 4096 {
			t.Fatalf("/ is %+v", root)
		}
		if d := res.MountPoints["/data"]; d.Size != nil || d.Passno != 2 || d.Options != "defaults,noauto" || d.Source != filepath.Join(dir, "etc/fstab") {
			t.Fatalf("/data (only in fstab) is %+v", d)
		}
		if s := res.MountPoints["none"]; s.Options != "defaults" || s.Size != nil {
			t.Fatalf("swap is %+v", s)
		}
		if s := res.MountPoints["/mnt/stack"]; s.Device != "tmpfs" || res.AggregateMounts != nil {
			t.Fatalf("stack %+v, aggregate %v", s, res.AggregateMounts)
		}
		if p := res.MountPoints["/proc"]; p.Size != nil {
			t.Fatalf("/proc has a size though statfs failed: %+v", p)
		}
		if res.MountPoints["/mnt/from mount"].Source != "mount" {
			t.Fatalf("mount program entry: %+v", res.MountPoints["/mnt/from mount"])
		}
		if !strings.Contains(log, "later mounts left out (set includeAggregateMounts to list them): /mnt/stack") {
			t.Fatalf("no line about the stacked mount: %s", log)
		}
		if outs["count"] != "8" || outs["json"] == "" {
			t.Fatalf("outputs %v", outs)
		}
		if strings.Join(slices.Sorted(slices.Values(*asked)), "|") != "/|/mnt/from mount|/mnt/my disk|/mnt/nfs|/mnt/stack|/proc" {
			t.Fatalf("statfs asked about %q", *asked)
		}
	}
}

func TestAggregate(t *testing.T) {
	sandbox(t)
	res, _, _, err := facts(t, map[string]string{"INCLUDEAGGREGATEMOUNTS": "true", "SOURCES": "dynamic"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AggregateMounts) != 1 || res.AggregateMounts[0].Device != "other" || res.AggregateMounts[0].Options != "ro" {
		t.Fatalf("aggregate %+v", res.AggregateMounts)
	}
	if _, ok := res.MountPoints["/data"]; ok {
		t.Fatal("dynamic read fstab")
	}
}

func TestFilters(t *testing.T) {
	for _, tt := range []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"static", map[string]string{"SOURCES": "static"}, "/|/data|none"},
		{"devices across /", map[string]string{"DEVICES": "*sd?1"}, "/|/data|/mnt/from mount|/mnt/my disk"},
		{"two device patterns", map[string]string{"DEVICES": "/dev/sdb*\nnfs:*"}, "/mnt/my disk|/mnt/nfs"},
		{"fstypes", map[string]string{"FSTYPES": "nfs*, xfs"}, "/mnt/my disk|/mnt/nfs"},
		{"set", map[string]string{"FSTYPES": "[!e]*"}, "/mnt/from mount|/mnt/my disk|/mnt/nfs|/mnt/stack|/proc|none"},
		{"no mount program", map[string]string{"SOURCES": "dynamic", "MOUNTBINARY": "none"}, "/|/mnt/my disk|/mnt/nfs|/mnt/stack|/proc"},
		{"one file", map[string]string{"SOURCES": "{dir}/proc/mounts"}, "/|/mnt/nfs"},
		{"missing file skipped", map[string]string{"SOURCES": "{dir}/nope, static"}, "/|/data|none"},
		{"static then dynamic", map[string]string{"SOURCES": "static,dynamic", "MOUNTBINARY": "none", "FSTYPES": "ext4"}, "/|/data"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := sandbox(t)
			for k, v := range tt.inputs {
				tt.inputs[k] = strings.ReplaceAll(v, "{dir}", dir)
			}
			res, _, _, err := facts(t, tt.inputs)
			if err != nil {
				t.Fatal(err)
			}
			if got := keys(res.MountPoints); got != tt.want {
				t.Fatalf("mount points %s, want %s", got, tt.want)
			}
			if tt.name == "static then dynamic" && res.MountPoints["/"].Size != nil {
				t.Fatal("/ first seen in fstab got a size")
			}
		})
	}
}

func TestTimeouts(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	for _, tt := range []struct {
		name, onTimeout, what string
		wantErr, warn         bool
	}{
		{"statfs error", "", "statfs", true, false},
		{"statfs warn", "warn", "statfs", false, true},
		{"statfs ignore", "ignore", "statfs", false, false},
		{"mount error", "error", "mount", true, false},
		{"mount warn", "warn", "mount", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sandbox(t)
			if tt.what == "statfs" {
				statfs = func(m string) (*Size, error) {
					if m == "/mnt/nfs" {
						<-block
					}
					return &Size{}, nil
				}
			} else {
				mountList = func(string, time.Duration) (string, error) { return "", errTimeout }
			}
			res, _, log, err := facts(t, map[string]string{"TIMEOUT": "1", "ONTIMEOUT": tt.onTimeout})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "onTimeout") {
					t.Fatalf("error %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(log, "type=warning") != tt.warn {
				t.Fatalf("warning %v, log %s", !tt.warn, log)
			}
			if tt.what == "statfs" && (res.MountPoints["/mnt/nfs"].Size != nil || res.MountPoints["/"].Size == nil) {
				t.Fatalf("sizes: nfs %+v, / %+v", res.MountPoints["/mnt/nfs"], res.MountPoints["/"])
			}
		})
	}
}

func TestMountProgramFails(t *testing.T) {
	sandbox(t)
	mountList = func(string, time.Duration) (string, error) { return "", errors.New("not found") }
	res, _, log, err := facts(t, map[string]string{"SOURCES": "dynamic"})
	if err != nil || len(res.MountPoints) != 5 || !strings.Contains(log, "Skipped the mount program mount: not found") {
		t.Fatalf("err %v, %d mount points, log %s", err, len(res.MountPoints), log)
	}
}

func TestGlob(t *testing.T) {
	for _, tt := range []struct {
		pattern, s string
		want       bool
	}{
		{"*", "/dev/sda", true}, {"/dev/*", "/dev/mapper/vg-root", true}, {"sd?", "sda", true}, {"sd?", "sdaa", false},
		{"[ab]x", "bx", true}, {"[!ab]x", "bx", false}, {"[!ab]x", "cx", true}, {"[]]", "]", true}, {"[^]", "^", true},
		{"a[", "a[", true}, {"a.b", "aXb", false}, {"(x)+", "(x)+", true}, {`a\b`, `a\b`, true}, {"ext4", "ext4x", false},
	} {
		re, err := glob(tt.pattern)
		if err != nil {
			t.Fatalf("%q: %v", tt.pattern, err)
		}
		if got := re.MatchString(tt.s); got != tt.want {
			t.Errorf("glob(%q) on %q = %v, want %v", tt.pattern, tt.s, got, tt.want)
		}
	}
}

// Each octal escape is one byte, so escaped UTF-8 comes back as the same text.
func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{`/mnt/my\040disk`: "/mnt/my disk", `/mnt/caf\303\251`: "/mnt/café", `a\134b`: `a\b`, `x\777`: `x\777`} {
		if got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
}
