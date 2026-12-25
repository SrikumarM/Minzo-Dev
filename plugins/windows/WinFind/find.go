// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// entry is what a stat of one path gives, without following a link.
type entry struct {
	Name                        string
	Mode                        fs.FileMode
	Size                        int64
	Attrs                       uint32 // the Win32 FILE_ATTRIBUTE_* bits
	Created, Accessed, Modified time.Time
}

// system is every read WinFind makes; nothing in it changes anything.
type system interface {
	Lstat(path string) (entry, error)     // an error matching fs.ErrNotExist when missing
	ReadDir(dir string) ([]entry, error)  // the entries of dir as Lstat gives them, sorted by name; on an error, those read before it
	Readlink(path string) (string, error) // the target of a symbolic link or junction
	Real(path string) (string, error)     // the path with every link resolved
	Owner(path string) (string, error)    // DOMAIN\name of the path itself
	Open(path string) (io.ReadCloser, error)
}

const (
	attrReadOnly  = 0x1
	attrHidden    = 0x2
	attrDirectory = 0x10
	attrArchive   = 0x20
	attrReparse   = 0x400
	attrRemote    = 0x1000 | 0x40000 | 0x400000 // Offline, RecallOnOpen, RecallOnDataAccess
)

// attrNames are the Win32 attribute bits by the names .NET and PowerShell give them, in bit order.
var attrNames = []struct {
	bit  uint32
	name string
}{
	{0x1, "ReadOnly"}, {0x2, "Hidden"}, {0x4, "System"}, {0x10, "Directory"}, {0x20, "Archive"}, {0x40, "Device"},
	{0x80, "Normal"}, {0x100, "Temporary"}, {0x200, "SparseFile"}, {0x400, "ReparsePoint"}, {0x800, "Compressed"},
	{0x1000, "Offline"}, {0x2000, "NotContentIndexed"}, {0x4000, "Encrypted"}, {0x8000, "IntegrityStream"},
	{0x10000, "Virtual"}, {0x20000, "NoScrubData"}, {0x40000, "RecallOnOpen"}, {0x80000, "Pinned"},
	{0x100000, "Unpinned"}, {0x400000, "RecallOnDataAccess"},
}

// attributes names the bits of a as PowerShell prints them, with any unknown bits as one hex number at the end.
func attributes(a uint32) string {
	var names []string
	for _, n := range attrNames {
		if a&n.bit != 0 {
			names = append(names, n.name)
			a &^= n.bit
		}
	}
	if a != 0 {
		names = append(names, fmt.Sprintf("0x%X", a))
	}
	return strings.Join(names, ", ")
}

type inputs struct {
	paths                                []string
	patterns, excludes                   []func(string) bool
	fileType, ageStamp, algo             string
	age, size                            *int64 // nil when not set; a negative value means "at most"
	recurse, hidden, follow, getChecksum bool
	depth                                int // 0 is no limit
}

// lines splits a multiLine input into its non-empty lines, trimmed. Commas are kept: they are valid in names and patterns.
func lines(name string) []string {
	var out []string
	for _, l := range strings.Split(task.Input(name), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// readInputs checks every input before anything is read.
func readInputs() (inputs, error) {
	var in inputs
	var err error
	if in.paths = lines("paths"); len(in.paths) == 0 {
		return in, errors.New("the input paths is required")
	}
	for _, p := range in.paths {
		if err := check.Path("paths", p); err != nil {
			return in, err
		}
	}
	regex, _, err := task.Bool("useRegex")
	if err != nil {
		return in, err
	}
	cs, _, err := task.Bool("caseSensitive")
	if err != nil {
		return in, err
	}
	if in.patterns, err = matchers("patterns", regex, cs); err != nil {
		return in, err
	}
	if in.excludes, err = matchers("excludes", regex, cs); err != nil {
		return in, err
	}
	if in.fileType, err = task.Choice("fileType", "file", "directory", "link", "any"); err != nil {
		return in, err
	}
	if in.ageStamp, err = task.Choice("ageStamp", "mtime", "ctime", "atime"); err != nil {
		return in, err
	}
	if in.age, err = amount("age", map[byte]int64{'s': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 604800}, math.MaxInt64/int64(time.Second)); err != nil {
		return in, err
	}
	if in.size, err = amount("size", map[byte]int64{'b': 1, 'k': 1 << 10, 'm': 1 << 20, 'g': 1 << 30, 't': 1 << 40}, math.MaxInt64); err != nil {
		return in, err
	}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"recurse", &in.recurse}, {"hidden", &in.hidden}, {"follow", &in.follow}} {
		if *b.v, _, err = task.Bool(b.name); err != nil {
			return in, err
		}
	}
	var set bool
	if in.getChecksum, set, err = task.Bool("getChecksum"); err != nil {
		return in, err
	} else if !set {
		in.getChecksum = true
	}
	if in.algo, err = task.Choice("checksumAlgorithm", "md5", "sha1", "sha256", "sha384", "sha512"); err != nil {
		return in, err
	}
	if in.depth, err = task.Int("depth", 0); err != nil {
		return in, err
	}
	if task.Input("depth") != "" && in.depth < 1 {
		return in, fmt.Errorf("the input depth is %d; give at least 1, or leave it empty for no limit", in.depth)
	}
	if in.depth > 0 && !in.recurse {
		return in, errors.New("the input depth needs recurse true; without recurse only the folders' own entries are searched")
	}
	in.fileType = cmp.Or(in.fileType, "file")
	in.ageStamp = cmp.Or(in.ageStamp, "mtime")
	in.algo = cmp.Or(in.algo, "sha1")
	return in, nil
}

// matchers compiles the patterns of input: wildcards that match the whole name, or regular expressions that match in it.
func matchers(input string, regex, caseSensitive bool) ([]func(string) bool, error) {
	var out []func(string) bool
	for _, p := range lines(input) {
		if err := check.Line(input, p); err != nil {
			return nil, err
		}
		if regex {
			if !caseSensitive {
				p = "(?i)" + p
			}
			re, err := regexp.Compile(p)
			if err != nil {
				return nil, fmt.Errorf("the input %s holds %q, which is not a valid regular expression: %v", input, p, err)
			}
			out = append(out, re.MatchString)
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("the input %s holds %q, which is not a valid wildcard pattern: an unclosed [ or a \\ at its end", input, p)
		}
		if !caseSensitive {
			p = strings.ToLower(p)
		}
		out = append(out, func(name string) bool {
			if !caseSensitive {
				name = strings.ToLower(name)
			}
			ok, _ := path.Match(p, name)
			return ok
		})
	}
	return out, nil
}

var amountRE = regexp.MustCompile(`^(-?)([0-9]+)([a-z]?)$`)

// amount reads input as an optional minus, a number and an optional unit from units; max caps the result.
func amount(input string, units map[byte]int64, max int64) (*int64, error) {
	v := task.Input(input)
	if v == "" {
		return nil, nil
	}
	bad := fmt.Errorf("the input %s is %q; give a number with an optional minus before it and a unit after it", input, v)
	m := amountRE.FindStringSubmatch(strings.ToLower(v))
	if m == nil {
		return nil, bad
	}
	unit := int64(1)
	if m[3] != "" {
		u, ok := units[m[3][0]]
		if !ok {
			return nil, fmt.Errorf("the input %s is %q; its unit is not one of the letters %s", input, v, string(slices.Sorted(maps.Keys(units))))
		}
		unit = u
	}
	n, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || n > max/unit {
		return nil, fmt.Errorf("the input %s is %q, which is too large", input, v)
	}
	n *= unit
	if m[1] == "-" {
		n = -n
	}
	return &n, nil
}

// file is one entry found, under the key names the source module gives.
type file struct {
	Path           string  `json:"path"`
	Filename       string  `json:"filename"`
	Extension      string  `json:"extension"`
	Attributes     string  `json:"attributes"`
	Size           *int64  `json:"size,omitempty"`
	Owner          string  `json:"owner"`
	CreationTime   float64 `json:"creationtime"`
	LastAccessTime float64 `json:"lastaccesstime"`
	LastWriteTime  float64 `json:"lastwritetime"`
	Checksum       string  `json:"checksum,omitempty"`
	Exists         bool    `json:"exists"`
	IsDir          bool    `json:"isdir"`
	IsReg          bool    `json:"isreg"`
	IsLnk          bool    `json:"islnk"`
	IsJunction     bool    `json:"isjunction"`
	IsReadOnly     bool    `json:"isreadonly"`
	IsHidden       bool    `json:"ishidden"`
	IsArchive      bool    `json:"isarchive"`
	LnkTarget      string  `json:"lnk_target,omitempty"`
}

type result struct {
	Files    []file `json:"files"`
	Matched  int    `json:"matched"`
	Examined int    `json:"examined"`
}

type finder struct {
	sys     system
	in      inputs
	now     time.Time
	res     result
	visited map[string]bool // with follow, the real paths of the folders searched
}

var now = time.Now

func run(sys system) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	res := find(sys, in)
	task.Log("Found %d of the %d entries examined", res.Matched, res.Examined)
	return infoout.Write("WinFind", res, map[string]string{"matched": strconv.Itoa(res.Matched), "examined": strconv.Itoa(res.Examined)})
}

func find(sys system, in inputs) result {
	f := &finder{sys: sys, in: in, now: now(), res: result{Files: []file{}}, visited: map[string]bool{}}
	for _, p := range in.paths {
		e, err := sys.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			task.Warning(fmt.Sprintf("the folder %s does not exist, so it is skipped", p))
		case err != nil:
			task.Warning(fmt.Sprintf("read %s: %v; it is skipped", p, err))
		case !isDir(e):
			task.Warning(fmt.Sprintf("%s is not a folder, so it is skipped", p))
		case f.enter(p):
			f.walk(p, 1)
		}
	}
	f.res.Matched = len(f.res.Files)
	return f.res
}

func isDir(e entry) bool { return e.Mode.IsDir() || e.Attrs&attrDirectory != 0 }

// enter reports whether the folder dir is to be searched: with follow, a folder already searched by another path is not.
func (f *finder) enter(dir string) bool {
	if !f.in.follow {
		return true
	}
	real, err := f.sys.Real(dir)
	if err != nil {
		task.Warning(fmt.Sprintf("resolve the links of %s: %v; it is not searched", dir, err))
		return false
	}
	key := strings.ToLower(real)
	if f.visited[key] {
		task.Log("%s is %s, which is already searched", dir, real)
		return false
	}
	f.visited[key] = true
	return true
}

// walk examines the entries of dir, which are at level (1 for the folders in paths).
func (f *finder) walk(dir string, level int) {
	entries, err := f.sys.ReadDir(dir)
	if err != nil {
		task.Warning(fmt.Sprintf("read the folder %s: %v; only the %d entries read before the error are searched", dir, err, len(entries)))
	}
	for _, e := range entries {
		if !f.in.hidden && e.Attrs&attrHidden != 0 {
			continue
		}
		f.res.Examined++
		p := filepath.Join(dir, e.Name)
		link, target := f.link(p, e)
		if f.matches(e, link) {
			f.res.Files = append(f.res.Files, f.record(p, e, link, target))
		}
		if isDir(e) && f.in.recurse && (f.in.depth == 0 || level < f.in.depth) && (!link || f.in.follow) && f.enter(p) {
			f.walk(p, level+1)
		}
	}
}

// link reports whether e is a symbolic link or a junction, and its target. Other reparse points, such as
// cloud files, are the file or folder they stand for.
func (f *finder) link(p string, e entry) (bool, string) {
	if e.Mode&fs.ModeSymlink == 0 && e.Attrs&attrReparse == 0 {
		return false, ""
	}
	t, err := f.sys.Readlink(p)
	if err != nil {
		if e.Mode&fs.ModeSymlink != 0 {
			task.Debug(fmt.Sprintf("read the target of the link %s: %v", p, err))
			return true, ""
		}
		return false, ""
	}
	return true, t
}

func kind(e entry, link bool) string {
	switch {
	case link:
		return "link"
	case isDir(e):
		return "directory"
	}
	return "file"
}

func (f *finder) matches(e entry, link bool) bool {
	k := kind(e, link)
	if f.in.fileType != "any" && f.in.fileType != k {
		return false
	}
	if len(f.in.patterns) > 0 && !anyMatch(f.in.patterns, e.Name) || anyMatch(f.in.excludes, e.Name) {
		return false
	}
	if f.in.age != nil {
		stamp := map[string]time.Time{"mtime": e.Modified, "ctime": e.Created, "atime": e.Accessed}[f.in.ageStamp]
		age := int64(f.now.Sub(stamp) / time.Second)
		if *f.in.age >= 0 && age < *f.in.age || *f.in.age < 0 && age > -*f.in.age {
			return false
		}
	}
	if f.in.size != nil && k == "file" {
		if *f.in.size >= 0 && e.Size < *f.in.size || *f.in.size < 0 && e.Size > -*f.in.size {
			return false
		}
	}
	return true
}

func anyMatch(ms []func(string) bool, name string) bool {
	for _, m := range ms {
		if m(name) {
			return true
		}
	}
	return false
}

func epoch(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}

func (f *finder) record(p string, e entry, link bool, target string) file {
	k := kind(e, link)
	r := file{Path: p, Filename: e.Name, Extension: filepath.Ext(e.Name), Attributes: attributes(e.Attrs),
		CreationTime: epoch(e.Created), LastAccessTime: epoch(e.Accessed), LastWriteTime: epoch(e.Modified),
		Exists: true, IsDir: isDir(e), IsReg: k == "file", IsLnk: link, IsJunction: link && e.Mode&fs.ModeSymlink == 0,
		IsReadOnly: e.Attrs&attrReadOnly != 0, IsHidden: e.Attrs&attrHidden != 0, IsArchive: e.Attrs&attrArchive != 0, LnkTarget: target}
	if k == "file" {
		size := e.Size
		r.Size = &size
	}
	var err error
	if r.Owner, err = f.sys.Owner(p); err != nil {
		task.Debug(fmt.Sprintf("read the owner of %s: %v", p, err))
	}
	if f.in.getChecksum && k == "file" {
		if e.Attrs&attrRemote != 0 {
			task.Debug(fmt.Sprintf("no checksum of %s: it is offline or only in the cloud", p))
		} else if r.Checksum, err = f.sum(p); err != nil {
			task.Warning(fmt.Sprintf("checksum of %s: %v", p, err))
		}
	}
	return r
}

func (f *finder) sum(p string) (string, error) {
	rc, err := f.sys.Open(p)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	return checksum.Sum(f.in.algo, rc)
}
