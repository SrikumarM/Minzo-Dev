// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers the read-only tools from its fields and records every other call.
type fake struct {
	sig    string // blkid -o export output; "" is nothing found
	code   int    // blkid exit code, such as 8 for clashing signatures
	dumpe  string
	xfs    string
	btrfs  string
	after  string // blkid output after mkfs; "" means the new type
	fail   error  // returned by every changing call
	calls  []string
	failOn string // a read-only tool that fails
}

func (f *fake) run(args ...string) (string, error) {
	if args[0] == f.failOn {
		return "", fmt.Errorf("%s is not on PATH", args[0])
	}
	switch {
	case args[0] == "blkid":
		if f.code != 0 {
			return "", &cmdError{f.code, "blkid: ambivalent"}
		}
		if f.sig == "" {
			return "", &cmdError{2, ""}
		}
		return f.sig, nil
	case args[0] == "dumpe2fs":
		return f.dumpe, nil
	case args[0] == "xfs_growfs" && args[1] == "-n":
		return f.xfs, nil
	case args[0] == "btrfs" && args[2] == "show":
		return f.btrfs, nil
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.fail != nil {
		return "", f.fail
	}
	if t, ok := strings.CutPrefix(args[0], "mkfs."); ok || args[0] == "mkswap" {
		if !ok {
			t = "swap"
		}
		f.sig, f.code = "TYPE="+t+"\n", 0
		if f.after != "" {
			f.sig = f.after
		}
	}
	return "", nil
}

// devices is the fake machine's devices: an image file, a disk 8:16 and its partition 8:17.
var devices = map[string]devInfo{
	"/data/img": {path: "/data/img", size: 64 << 20},
	"/data/big": {path: "/data/big", size: 96 << 20},
	"/dev/sdb":  {path: "/dev/sdb", block: true, major: 8, minor: 16},
	"/dev/sdb1": {path: "/dev/sdb1", block: true, major: 8, minor: 17},
	"/dev/dir":  {path: "/proc/self/mem"},
}

func fakeStat(p string) (devInfo, error) {
	if d, ok := devices[p]; ok {
		return d, nil
	}
	return devInfo{}, fmt.Errorf("the device %s does not exist", p)
}

// baseTree is a machine with nothing mounted but /, no swap, and the disk sdb with one partition.
var baseTree = map[string]string{
	"proc/self/mountinfo":                  "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n",
	"proc/swaps":                           "Filename\tType\tSize\tUsed\tPriority\n",
	"sys/class/block/sdb/dev":              "8:16\n",
	"sys/class/block/sdb/size":             "196608\n",
	"sys/class/block/sdb/sdb1/partition":   "1\n",
	"sys/class/block/sdb/sdb1/dev":         "8:17\n",
	"sys/class/block/sdb/sdb1/holders/":    "",
	"sys/class/block/sdb/holders/":         "",
	"sys/class/block/sdb/queue/rotational": "0\n",
	"sys/class/block/sdb1/dev":             "8:17\n",
	"sys/class/block/sdb1/size":            "131072\n",
	"sys/class/block/sdb1/holders/":        "",
	"sys/block/loop0/loop/":                "",
}

// tree writes files under a new root; a name ending in / is a folder, an empty value with no / removes it.
func tree(t testing.TB, extra map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for k, v := range baseTree {
		files[k] = v
	}
	for k, v := range extra {
		files[k] = v
		if v == "-" {
			delete(files, k)
		}
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type tc struct {
	name      string
	inputs    map[string]string
	f         fake
	files     map[string]string
	euid      int
	checkOnly bool
	calls     string
	changed   bool
	err       string
}

func runCase(t *testing.T, c tc) {
	t.Helper()
	task.Out = io.Discard
	in := map[string]string{"DEVICE": "/data/img", "FSTYPE": "ext4"}
	for k, v := range c.inputs {
		in[k] = v
	}
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
	f := c.f
	m := &machine{root: tree(t, c.files), run: f.run, stat: fakeStat, euid: c.euid}
	r := &task.Run{CheckOnly: c.checkOnly}
	err := run(r, m)
	if c.err != "" {
		if err == nil || !strings.Contains(err.Error(), c.err) || len(f.calls) != 0 || r.Changed {
			t.Fatalf("err %v calls %q changed %v; want an error with %q and no change", err, f.calls, r.Changed, c.err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, "|"); got != c.calls || r.Changed != c.changed {
		t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, c.calls, c.changed)
	}
}

func TestCreate(t *testing.T) {
	ext4 := fake{sig: "TYPE=ext4\nUUID=1\n"}
	xfs := fake{sig: "TYPE=xfs\n"}
	gpt := fake{sig: "PTTYPE=gpt\nPTUUID=2\n"}
	force := map[string]string{"FORCE": "true"}
	for _, c := range []tc{
		{name: "create on an empty image", calls: "mkfs.ext4 -- /data/img", changed: true},
		{name: "same type is kept", f: ext4},
		{name: "checkOnly changes nothing", checkOnly: true, changed: true},
		{name: "fstype matched without case", inputs: map[string]string{"FSTYPE": "EXT4"}, f: ext4},
		{name: "ext3", inputs: map[string]string{"FSTYPE": "ext3"}, calls: "mkfs.ext3 -- /data/img", changed: true},
		{name: "xfs", inputs: map[string]string{"FSTYPE": "xfs"}, calls: "mkfs.xfs -- /data/img", changed: true},
		{name: "btrfs", inputs: map[string]string{"FSTYPE": "btrfs"}, calls: "mkfs.btrfs -- /data/img", changed: true},
		{name: "vfat", inputs: map[string]string{"FSTYPE": "vfat"}, calls: "mkfs.vfat -- /data/img", changed: true},
		{name: "swap", inputs: map[string]string{"FSTYPE": "swap"}, calls: "mkswap -- /data/img", changed: true},
		{name: "extra options", inputs: map[string]string{"OPTS": " -Ldata  -Elazy_itable_init=0 "},
			calls: "mkfs.ext4 -Ldata -Elazy_itable_init=0 -- /data/img", changed: true},
		{name: "other type fails without force", f: xfs, err: "holds an existing xfs filesystem; set force"},
		{name: "other type with force", inputs: force, f: xfs, calls: "mkfs.ext4 -F -- /data/img", changed: true},
		{name: "other type with force, checkOnly", inputs: force, f: xfs, checkOnly: true, changed: true},
		{name: "xfs over ext4 with force", inputs: map[string]string{"FSTYPE": "xfs", "FORCE": "true"}, f: ext4,
			calls: "mkfs.xfs -f -- /data/img", changed: true},
		{name: "vfat takes no force flag", inputs: map[string]string{"FSTYPE": "vfat", "FORCE": "true"}, f: ext4,
			calls: "mkfs.vfat -- /data/img", changed: true},
		{name: "swap over ext4 with force", inputs: map[string]string{"FSTYPE": "swap", "FORCE": "true"}, f: ext4,
			calls: "mkswap -f -- /data/img", changed: true},
		{name: "partition table fails without force", f: gpt, err: "holds a gpt partition table"},
		{name: "partition table with force", inputs: force, f: gpt, calls: "mkfs.ext4 -F -- /data/img", changed: true},
		{name: "clashing signatures fail without force", f: fake{code: 8}, err: "more than one filesystem signature"},
		{name: "clashing signatures with force", inputs: force, f: fake{code: 8}, calls: "mkfs.ext4 -F -- /data/img", changed: true},
		{name: "block device as root", inputs: map[string]string{"DEVICE": "/dev/sdb"}, calls: "mkfs.ext4 -- /dev/sdb", changed: true},
		{name: "block device needs root", inputs: map[string]string{"DEVICE": "/dev/sdb"}, euid: 1000, err: "needs root"},
		{name: "block device checkOnly without root", inputs: map[string]string{"DEVICE": "/dev/sdb"}, euid: 1000, checkOnly: true, changed: true},
		{name: "image file without root", euid: 1000, calls: "mkfs.ext4 -- /data/img", changed: true},
	} {
		t.Run(c.name, func(t *testing.T) { runCase(t, c) })
	}
}

func TestInUse(t *testing.T) {
	force := map[string]string{"FORCE": "true", "DEVICE": "/dev/sdb"}
	sdb := map[string]string{"DEVICE": "/dev/sdb"}
	mi := func(line string) map[string]string {
		return map[string]string{"proc/self/mountinfo": baseTree["proc/self/mountinfo"] + line + "\n"}
	}
	for _, c := range []tc{
		{name: "disk mounted, force or not", inputs: force, files: mi("30 22 8:16 / /mnt/data rw - ext4 /dev/sdb rw"), err: "is mounted (/dev/sdb at /mnt/data)"},
		{name: "partition mounted", inputs: force, files: mi("30 22 8:17 / /mnt/p1 rw - ext4 /dev/sdb1 rw"), err: "is mounted"},
		{name: "btrfs mount found by source", inputs: force, files: mi("30 22 0:45 / /mnt/b rw - btrfs /dev/sdb rw"), err: "is mounted"},
		{name: "mount point with a space", inputs: force, files: mi(`30 22 8:16 / /mnt/my\040data rw - ext4 /dev/sdb rw`), err: "at /mnt/my data"},
		{name: "partition mounted, checkOnly", inputs: force, checkOnly: true, files: mi("30 22 8:17 / /p rw - ext4 /dev/sdb1 rw"), err: "is mounted"},
		{name: "image file mounted", inputs: map[string]string{"FORCE": "true"}, files: mi("30 22 7:0 / /mnt/i rw - ext4 /data/img rw"), err: "is mounted"},
		{name: "image file bind-mounted over", inputs: map[string]string{"FORCE": "true"}, files: mi("30 22 8:1 /srv/x /data/img rw - ext4 /dev/sda1 rw"), err: "at /data/img"},
		{name: "image file's own filesystem does not count", files: mi("30 22 8:16 / /data rw - ext4 /dev/sdb rw"), calls: "mkfs.ext4 -- /data/img", changed: true},
		{name: "partition is active swap", inputs: force, files: map[string]string{"proc/swaps": baseTree["proc/swaps"] + "/dev/sdb1 partition 1024 0 -2\n"}, err: "active swap"},
		{name: "image is active swap", inputs: map[string]string{"FORCE": "true"}, files: map[string]string{"proc/swaps": baseTree["proc/swaps"] + "/data/img file 1024 0 -2\n"}, err: "active swap"},
		{name: "disk held by device mapper", inputs: force, files: map[string]string{"sys/class/block/sdb/holders/dm-0/": ""}, err: "in use by dm-0"},
		{name: "partition held by RAID", inputs: force, files: map[string]string{"sys/class/block/sdb/sdb1/holders/md0/": ""}, err: "in use by md0"},
		{name: "image attached to a loop device", inputs: map[string]string{"FORCE": "true"}, files: map[string]string{"sys/block/loop0/loop/backing_file": "/data/img\n"}, err: "attached to /dev/loop0"},
		{name: "other loop file is fine", files: map[string]string{"sys/block/loop0/loop/backing_file": "/data/other\n"}, calls: "mkfs.ext4 -- /data/img", changed: true},
		{name: "no mountinfo, no format", files: map[string]string{"proc/self/mountinfo": "-"}, err: "cannot read /proc/self/mountinfo"},
		{name: "no sysfs folder for a disk", inputs: sdb, files: map[string]string{"sys/class/block/sdb/dev": "-"}, err: "cannot read /sys/class/block/sdb/dev"},
		{name: "node named apart from the kernel", inputs: sdb, files: map[string]string{"sys/class/block/sdb/dev": "8:32\n"}, err: "is device 8:32, not 8:16"},
		{name: "no swaps file is fine", files: map[string]string{"proc/swaps": "-"}, calls: "mkfs.ext4 -- /data/img", changed: true},
		{name: "disk in fstab", inputs: sdb, files: map[string]string{"etc/fstab": "# x\n/dev/sdb /srv ext4 defaults 0 2\n"}, err: "listed in /etc/fstab (/dev/sdb /srv"},
		{name: "partition in fstab", inputs: sdb, files: map[string]string{"etc/fstab": "/dev/sdb1 /srv ext4 defaults 0 2\n"}, err: "listed in /etc/fstab"},
		{name: "image in fstab", files: map[string]string{"etc/fstab": "/data/img none swap sw 0 0\n"}, err: "listed in /etc/fstab"},
		{name: "fstab with force", inputs: force, files: map[string]string{"etc/fstab": "/dev/sdb /srv ext4 defaults 0 2\n"}, calls: "mkfs.ext4 -- /dev/sdb", changed: true},
		{name: "fstab names others only", inputs: sdb, files: map[string]string{"etc/fstab": "UUID=abc / ext4 defaults 0 1\n/dev/sdc /x ext4 defaults 0 0\n"}, calls: "mkfs.ext4 -- /dev/sdb", changed: true},
		{name: "commented fstab line", inputs: sdb, files: map[string]string{"etc/fstab": "#/dev/sdb /srv ext4 defaults 0 2\n"}, calls: "mkfs.ext4 -- /dev/sdb", changed: true},
	} {
		t.Run(c.name, func(t *testing.T) { runCase(t, c) })
	}
}

// A tag in /etc/fstab counts through udev's link to the partition.
func TestFstabByUUIDLink(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_DEVICE", "/dev/sdb")
	t.Setenv("INPUT_FSTYPE", "ext4")
	root := tree(t, map[string]string{"etc/fstab": "UUID=1234-ab /srv ext4 defaults 0 2\n", "dev/sdb1": "", "dev/disk/by-uuid/": ""})
	if err := os.Symlink("../../sdb1", filepath.Join(root, "dev", "disk", "by-uuid", "1234-ab")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	f := &fake{}
	err := run(&task.Run{}, &machine{root: root, run: f.run, stat: fakeStat})
	if err == nil || !strings.Contains(err.Error(), "listed in /etc/fstab") || len(f.calls) != 0 {
		t.Fatalf("err %v calls %q", err, f.calls)
	}
}

func TestGrow(t *testing.T) {
	resize := func(kv ...string) map[string]string {
		m := map[string]string{"RESIZEFS": "true"}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	e2 := func(blocks int) fake {
		return fake{sig: "TYPE=ext4\n", dumpe: fmt.Sprintf("Filesystem volume name:   <none>\nBlock count:              %d\nBlock size:               1024\n", blocks)}
	}
	mounted := func(fstype, src string) map[string]string {
		return map[string]string{"proc/self/mountinfo": baseTree["proc/self/mountinfo"] + "30 22 0:45 / /mnt/x rw - " + fstype + " " + src + " rw\n"}
	}
	xfs := fake{sig: "TYPE=xfs\n", xfs: "meta-data=/dev/sdb isize=512 agcount=4\ndata     =                       bsize=4096   blocks=16384, imaxpct=25\n"}
	btrfs := fake{sig: "TYPE=btrfs\n", btrfs: "Label: none  uuid: 1\n\tTotal devices 1 FS bytes used 1\n\tdevid    1 size 67108864 used 1 path /dev/sdb\n"}
	for _, c := range []tc{
		{name: "ext4 image grows", inputs: resize("DEVICE", "/data/big"), f: e2(65536), calls: "resize2fs -- /data/big", changed: true},
		{name: "ext4 image that fills its file", inputs: resize("DEVICE", "/data/big"), f: e2(98304)},
		{name: "a tail under 16 MiB is left", inputs: resize("DEVICE", "/data/big"), f: e2(98304 - 16383)},
		{name: "grow checkOnly", inputs: resize("DEVICE", "/data/big"), f: e2(65536), checkOnly: true, changed: true},
		{name: "resizefs false leaves it", inputs: map[string]string{"DEVICE": "/data/big"}, f: e2(65536)},
		{name: "ext4 disk grows from sysfs size", inputs: resize("DEVICE", "/dev/sdb"), f: e2(65536), calls: "resize2fs -- /dev/sdb", changed: true},
		{name: "ext4 disk grows mounted", inputs: resize("DEVICE", "/dev/sdb"), f: e2(65536), files: mounted("ext4", "/dev/sdb"), calls: "resize2fs -- /dev/sdb", changed: true},
		{name: "growing a disk needs root", inputs: resize("DEVICE", "/dev/sdb"), f: e2(65536), euid: 1000, err: "needs root"},
		{name: "bad dumpe2fs output", inputs: resize("DEVICE", "/data/big"), f: fake{sig: "TYPE=ext4\n", dumpe: "nothing\n"}, err: "no block count"},
		{name: "xfs unmounted is left", inputs: resize("DEVICE", "/dev/sdb", "FSTYPE", "xfs"), f: xfs},
		{name: "xfs mounted grows", inputs: resize("DEVICE", "/dev/sdb", "FSTYPE", "xfs"), f: xfs, files: mounted("xfs", "/dev/sdb"), calls: "xfs_growfs -d /mnt/x", changed: true},
		{name: "btrfs mounted grows", inputs: resize("DEVICE", "/dev/sdb", "FSTYPE", "btrfs"), f: btrfs, files: mounted("btrfs", "/dev/sdb"), calls: "btrfs filesystem resize 1:max /mnt/x", changed: true},
		{name: "btrfs lists another device", inputs: resize("DEVICE", "/dev/sdb1", "FSTYPE", "btrfs"), f: btrfs, files: mounted("btrfs", "/dev/sdb1"), err: "lists no device"},
		{name: "vfat is never grown", inputs: resize("DEVICE", "/data/big", "FSTYPE", "vfat"), f: fake{sig: "TYPE=vfat\n"}},
		{name: "swap is never grown", inputs: resize("DEVICE", "/data/big", "FSTYPE", "swap"), f: fake{sig: "TYPE=swap\n"}},
	} {
		t.Run(c.name, func(t *testing.T) { runCase(t, c) })
	}
}

// The tests run on fakes, so every tool is on PATH unless a test says otherwise.
func init() { onPath = func(string) bool { return true } }

// A missing mkfs or grow tool fails before r.Change: nothing ran, and changed stays false.
func TestMissingChangeTool(t *testing.T) {
	task.Out = io.Discard
	defer func() { onPath = func(string) bool { return true } }()
	onPath = func(name string) bool { return name != "mkfs.ext4" }
	t.Setenv("INPUT_DEVICE", "/data/img")
	t.Setenv("INPUT_FSTYPE", "ext4")
	f := &fake{}
	r := &task.Run{}
	if err := run(r, &machine{root: tree(t, nil), run: f.run, stat: fakeStat}); err == nil || !strings.Contains(err.Error(), "mkfs.ext4 is not on PATH: install e2fsprogs") || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	// checkOnly runs no tool that changes anything, so it needs none.
	r = &task.Run{CheckOnly: true}
	if err := run(r, &machine{root: tree(t, nil), run: f.run, stat: fakeStat}); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}

func TestToolErrors(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_DEVICE", "/data/img")
	t.Setenv("INPUT_FSTYPE", "ext4")
	root := tree(t, nil)

	f := &fake{failOn: "blkid"}
	if err := run(&task.Run{}, &machine{root: root, run: f.run, stat: fakeStat}); err == nil || !strings.Contains(err.Error(), "blkid is not on PATH") {
		t.Errorf("missing blkid: %v", err)
	}
	boom := errors.New("mkfs.ext4 is not on PATH: install e2fsprogs")
	f = &fake{fail: boom}
	if err := run(&task.Run{}, &machine{root: root, run: f.run, stat: fakeStat}); !errors.Is(err, boom) {
		t.Errorf("missing mkfs: %v", err)
	}
	f = &fake{after: "TYPE=xfs\n"}
	if err := run(&task.Run{}, &machine{root: root, run: f.run, stat: fakeStat}); err == nil || !strings.Contains(err.Error(), `shows "xfs", not ext4`) {
		t.Errorf("post-check: %v", err)
	}
	f = &fake{}
	r := &task.Run{}
	if err := run(r, &machine{root: root, run: f.run, stat: func(string) (devInfo, error) { return devInfo{}, fs.ErrPermission }}); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("stat: %v", err)
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{`/a\040b`: "/a b", `/a\011b\134`: "/a\tb\\", `/x\`: `/x\`, `/x\9`: `/x\9`, `/plain`: "/plain"} {
		if got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
}
