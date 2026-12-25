// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// The files the named sources read; tests point them at a sandbox.
var (
	dynamicFiles = []string{"/proc/self/mountinfo", "/proc/mounts", "/etc/mtab"}
	staticFiles  = []string{"/etc/fstab"}
	byUUID       = "/dev/disk/by-uuid"
	statfs       = statfsOS
)

// mount is one entry of a source. Size fields are set only for a mount point that is mounted.
type mount struct {
	Mount   string `json:"mount"`
	Device  string `json:"device"`
	Fstype  string `json:"fstype"`
	Options string `json:"options"`
	Dump    int    `json:"dump"`
	Passno  int    `json:"passno"`
	Source  string `json:"source"`
	UUID    string `json:"uuid,omitempty"`
	*Size
	mounted bool
}

type Size struct {
	SizeTotal      uint64 `json:"sizeTotal"`
	SizeAvailable  uint64 `json:"sizeAvailable"`
	BlockSize      uint64 `json:"blockSize"`
	BlockTotal     uint64 `json:"blockTotal"`
	BlockAvailable uint64 `json:"blockAvailable"`
	BlockUsed      uint64 `json:"blockUsed"`
	InodeTotal     uint64 `json:"inodeTotal"`
	InodeAvailable uint64 `json:"inodeAvailable"`
	InodeUsed      uint64 `json:"inodeUsed"`
}

type result struct {
	MountPoints     map[string]*mount `json:"mountPoints"`
	AggregateMounts []*mount          `json:"aggregateMounts,omitempty"`
}

type opts struct {
	devices, fstypes []*regexp.Regexp
	sources          []string // all, static, dynamic or an absolute path
	mountBinary      string   // empty for none
	timeout          time.Duration
	onTimeout        string
	aggregate        bool
}

var validProgram = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]{0,254}$`)

// readInputs checks every input before anything is read.
func readInputs() (opts, error) {
	var o opts
	var err error
	if o.devices, err = patterns("devices"); err != nil {
		return o, err
	}
	if o.fstypes, err = patterns("fstypes"); err != nil {
		return o, err
	}
	o.sources = task.List("sources")
	if len(o.sources) == 0 {
		o.sources = []string{"all"}
	}
	for _, s := range o.sources {
		if s != "all" && s != "static" && s != "dynamic" {
			if err := absPath("sources", s); err != nil {
				return o, fmt.Errorf("%w, or all, static or dynamic", err)
			}
		}
	}
	switch o.mountBinary = task.Input("mountBinary"); {
	case o.mountBinary == "":
		o.mountBinary = "mount"
	case o.mountBinary == "none":
		o.mountBinary = ""
	case strings.HasPrefix(o.mountBinary, "/"):
		if err := absPath("mountBinary", o.mountBinary); err != nil {
			return o, err
		}
	case !validProgram.MatchString(o.mountBinary):
		return o, fmt.Errorf("the input mountBinary %q must be a program name (letters, digits, . _ + -, not starting with -), an absolute path or none", o.mountBinary)
	}
	n, err := task.Int("timeout", 0)
	if err != nil {
		return o, err
	}
	if n < 0 || n > 86400 {
		return o, fmt.Errorf("the input timeout is %d; it must be 0 to 86400 seconds", n)
	}
	o.timeout = time.Duration(n) * time.Second
	if o.onTimeout, err = task.Choice("onTimeout", "error", "warn", "ignore"); err != nil {
		return o, err
	}
	if o.onTimeout == "" {
		o.onTimeout = "error"
	}
	o.aggregate, _, err = task.Bool("includeAggregateMounts")
	return o, err
}

func absPath(input, p string) error {
	if bad(p) || !strings.HasPrefix(p, "/") || slices.Contains(strings.Split(p, "/"), "..") || len(p) > 4096 {
		return fmt.Errorf("the input %s %q must be an absolute path of one line without .. parts", input, p)
	}
	return nil
}

func bad(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f })
}

func patterns(input string) ([]*regexp.Regexp, error) {
	var res []*regexp.Regexp
	for _, p := range task.List(input) {
		re, err := glob(p)
		if bad(p) || len(p) > 4096 || err != nil {
			return nil, fmt.Errorf("the input %s has the pattern %q, which is not a valid one-line pattern", input, p)
		}
		res = append(res, re)
	}
	return res, nil
}

// glob turns a shell-style pattern into a regular expression: * and ? match any text, / included,
// and [...] or [!...] one of a set, as fnmatch does. A [ without its ] is a plain [.
func glob(p string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString(`^(?s:`)
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '*':
			b.WriteString(`.*`)
		case '?':
			b.WriteString(`.`)
		case '[':
			j := i + 1
			if j < len(p) && p[j] == '!' {
				j++
			}
			if j < len(p) && p[j] == ']' {
				j++ // a ] first in the set is part of it
			}
			k := strings.IndexByte(p[j:], ']')
			if k < 0 {
				b.WriteString(`\[`)
				continue
			}
			set := strings.ReplaceAll(p[i+1:j+k], `\`, `\\`)
			if strings.HasPrefix(set, "!") {
				set = "^" + set[1:]
			} else if strings.HasPrefix(set, "^") {
				set = `\` + set
			}
			b.WriteString("[" + strings.NewReplacer("[", `\[`, "]", `\]`).Replace(set) + "]")
			i = j + k
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`)$`)
	return regexp.Compile(b.String())
}

func run() error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	res, err := gather(o)
	if err != nil {
		return err
	}
	task.Log("%d mount points", len(res.MountPoints))
	return infoout.Write("LinuxMountFacts", res, map[string]string{"count": strconv.Itoa(len(res.MountPoints))})
}

// gather reads the sources in order. The first entry of a mount point wins; a later entry from the
// same source is a stacked mount (aggregateMounts), one from another source is the same mount again.
func gather(o opts) (*result, error) {
	res := &result{MountPoints: map[string]*mount{}}
	from := map[string]string{} // mount point -> source of its first entry
	var stacked []string
	seen := map[string]bool{}
	add := func(ms []*mount) {
		for _, m := range ms {
			if !match(o.devices, m.Device) || !match(o.fstypes, m.Fstype) {
				continue
			}
			switch src, ok := from[m.Mount]; {
			case !ok:
				from[m.Mount] = m.Source
				res.MountPoints[m.Mount] = m
			case src == m.Source && o.aggregate:
				res.AggregateMounts = append(res.AggregateMounts, m)
			case src == m.Source:
				stacked = append(stacked, m.Mount)
			}
		}
	}
	readFile := func(p string, mounted bool) error {
		real, err := filepath.EvalSymlinks(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		if seen[real] {
			return nil
		}
		seen[real] = true
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		if filepath.Base(p) == "mountinfo" {
			add(parseMountinfo(string(b), p))
		} else {
			add(parseFstab(string(b), p, mounted))
		}
		return nil
	}
	for _, s := range o.sources {
		var err error
		switch s {
		case "all", "dynamic":
			for _, p := range dynamicFiles {
				if err = readFile(p, true); err != nil {
					return nil, err
				}
			}
			if o.mountBinary != "" && !seen["mount program"] {
				seen["mount program"] = true
				if err = readMountProgram(o, add); err != nil {
					return nil, err
				}
			}
			if s == "all" {
				for _, p := range staticFiles {
					if err = readFile(p, false); err != nil {
						return nil, err
					}
				}
			}
		case "static":
			for _, p := range staticFiles {
				if err = readFile(p, false); err != nil {
					return nil, err
				}
			}
		default:
			if err = readFile(s, filepath.Base(s) != "fstab"); err != nil {
				return nil, err
			}
		}
	}
	if len(stacked) > 0 {
		slices.Sort(stacked)
		task.Log("Mounted more than once, later mounts left out (set includeAggregateMounts to list them): %s", strings.Join(slices.Compact(stacked), ", "))
	}
	if err := addDetails(o, res); err != nil {
		return nil, err
	}
	return res, nil
}

func readMountProgram(o opts, add func([]*mount)) error {
	out, err := mountList(o.mountBinary, o.timeout)
	if errors.Is(err, errTimeout) {
		return timedOut(o, fmt.Sprintf("the mount program %s did not answer within %s", o.mountBinary, o.timeout))
	}
	if err != nil {
		// The files above already give the mounts on Linux; a missing or failing mount program only loses its copy.
		task.Log("Skipped the mount program %s: %v", o.mountBinary, err)
		return nil
	}
	add(parseMountOutput(out, o.mountBinary))
	return nil
}

func timedOut(o opts, msg string) error {
	switch o.onTimeout {
	case "error":
		return errors.New(msg + " (set onTimeout to warn or ignore to go on without it)")
	case "warn":
		task.Warning(msg)
	}
	return nil
}

func match(res []*regexp.Regexp, s string) bool {
	return len(res) == 0 || slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(s) })
}

// addDetails sets the UUID of each entry and the size of each mounted one.
func addDetails(o opts, res *result) error {
	uuids := map[string]string{} // device path -> UUID
	if ents, err := os.ReadDir(byUUID); err == nil {
		for _, e := range ents {
			if dev, err := filepath.EvalSymlinks(filepath.Join(byUUID, e.Name())); err == nil {
				uuids[dev] = e.Name()
			}
		}
	}
	var all []*mount
	for _, k := range slices.Sorted(maps.Keys(res.MountPoints)) {
		all = append(all, res.MountPoints[k])
	}
	all = append(all, res.AggregateMounts...)
	for _, m := range all {
		if u, ok := strings.CutPrefix(m.Device, "UUID="); ok {
			m.UUID = u
		} else if dev, err := filepath.EvalSymlinks(m.Device); err == nil {
			m.UUID = uuids[dev]
		}
		if !m.mounted {
			continue
		}
		s, err := statfsWithin(m.Mount, o.timeout)
		switch {
		case errors.Is(err, errTimeout):
			if err := timedOut(o, fmt.Sprintf("the size of %s did not come within %s", m.Mount, o.timeout)); err != nil {
				return err
			}
		case err != nil:
			task.Debug(fmt.Sprintf("no size for %s: %v", m.Mount, err))
		default:
			m.Size = s
		}
	}
	return nil
}

// statfsWithin reads the size of a mounted file system, giving up after timeout (0: no limit).
// shortcut: a statfs that never returns leaves its goroutine behind, which ends with the task.
func statfsWithin(mount string, timeout time.Duration) (*Size, error) {
	if timeout == 0 {
		return statfs(mount)
	}
	type answer struct {
		s   *Size
		err error
	}
	ch := make(chan answer, 1)
	go func() { s, err := statfs(mount); ch <- answer{s, err} }()
	select {
	case a := <-ch:
		return a.s, a.err
	case <-time.After(timeout):
		return nil, errTimeout
	}
}

var octal = regexp.MustCompile(`\\[0-7]{3}`)

// unescape decodes the \040-style escapes the kernel and fstab use for spaces, tabs and backslashes.
func unescape(s string) string {
	return octal.ReplaceAllStringFunc(s, func(e string) string {
		n, err := strconv.ParseUint(e[1:], 8, 8)
		if err != nil {
			return e // over \377: not a byte, so kept as written
		}
		return string([]byte{byte(n)}) // one byte: \303\251 is the two bytes of é
	})
}

// parseFstab reads fstab-form lines: device, mount point, type, options, dump, pass.
func parseFstab(text, source string, mounted bool) []*mount {
	var ms []*mount
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		m := &mount{Device: unescape(f[0]), Mount: unescape(f[1]), Fstype: f[2], Options: "defaults", Source: source, mounted: mounted}
		if len(f) > 3 {
			m.Options = f[3]
		}
		if len(f) > 4 {
			m.Dump, _ = strconv.Atoi(f[4])
		}
		if len(f) > 5 {
			m.Passno, _ = strconv.Atoi(f[5])
		}
		ms = append(ms, m)
	}
	return ms
}

// parseMountinfo reads /proc/self/mountinfo lines: id, parent, major:minor, root, mount point, options,
// optional fields up to a lone -, then type, device and the file system's own options.
func parseMountinfo(text, source string) []*mount {
	var ms []*mount
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		i := slices.Index(f, "-")
		if i < 6 || len(f) < i+3 {
			continue
		}
		opts := strings.Split(f[5], ",")
		if len(f) > i+3 {
			for _, o := range strings.Split(f[i+3], ",") {
				if o != "rw" && o != "ro" && !slices.Contains(opts, o) {
					opts = append(opts, o)
				}
			}
		}
		ms = append(ms, &mount{Mount: unescape(f[4]), Options: strings.Join(opts, ","), Fstype: f[i+1], Device: unescape(f[i+2]),
			Source: source, mounted: true})
	}
	return ms
}

var mountLine = regexp.MustCompile(`^(.*) on (.*) type (\S+) \((.*)\)$`)

// parseMountOutput reads the mount program's lines: "<device> on <mount point> type <type> (<options>)".
func parseMountOutput(text, source string) []*mount {
	var ms []*mount
	for _, line := range strings.Split(text, "\n") {
		if m := mountLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			ms = append(ms, &mount{Device: m[1], Mount: m[2], Fstype: m[3], Options: m[4], Source: source, mounted: true})
		}
	}
	return ms
}
