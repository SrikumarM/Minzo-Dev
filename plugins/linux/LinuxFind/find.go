// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// entry is one listed path, as it goes into the JSON result.
type entry struct {
	Path     string `json:"path"`
	Type     string `json:"type"` // file, directory, link, fifo, socket, device or other
	Size     int64  `json:"size"`
	Mode     string `json:"mode"` // octal, such as 0644
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
	Owner    string `json:"owner"`
	Group    string `json:"group"`
	Mtime    string `json:"mtime"` // RFC 3339, UTC
	Atime    string `json:"atime"`
	Ctime    string `json:"ctime"`
	Inode    uint64 `json:"inode"`
	Dev      uint64 `json:"dev"`
	Nlink    uint64 `json:"nlink"`
	IsDir    bool   `json:"isdir"`
	IsReg    bool   `json:"isreg"`
	IsLnk    bool   `json:"islnk"`
	IsUID    bool   `json:"isuid"`
	IsGID    bool   `json:"isgid"`
	Checksum string `json:"checksum,omitempty"`
}

type result struct {
	Files        []entry           `json:"files"`
	Matched      int               `json:"matched"`
	Examined     int               `json:"examined"`
	SkippedPaths map[string]string `json:"skippedPaths"`
}

type walker struct {
	o     opts
	now   time.Time
	res   result
	seen  map[[2]uint64]bool // folders entered while following links, by device and inode
	names map[string]string  // "u<id>" and "g<id>" to user and group names
}

func run() error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	res := find(o, time.Now())
	task.Log("Matched %d of %d entries examined", res.Matched, res.Examined)
	return infoout.Write("find", res, map[string]string{"matched": strconv.Itoa(res.Matched), "examined": strconv.Itoa(res.Examined)})
}

func find(o opts, now time.Time) result {
	w := &walker{o: o, now: now, seen: map[[2]uint64]bool{}, names: map[string]string{}}
	w.res.Files, w.res.SkippedPaths = []entry{}, map[string]string{}
	for _, p := range o.paths {
		fi, err := os.Stat(p)
		if err == nil && !fi.IsDir() {
			err = errors.New("not a folder")
		}
		if err != nil {
			w.skip(p, err)
			continue
		}
		if !w.enter(fi) {
			continue // the same folder as an earlier path
		}
		if w.walk(p, 1) {
			break
		}
	}
	return w.res
}

func (w *walker) skip(p string, err error) {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	w.res.SkippedPaths[p] = err.Error()
	task.Warning(fmt.Sprintf("Skipped %s: %v", p, err))
}

// enter records a folder as searched and reports whether it was new; only following links can loop.
func (w *walker) enter(fi fs.FileInfo) bool {
	if !w.o.follow {
		return true
	}
	s := sysOf(fi)
	if !s.ok {
		return true
	}
	k := [2]uint64{s.dev, s.ino}
	if w.seen[k] {
		return false
	}
	w.seen[k] = true
	return true
}

// walk lists dir's entries at the given level below a search folder; it returns true when limit is reached.
func (w *walker) walk(dir string, level int) bool {
	des, err := os.ReadDir(dir)
	if err != nil {
		w.skip(dir, err)
		// ReadDir returns what it read before the error; go on with those.
	}
	for _, de := range des {
		name := de.Name()
		if !w.o.hidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		fi, err := os.Lstat(full)
		if err != nil {
			continue // gone since the folder was read
		}
		w.res.Examined++
		if w.o.follow && fi.Mode()&fs.ModeSymlink != 0 {
			if t, err := os.Stat(full); err == nil {
				fi = t // a broken link stays a link
			}
		}
		if w.match(full, name, fi) {
			w.add(full, fi)
			if w.o.limit > 0 && w.res.Matched >= w.o.limit {
				return true
			}
		}
		if w.o.recurse && fi.IsDir() && (w.o.depth == 0 || level < w.o.depth) && w.enter(fi) {
			if w.walk(full, level+1) {
				return true
			}
		}
	}
	return false
}

func (w *walker) match(full, name string, fi fs.FileInfo) bool {
	m := fi.Mode()
	switch w.o.fileType {
	case "file":
		if !m.IsRegular() {
			return false
		}
	case "directory":
		if !m.IsDir() {
			return false
		}
	case "link":
		if m&fs.ModeSymlink == 0 {
			return false
		}
	}
	if len(w.o.patterns) > 0 && !anyMatch(w.o.patterns, name) || anyMatch(w.o.excludes, name) {
		return false
	}
	if w.o.age != nil && !w.o.age.ok(w.now.Sub(w.stamp(fi)).Seconds()) {
		return false
	}
	if w.o.mode >= 0 {
		got := int(octal(m))
		if w.o.exactMode && got != w.o.mode || !w.o.exactMode && got&w.o.mode != w.o.mode {
			return false
		}
	}
	if m.IsRegular() {
		if !w.o.size.ok(float64(fi.Size())) {
			return false
		}
		if w.o.contains != nil && !w.has(full) {
			return false
		}
	}
	return true
}

func anyMatch(ms []matcher, name string) bool {
	for _, m := range ms {
		if m(name) {
			return true
		}
	}
	return false
}

func (w *walker) stamp(fi fs.FileInfo) time.Time {
	s := sysOf(fi)
	switch {
	case w.o.ageStamp == "atime" && s.ok:
		return s.atime
	case w.o.ageStamp == "ctime" && s.ok:
		return s.ctime
	}
	return fi.ModTime()
}

// has reports whether the file's content holds contains; an unreadable file does not.
func (w *walker) has(full string) bool {
	f, err := os.Open(full)
	if err != nil {
		task.Debug(fmt.Sprintf("cannot read %s: %v", full, err))
		return false
	}
	defer f.Close()
	re := w.o.contains
	if w.o.wholeFile || strings.HasPrefix(w.o.encoding, "utf-16") {
		// shortcut: the whole file is read into memory (UTF-16 lines cannot be split as bytes); stream it if huge files need searching.
		data, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		text := w.decode(data)
		if w.o.wholeFile {
			return re.MatchString(text)
		}
		for _, line := range strings.Split(text, "\n") {
			if re.MatchString(strings.TrimSuffix(line, "\r")) {
				return true
			}
		}
		return false
	}
	// A bufio.Reader, not a Scanner: a Scanner fails on a line over its buffer.
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && re.MatchString(w.decode(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")))) {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func (w *walker) decode(b []byte) string {
	switch w.o.encoding {
	case "latin-1":
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	case "utf-16le", "utf-16be":
		u := make([]uint16, len(b)/2)
		for i := range u {
			if w.o.encoding == "utf-16le" {
				u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			} else {
				u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
			}
		}
		if len(u) > 0 && u[0] == 0xfeff {
			u = u[1:]
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

func (w *walker) add(full string, fi fs.FileInfo) {
	m := fi.Mode()
	e := entry{
		Path: full, Type: kind(m), Size: fi.Size(), Mode: fmt.Sprintf("%04o", octal(m)),
		IsDir: m.IsDir(), IsReg: m.IsRegular(), IsLnk: m&fs.ModeSymlink != 0,
		IsUID: m&fs.ModeSetuid != 0, IsGID: m&fs.ModeSetgid != 0,
		Mtime: stampText(fi.ModTime()),
	}
	if s := sysOf(fi); s.ok {
		e.Atime, e.Ctime, e.Inode, e.Dev, e.Nlink = stampText(s.atime), stampText(s.ctime), s.ino, s.dev, s.nlink
	}
	if uid, gid, ok := textfile.Owner(fi); ok {
		e.UID, e.GID = uid, gid
		e.Owner, e.Group = w.name("u", uid), w.name("g", gid)
	}
	if w.o.algo != "" && m.IsRegular() {
		if f, err := os.Open(full); err == nil {
			e.Checksum, _ = checksum.Sum(w.o.algo, f)
			f.Close()
		}
	}
	w.res.Files = append(w.res.Files, e)
	w.res.Matched++
}

// name looks up a user ("u") or group ("g") name once per id; the id itself when there is none.
func (w *walker) name(kind string, id int) string {
	k := kind + strconv.Itoa(id)
	if n, ok := w.names[k]; ok {
		return n
	}
	n := strconv.Itoa(id)
	if kind == "u" {
		if u, err := user.LookupId(n); err == nil {
			n = u.Username
		}
	} else if g, err := user.LookupGroupId(n); err == nil {
		n = g.Name
	}
	w.names[k] = n
	return n
}

func stampText(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// kind names the type of a path.
func kind(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "link"
	case m.IsDir():
		return "directory"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeDevice != 0:
		return "device"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

// octal writes Go's mode bits as the octal number chmod takes.
func octal(m fs.FileMode) uint32 {
	n := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		n |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		n |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		n |= 0o1000
	}
	return n
}
