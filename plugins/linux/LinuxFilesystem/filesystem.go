// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// runner runs a tool with args (args[0] is the tool) and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

// cmdError is a tool that ran and exited with a code other than 0.
type cmdError struct {
	code int
	msg  string
}

func (e *cmdError) Error() string { return e.msg }

// devInfo is what the device path points at.
type devInfo struct {
	path         string // links resolved
	block        bool
	major, minor uint32 // block devices only
	size         int64  // regular files only
}

func (d devInfo) id() string { return fmt.Sprintf("%d:%d", d.major, d.minor) }

// machine is the agent's machine: tools, the device, and /proc, /sys and /etc read under root.
type machine struct {
	root string // "" on a real machine; tests point it at a fake tree
	run  runner
	stat func(string) (devInfo, error)
	euid int
}

// needTool fails when a real run lacks the tool of a change, before r.Change, so it reports no change.
func needTool(r *task.Run, tool string) error {
	if !r.CheckOnly && !onPath(tool) {
		return notOnPath(tool)
	}
	return nil
}

var fstypes = []string{"ext4", "ext3", "xfs", "btrfs", "vfat", "swap"}

var mkfsTool = map[string]string{"ext4": "mkfs.ext4", "ext3": "mkfs.ext3", "xfs": "mkfs.xfs",
	"btrfs": "mkfs.btrfs", "vfat": "mkfs.vfat", "swap": "mkswap"}

// forceFlag lets the tool overwrite another signature; vfat has none (its -F is the FAT size).
var forceFlag = map[string]string{"ext4": "-F", "ext3": "-F", "xfs": "-f", "btrfs": "-f", "swap": "-f"}

var validOpt = regexp.MustCompile(`^-[A-Za-z0-9=,._:-]+$`)

// growSlack is how much bigger than the filesystem the device must be before resizefs grows it.
// shortcut: a fixed margin so a tail the tools cannot use never counts as a change; make it per type if 16 MiB proves too coarse.
const growSlack = 16 << 20

func run(r *task.Run, m *machine) error {
	dev, err := task.Required("device")
	if err != nil {
		return err
	}
	if err := checkPath(dev); err != nil {
		return err
	}
	fstype, err := task.Choice("fstype", fstypes...)
	if err != nil {
		return err
	}
	if fstype == "" {
		return errors.New("the input fstype is required")
	}
	opts, err := parseOpts(task.Input("opts"))
	if err != nil {
		return err
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	resize, _, err := task.Bool("resizefs")
	if err != nil {
		return err
	}

	d, err := m.stat(dev)
	if err != nil {
		return err
	}
	if strings.HasPrefix(d.path, "/proc/") || strings.HasPrefix(d.path, "/sys/") {
		return fmt.Errorf("the input device %s points into %s, not at a device or image file", dev, d.path)
	}
	cur, err := m.probe(d.path)
	if err != nil {
		return err
	}
	if cur.typ == fstype {
		task.Log("%s already holds %s", dev, fstype)
		if resize {
			return m.grow(r, dev, d, fstype)
		}
		return nil
	}

	// Mounted, active swap or in use by another device: never formatted, force or not.
	if err := m.inUse(dev, d); err != nil {
		return err
	}
	held := ""
	switch {
	case cur.ambivalent:
		held = "more than one filesystem signature"
	case cur.typ != "":
		held = "an existing " + cur.typ + " filesystem"
	case cur.pttype != "":
		held = "a " + cur.pttype + " partition table"
	}
	if held != "" && !force {
		return fmt.Errorf("the device %s holds %s; set force to true to overwrite it", dev, held)
	}
	if !force {
		line, err := m.inFstab(d)
		if err != nil {
			return err
		}
		if line != "" {
			return fmt.Errorf("the device %s is listed in /etc/fstab (%s); set force to true to format it anyway", dev, line)
		}
	}
	if d.block && m.euid != 0 && !r.CheckOnly {
		return fmt.Errorf("formatting the block device %s needs root", dev)
	}
	args := []string{mkfsTool[fstype]}
	if held != "" && forceFlag[fstype] != "" {
		args = append(args, forceFlag[fstype])
	}
	args = append(append(args, opts...), "--", d.path)
	what := "create " + fstype + " on " + dev
	if held != "" {
		what += ", overwriting " + held
	}
	if err := needTool(r, args[0]); err != nil {
		return err
	}
	return r.Change(what, func() error {
		if _, err := m.run(args...); err != nil {
			return err
		}
		after, err := m.probe(d.path)
		if err != nil {
			return err
		}
		if after.typ != fstype || after.ambivalent {
			return fmt.Errorf("after %s the device %s shows %q, not %s", args[0], dev, after.typ, fstype)
		}
		return nil
	})
}

// checkPath accepts a clean absolute path only.
func checkPath(p string) error {
	switch {
	case strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("the input device %q holds a control character", p)
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("the input device %q is not an absolute path", p)
	case p == "/" || path.Clean(p) != p:
		return fmt.Errorf("the input device %q is not a clean path to a device or file (no .., // or trailing /)", p)
	}
	return nil
}

// parseOpts splits the extra mkfs options on spaces and accepts only plain option tokens.
func parseOpts(s string) ([]string, error) {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return nil, errors.New("the input opts holds a line break or control character")
	}
	opts := strings.Fields(s)
	for _, o := range opts {
		if o == "--" || !validOpt.MatchString(o) {
			return nil, fmt.Errorf("the input opts has %q: each option must start with - and hold only letters, digits and = , . _ : -", o)
		}
	}
	return opts, nil
}

// signature is what blkid finds on the device.
type signature struct {
	typ, pttype string
	ambivalent  bool
}

// probe reads the device itself, not blkid's cache, so partition tables and clashing signatures show too.
func (m *machine) probe(p string) (signature, error) {
	out, err := m.run("blkid", "-p", "-o", "export", "--", p)
	var ce *cmdError
	switch {
	case errors.As(err, &ce) && ce.code == 2: // nothing found
		return signature{}, nil
	case errors.As(err, &ce) && ce.code == 8: // more than one signature
		return signature{ambivalent: true}, nil
	case err != nil:
		return signature{}, err
	}
	var s signature
	for line := range strings.Lines(out) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "TYPE":
			s.typ = v
		case "PTTYPE":
			s.pttype = v
		}
	}
	return s, nil
}

// readFile reads p under root; a missing file is "" when optional.
func (m *machine) readFile(p string, optional bool) (string, error) {
	b, err := os.ReadFile(m.root + p)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", p, err)
	}
	return string(b), nil
}

// list names the entries of directory p under root, none when it is missing.
func (m *machine) list(p string) []string {
	es, _ := os.ReadDir(m.root + p)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// resolve follows the links of p under root, or returns p when it does not exist.
func (m *machine) resolve(p string) string {
	r, err := filepath.EvalSymlinks(m.root + p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(strings.TrimPrefix(r, m.root))
}

// sysDir is the device's folder in sysfs, by the kernel name its node carries.
func (d devInfo) sysDir() string { return "/sys/class/block/" + path.Base(d.path) }

// identity is the device and its partitions: their device numbers (block devices only) and paths.
func (m *machine) identity(d devInfo) (ids, paths map[string]bool, dirs []string, err error) {
	ids, paths = map[string]bool{}, map[string]bool{d.path: true}
	if !d.block {
		return ids, paths, nil, nil
	}
	base := d.sysDir()
	num, err := m.readFile(base+"/dev", false)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: it is needed to find the partitions of %s", err, d.path)
	}
	if strings.TrimSpace(num) != d.id() {
		return nil, nil, nil, fmt.Errorf("%s is device %s, not %s: name the device by its kernel name, such as /dev/sdb", base, strings.TrimSpace(num), d.id())
	}
	ids[d.id()], dirs = true, []string{base}
	for _, name := range m.list(base) {
		if _, err := os.Stat(m.root + base + "/" + name + "/partition"); err != nil {
			continue
		}
		num, err := m.readFile(base+"/"+name+"/dev", false)
		if err != nil {
			return nil, nil, nil, err
		}
		ids[strings.TrimSpace(num)], paths["/dev/"+name] = true, true
		dirs = append(dirs, base+"/"+name)
	}
	return ids, paths, dirs, nil
}

// mount is one line of /proc/self/mountinfo.
type mount struct{ id, point, source string }

func (m *machine) mounts() ([]mount, error) {
	text, err := m.readFile("/proc/self/mountinfo", false)
	if err != nil {
		return nil, err
	}
	var ms []mount
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		for i := 6; i+2 < len(f); i++ {
			if f[i] == "-" {
				ms = append(ms, mount{f[2], unescape(f[4]), unescape(f[i+2])})
				break
			}
		}
	}
	return ms, nil
}

// matches tells whether a mount is of one of ids or paths, or is mounted over one of paths (a bind mount).
func (m *machine) matches(mt mount, ids, paths map[string]bool) bool {
	return ids[mt.id] || paths[mt.point] || strings.HasPrefix(mt.source, "/") && paths[m.resolve(mt.source)]
}

// inUse fails when the device or one of its partitions is mounted, active swap, held by another
// device (device mapper, RAID, LVM) or attached to a loop device.
func (m *machine) inUse(dev string, d devInfo) error {
	ids, paths, dirs, err := m.identity(d)
	if err != nil {
		return err
	}
	ms, err := m.mounts()
	if err != nil {
		return fmt.Errorf("%w: it is needed to check that %s is not mounted", err, dev)
	}
	for _, mt := range ms {
		if m.matches(mt, ids, paths) {
			return fmt.Errorf("the device %s is mounted (%s at %s); a mounted device is never formatted, even with force", dev, mt.source, mt.point)
		}
	}
	swaps, err := m.readFile("/proc/swaps", true)
	if err != nil {
		return err
	}
	for line := range strings.Lines(swaps) {
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "/") && paths[m.resolve(unescape(f[0]))] {
			return fmt.Errorf("the device %s is active swap (%s); it is never formatted, even with force", dev, unescape(f[0]))
		}
	}
	for _, dir := range dirs {
		if h := m.list(dir + "/holders"); len(h) > 0 {
			return fmt.Errorf("the device %s is in use by %s; it is never formatted, even with force", dev, strings.Join(h, ", "))
		}
	}
	for _, name := range m.list("/sys/block") {
		if !strings.HasPrefix(name, "loop") {
			continue
		}
		back, err := m.readFile("/sys/block/"+name+"/loop/backing_file", true)
		if err != nil {
			return err
		}
		if strings.TrimSuffix(strings.TrimSpace(back), " (deleted)") == d.path {
			return fmt.Errorf("the device %s is attached to /dev/%s; it is never formatted, even with force", dev, name)
		}
	}
	return nil
}

// byLink is where udev links a tag of /etc/fstab.
var byLink = map[string]string{"UUID": "by-uuid", "LABEL": "by-label", "PARTUUID": "by-partuuid", "PARTLABEL": "by-partlabel"}

// inFstab returns the /etc/fstab line that names the device or one of its partitions, or "".
func (m *machine) inFstab(d devInfo) (string, error) {
	text, err := m.readFile("/etc/fstab", true)
	if err != nil {
		return "", err
	}
	_, paths, _, err := m.identity(d)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		spec := unescape(f[0])
		hit := strings.HasPrefix(spec, "/") && paths[m.resolve(spec)]
		if k, v, ok := strings.Cut(spec, "="); ok && byLink[k] != "" && v != "" {
			hit = !strings.Contains(v, "/") && paths[m.resolve("/dev/disk/"+byLink[k]+"/"+v)]
		}
		if hit {
			return strings.TrimSpace(line), nil
		}
	}
	return "", nil
}

// unescape turns the octal escapes of mountinfo, swaps and fstab (\040 for a space) back into bytes.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

var (
	xfsData    = regexp.MustCompile(`data\s+=\s+bsize=(\d+)\s+blocks=(\d+)`)
	btrfsDevid = regexp.MustCompile(`devid\s+(\d+)\s+size\s+(\d+)\s.*\spath\s+(\S+)`)
)

// grow makes a filesystem of the wanted type fill its device, where the tools can.
func (m *machine) grow(r *task.Run, dev string, d devInfo, fstype string) error {
	if fstype == "vfat" || fstype == "swap" {
		task.Warning(fstype + " cannot be grown in place; resizefs leaves it as it is")
		return nil
	}
	devSize := d.size
	if d.block {
		s, err := m.readFile(d.sysDir()+"/size", false)
		if err != nil {
			return err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return fmt.Errorf("the size of %s in %s is %q", dev, d.sysDir(), strings.TrimSpace(s))
		}
		devSize = n * 512
	}
	point := ""
	if fstype == "xfs" || fstype == "btrfs" {
		ms, err := m.mounts()
		if err != nil {
			return err
		}
		ids := map[string]bool{}
		if d.block {
			ids[d.id()] = true
		}
		for _, mt := range ms {
			if m.matches(mt, ids, map[string]bool{d.path: true}) {
				point = mt.point
				break
			}
		}
		if point == "" {
			task.Warning(fstype + " grows only while mounted; mount " + dev + " and run again to grow it")
			return nil
		}
	}
	var fsSize int64
	var args []string
	switch fstype {
	case "ext4", "ext3":
		out, err := m.run("dumpe2fs", "-h", "--", d.path)
		if err != nil {
			return err
		}
		count, size := e2field(out, "Block count"), e2field(out, "Block size")
		if count <= 0 || size <= 0 {
			return fmt.Errorf("dumpe2fs gave no block count or size for %s", dev)
		}
		fsSize, args = count*size, []string{"resize2fs", "--", d.path}
	case "xfs":
		out, err := m.run("xfs_growfs", "-n", point)
		if err != nil {
			return err
		}
		g := xfsData.FindStringSubmatch(out)
		if g == nil {
			return fmt.Errorf("xfs_growfs gave no data size for %s", point)
		}
		bsize, _ := strconv.ParseInt(g[1], 10, 64)
		blocks, _ := strconv.ParseInt(g[2], 10, 64)
		fsSize, args = bsize*blocks, []string{"xfs_growfs", "-d", point}
	case "btrfs":
		out, err := m.run("btrfs", "filesystem", "show", "--raw", point)
		if err != nil {
			return err
		}
		for line := range strings.Lines(out) {
			if g := btrfsDevid.FindStringSubmatch(line); g != nil && m.resolve(g[3]) == d.path {
				fsSize, _ = strconv.ParseInt(g[2], 10, 64)
				args = []string{"btrfs", "filesystem", "resize", g[1] + ":max", point}
			}
		}
		if args == nil {
			return fmt.Errorf("btrfs filesystem show lists no device %s at %s", dev, point)
		}
	}
	if devSize-fsSize < growSlack {
		task.Log("The filesystem fills %s (%d of %d bytes)", dev, fsSize, devSize)
		return nil
	}
	if d.block && m.euid != 0 && !r.CheckOnly {
		return fmt.Errorf("growing the filesystem on %s needs root", dev)
	}
	if err := needTool(r, args[0]); err != nil {
		return err
	}
	return r.Change(fmt.Sprintf("grow %s on %s from %d to %d bytes", fstype, dev, fsSize, devSize), func() error {
		_, err := m.run(args...)
		return err
	})
}

// e2field reads a number from dumpe2fs -h output, 0 when missing.
func e2field(out, name string) int64 {
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == name {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}
