// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

type inputs struct {
	src, url, dest, creates string // url is src when src is a URL
	include, exclude        []string
	listFiles, keepNewer    bool
	validateCerts, unsafe   bool
	bufSize                 int
	attrs                   fileattrs.Attrs
}

func run(r *task.Run) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if fi, err := os.Stat(in.dest); err != nil || !fi.IsDir() {
		return fmt.Errorf("the input dest %s is not an existing folder", in.dest)
	}
	if in.creates != "" {
		if _, err := os.Lstat(in.creates); err == nil {
			task.Log("%s exists, so nothing is extracted", in.creates)
			task.SetOutput("dest", in.dest)
			task.SetOutput("extractedCount", "0")
			return nil
		}
	}
	src := in.src
	if in.url != "" {
		dir, err := os.MkdirTemp(os.Getenv("MZ_TEMP"), "mz-unarchive-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if src, err = download(in, dir); err != nil {
			return err
		}
	} else if fi, err := os.Stat(src); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("the input src %s is not an existing file", src)
	}
	kind, err := detect(src)
	if err != nil {
		return err
	}
	realDest, err := filepath.EvalSymlinks(in.dest)
	if err != nil {
		return err
	}
	// Every read and write below goes through root, which refuses any path that leaves dest, links included.
	root, err := os.OpenRoot(realDest)
	if err != nil {
		return err
	}
	defer root.Close()
	p := &plan{in: in, root: root, dest: filepath.ToSlash(realDest), items: map[string]*item{}, links: map[string]bool{}, buf: make([]byte, in.bufSize), mask: umask()}

	// Pass 1 reads the whole archive and changes nothing: a bad entry anywhere fails before any write.
	if err := walk(src, kind, p.look); err != nil {
		return err
	}
	if err := p.checkSpace(realDest); err != nil {
		return err
	}
	extracted := 0
	extract := func(e entry, body io.Reader) error {
		it := p.items[e.name]
		if it == nil || !it.write || it.index != p.n {
			return nil
		}
		extracted++
		return r.Change("extract "+e.name, func() error { return fileattrs.RootErr(p.put(e, body)) })
	}
	if r.CheckOnly { // nothing to read: the run only logs what it would extract
		for _, name := range p.order {
			p.n = p.items[name].index
			if err := extract(p.items[name].e, nil); err != nil {
				return err
			}
		}
	} else if slices.ContainsFunc(p.order, func(n string) bool { return p.items[n].write }) {
		p.n = 0
		if err := walk(src, kind, func(e entry, body io.Reader) error { p.n++; return extract(e, body) }); err != nil {
			return err
		}
	}
	if err := p.setAttrs(r); err != nil {
		return err
	}

	task.SetOutput("dest", in.dest)
	task.SetOutput("extractedCount", strconv.Itoa(extracted))
	if in.listFiles {
		files := []string{}
		for _, n := range p.order {
			if p.items[n].e.typ == 'd' {
				n += "/"
			}
			files = append(files, n)
		}
		b, _ := json.Marshal(files)
		if len(task.Escape(string(b))) <= infoout.JSONMax {
			task.SetOutput("files", string(b))
		} else if err := infoout.Write("LinuxUnarchive-files", files, nil); err != nil {
			task.Warning("The file list is too long for the files output and could not be written to a file: " + err.Error())
		}
	}
	return nil
}

// download saves the URL src in dir and returns the file's path. It runs in checkOnly too: the archive must
// be read to know what would change.
func download(in inputs, dir string) (string, error) {
	resp, err := httpget.Do(in.url, httpget.Options{Insecure: !in.validateCerts})
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return "", fmt.Errorf("download the input src: %w", err)
	}
	p := filepath.Join(dir, "archive")
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	_, err = io.CopyBuffer(f, resp.Body, make([]byte, in.bufSize))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("download the input src: %w", err)
	}
	task.Log("Downloaded %s", resp.Request.URL.Redacted())
	return p, nil
}

// item is the last entry of the archive with a name, and whether it must be written.
type item struct {
	e     entry
	index int // position in the archive, counted from 1
	write bool
}

type plan struct {
	in    inputs
	root  *os.Root
	dest  string // the real path of dest, / separated
	items map[string]*item
	links map[string]bool // the archive's symbolic links seen so far, filtered out or not
	order []string        // names in the order they first show in the archive
	n     int             // entries read so far
	buf   []byte
	mask  uint32

	free, budget, written uint64 // free bytes at the start, how many of them files may take, and how many they took
}

// freeSpace reads the free and total bytes of dir's file system; tests replace it.
var freeSpace = statFree

// checkSpace sets the budget the written files may take, leaving 5% of the file system or 1 GiB free, whichever
// is smaller, and refuses an archive whose files to write already declare more.
func (p *plan) checkSpace(dir string) error {
	free, total, err := freeSpace(dir)
	if err != nil {
		return fmt.Errorf("read the free space of dest: %w", err)
	}
	p.free = free
	if keep := min(total/20, 1<<30); free > keep {
		p.budget = free - keep
	}
	declared := uint64(0)
	for _, n := range p.order {
		it := p.items[n]
		if !it.write || it.e.typ != 'f' {
			continue
		}
		size := uint64(it.e.size) // back to the zip's own unsigned size; tar sizes are never negative
		if size > p.budget-declared {
			return fmt.Errorf("the archive's files to write, up to %s, declare more than the %d bytes they may take: dest's file system has %d bytes free and must keep 5%% of it or 1 GiB free; nothing is extracted", it.e.raw, p.budget, free)
		}
		declared += size
	}
	return nil
}

// capped writes one entry's content and counts the bytes really written, whatever the archive declares.
type capped struct {
	f *os.File // not embedded, so io.CopyBuffer cannot go round Write through ReadFrom
	p *plan
	e entry
}

func (c capped) Write(b []byte) (int, error) {
	if uint64(len(b)) > c.p.budget-c.p.written {
		return 0, fmt.Errorf("the archive entry %s would take the bytes written past %d: %d were written, dest's file system had %d bytes free at the start and must keep 5%% of it or 1 GiB free; the partly written file is removed", c.e.raw, c.p.budget, c.p.written, c.p.free)
	}
	n, err := c.f.Write(b)
	c.p.written += uint64(n)
	return n, err
}

// look is pass 1 for one entry: check it, filter it, and compare it with what is on disk.
func (p *plan) look(e entry, body io.Reader) error {
	p.n++
	if e.name == "" { // the archive's ./ entry: dest itself
		return nil
	}
	if err := p.checkLink(e); err != nil {
		return err
	}
	if len(p.in.include) > 0 && !matches(p.in.include, e.name) || matches(p.in.exclude, e.name) {
		return nil
	}
	if e.typ == 'x' {
		task.Warning(fmt.Sprintf("The archive entry %s is a device or FIFO; it is left out", e.raw))
		return nil
	}
	it := p.items[e.name]
	if it == nil {
		it = &item{}
		p.items[e.name] = it
		p.order = append(p.order, e.name)
	}
	it.e, it.index = e, p.n // a later entry with the same name wins, as tar does
	var err error
	it.write, err = p.differs(e, body)
	if t := p.items[e.link]; e.typ == 'h' && t != nil && t.write {
		it.write = true // the target gets a new file, so the link must be made again
	}
	return err
}

// checkLink refuses links that point outside dest. The target is checked by name, which matches the disk only
// when no part of the way is a link: so a link may not sit in a link, a hard link may not lead to one, and a
// target may climb with .. only before it names folders.
func (p *plan) checkLink(e entry) error {
	if e.typ != 'l' && e.typ != 'h' {
		return nil
	}
	if d := p.throughLink(path.Dir(e.name)); d != "" {
		return fmt.Errorf("the archive entry %s is a link inside the link %s, so its target could lead outside dest; it is refused", e.raw, d)
	}
	if e.typ == 'h' {
		if d := p.throughLink(e.link); d != "" {
			return fmt.Errorf("the archive entry %s is a hard link to %s through the symbolic link %s, which could lead outside dest; it is refused", e.raw, e.link, d)
		}
		return nil
	}
	t := e.link
	if climbs(t) {
		return fmt.Errorf("the archive entry %s is a link to %s, which has .. after a name and could lead outside dest; it is refused", e.raw, t)
	}
	p.links[e.name] = true
	switch {
	case t == "":
		return fmt.Errorf("the archive entry %s is a link without a target", e.raw)
	case path.IsAbs(t):
		c := path.Clean(t)
		if c != p.dest && !strings.HasPrefix(c, p.dest+"/") && p.dest != "/" {
			return fmt.Errorf("the archive entry %s is a link to %s, outside dest %s; it is refused", e.raw, t, p.dest)
		}
	case escapes(path.Join(path.Dir(e.name), t)):
		return fmt.Errorf("the archive entry %s is a link to %s, outside dest; it is refused", e.raw, t)
	}
	return nil
}

// throughLink is the first part of the path n that is a symbolic link, of the archive so far or in dest; "" if none.
func (p *plan) throughLink(n string) string {
	parts := strings.Split(n, "/")
	for i := range parts {
		d := strings.Join(parts[:i+1], "/")
		if d == "." {
			continue
		}
		if fi, err := p.root.Lstat(d); p.links[d] || err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return d
		}
	}
	return ""
}

// climbs reports whether the link target t has a .. after a name, where a name that is a link changes where .. goes.
func climbs(t string) bool {
	named := false
	for _, s := range strings.Split(t, "/") {
		switch s {
		case "", ".":
		case "..":
			if named {
				return true
			}
		default:
			named = true
		}
	}
	return false
}

func escapes(rel string) bool { return rel == ".." || strings.HasPrefix(rel, "../") }

// clean checks the name of an entry (and a hard link's target) and cleans it; it refuses any that leaves dest.
func clean(e *entry) error {
	check := func(n, what string) (string, error) {
		switch c := path.Clean(n); {
		case strings.HasPrefix(n, "/"):
			return "", fmt.Errorf("the archive entry %q has an absolute %s; it is refused", e.raw, what)
		case escapes(c):
			return "", fmt.Errorf("the archive entry %q has a %s outside dest; it is refused", e.raw, what)
		case c == ".":
			return "", nil
		default:
			return c, nil
		}
	}
	var err error
	if e.name, err = check(e.raw, "path"); err != nil {
		return err
	}
	if e.typ == 'h' {
		if e.link, err = check(e.link, "link target"); err == nil && e.link == "" {
			err = fmt.Errorf("the archive entry %q is a hard link without a target", e.raw)
		}
	}
	return err
}

// matches reports whether name, or a folder holding it, matches one of the patterns. A pattern without a /
// also matches one part of the path, so *.log or cache work at any depth.
func matches(patterns []string, name string) bool {
	parts := strings.Split(name, "/")
	for _, pat := range patterns {
		for i := range parts {
			if ok, _ := path.Match(pat, strings.Join(parts[:i+1], "/")); ok {
				return true
			}
			if ok, _ := path.Match(pat, parts[i]); ok && !strings.Contains(pat, "/") {
				return true
			}
		}
	}
	return false
}

// differs reports whether the entry must be written: missing, of another kind, or other content.
func (p *plan) differs(e entry, body io.Reader) (bool, error) {
	fi, err := p.root.Lstat(e.name)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("the archive entry %s cannot be written inside dest: %w", e.raw, err)
	}
	isLink := fi.Mode()&fs.ModeSymlink != 0
	switch {
	case e.typ == 'd' && fi.IsDir():
		return false, nil
	case e.typ == 'd':
		return false, fmt.Errorf("the archive has the folder %s, but it is not a folder in dest; remove it first", e.name)
	case fi.IsDir():
		return false, fmt.Errorf("the archive has %s, but it is a folder in dest; remove it first", e.name)
	case e.typ == 'l':
		if !isLink {
			return true, nil
		}
		t, err := p.root.Readlink(e.name)
		return t != e.link, err
	case e.typ == 'h':
		t, err := p.root.Lstat(e.link)
		return err != nil || !os.SameFile(fi, t), nil
	case !fi.Mode().IsRegular(): // a link or a FIFO where a file goes: replaced, never followed
		return true, nil
	case p.in.keepNewer && fi.ModTime().Unix() > e.mtime.Unix():
		task.Log("Kept %s: it is newer than the archive's copy", e.name)
		return false, nil
	case fi.Size() != e.size:
		return true, nil
	case fi.ModTime().Unix() == e.mtime.Unix():
		return false, nil
	}
	same, err := p.sameContent(e.name, body)
	return !same, err
}

func (p *plan) sameContent(name string, body io.Reader) (bool, error) {
	f, err := p.root.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	a, b := sha256.New(), sha256.New()
	if _, err := io.CopyBuffer(a, f, p.buf); err != nil {
		return false, err
	}
	if _, err := io.CopyBuffer(b, body, p.buf); err != nil {
		return false, err
	}
	return bytes.Equal(a.Sum(nil), b.Sum(nil)), nil
}

// fileMode is the mode a written file gets: the archive's permissions less the umask, then the mode input.
func (p *plan) fileMode(e entry) fs.FileMode {
	base := fileattrs.ToMode(fileattrs.Octal(e.mode) & 0o777 &^ p.mask)
	if p.in.attrs.Mode != nil {
		return p.in.attrs.Mode.Apply(base, false, e.mode)
	}
	return base
}

// put writes one entry. A file or link is made under a temporary name beside it and renamed into place,
// so a link at the path is replaced, never followed.
func (p *plan) put(e entry, body io.Reader) error {
	if dir := path.Dir(e.name); dir != "." {
		if err := p.root.MkdirAll(dir, 0o777); err != nil {
			return err
		}
	}
	switch e.typ {
	case 'd':
		return p.root.MkdirAll(e.name, e.mode.Perm()) // the umask applies, as for tar; made already when a file in it came first
	case 'l':
		return p.replace(e, func(tmp string) error { return p.root.Symlink(e.link, tmp) })
	case 'h':
		return p.replace(e, func(tmp string) error { return p.root.Link(e.link, tmp) })
	}
	return p.replace(e, func(tmp string) error {
		f, err := p.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.CopyBuffer(capped{f, p, e}, body, p.buf)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if a := p.in.attrs; a.UID >= 0 || a.GID >= 0 {
			if err := p.root.Lchown(tmp, a.UID, a.GID); err != nil {
				return err
			}
		}
		if err := p.root.Chmod(tmp, p.fileMode(e)); err != nil { // after chown, which clears setuid
			return err
		}
		return p.root.Chtimes(tmp, time.Now(), e.mtime) // so the next run matches on size and time
	})
}

func (p *plan) replace(e entry, mk func(tmp string) error) error {
	b := make([]byte, 6)
	rand.Read(b)
	tmp := path.Join(path.Dir(e.name), "."+path.Base(e.name)+"."+hex.EncodeToString(b)+".tmp")
	if err := mk(tmp); err != nil {
		p.root.Remove(tmp)
		return err
	}
	err := p.root.Rename(tmp, e.name)
	if err != nil && p.in.unsafe && e.typ == 'f' {
		task.Log("The safe write of %s failed (%v); writing it in place, as unsafeWrites allows", e.name, err)
		err = p.inPlace(tmp, e)
	}
	if err != nil {
		p.root.Remove(tmp)
	}
	return err
}

// inPlace copies the temporary file over the existing one, for a file that cannot be renamed over.
func (p *plan) inPlace(tmp string, e entry) error {
	from, err := p.root.Open(tmp)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := p.root.OpenFile(e.name, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(to, from, p.buf)
	if cerr := to.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = p.root.Chtimes(e.name, time.Now(), e.mtime)
	}
	if err == nil {
		err = p.root.Remove(tmp)
	}
	return err
}

// setAttrs gives every extracted file and folder the owner, group, mode, attributes and SELinux context the
// inputs ask for, also those already in place. Folders come last, deepest first, so a mode such as 0555
// cannot stop the writes into them. Links are left as they are.
func (p *plan) setAttrs(r *task.Run) error {
	a := p.in.attrs
	if a.UID < 0 && a.GID < 0 && a.Mode == nil && a.Flags == nil && a.SE == [4]string{} {
		return nil
	}
	var files, dirs []string
	for _, n := range p.order {
		switch it := p.items[n]; {
		case it.e.typ == 'l' || it.e.typ == 'h' || r.CheckOnly && it.write: // a new entry would get them as it is written
		case it.e.typ == 'd':
			dirs = append(dirs, n)
		default:
			files = append(files, n)
		}
	}
	slices.Reverse(dirs)
	for _, n := range append(files, dirs...) {
		fi, err := p.root.Lstat(n)
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 { // the archive held it twice, last as a link
			continue
		}
		want := fi.Mode() & fileattrs.ModeBits
		if a.Mode != nil {
			want = a.Mode.Apply(want, fi.IsDir(), p.items[n].e.mode)
		}
		full := filepath.Join(filepath.FromSlash(p.dest), filepath.FromSlash(n))
		if err := a.SetOwnerMode(r, full, fi, want); err != nil {
			return err
		}
		if err := a.SetFlagsLabel(r, full); err != nil {
			return err
		}
	}
	return nil
}

// lines splits a multiLine input at line breaks only, as a pattern may hold a comma.
func lines(name string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(task.Input(name), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func readInputs() (in inputs, err error) {
	remote, _, err := task.Bool("remoteSrc")
	if err != nil {
		return in, err
	}
	if in.src, err = task.Required("src"); err != nil {
		return in, err
	}
	if strings.Contains(in.src, "://") {
		u, err := url.Parse(in.src)
		switch {
		case fileattrs.ControlChar(in.src) || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
			return in, errors.New("the input src is not an http or https URL")
		case !remote:
			return in, errors.New("the input src is a URL, which needs remoteSrc true")
		}
		in.url = in.src
	} else {
		if err := fileattrs.CheckPath("src", in.src); err != nil {
			return in, err
		}
		if remote && !filepath.IsAbs(in.src) {
			return in, fmt.Errorf("the input src %q must be an absolute path when remoteSrc is true", in.src)
		}
	}

	if in.dest, err = task.Required("dest"); err != nil {
		return in, err
	}
	if err := fileattrs.CheckPath("dest", in.dest); err != nil {
		return in, err
	}
	in.dest = filepath.Clean(in.dest)
	switch {
	case !filepath.IsAbs(in.dest):
		return in, fmt.Errorf("the input dest %q must be an absolute path", in.dest)
	case filepath.Dir(in.dest) == in.dest:
		return in, fmt.Errorf("the input dest %q is the root folder; give the folder to extract into", in.dest)
	}

	if in.creates = task.Input("creates"); in.creates != "" {
		if err := fileattrs.CheckPath("creates", in.creates); err != nil {
			return in, err
		}
		if !filepath.IsAbs(in.creates) {
			return in, fmt.Errorf("the input creates %q must be an absolute path", in.creates)
		}
	}

	in.include, in.exclude = lines("include"), lines("exclude")
	if len(in.include) > 0 && len(in.exclude) > 0 {
		return in, errors.New("the inputs include and exclude cannot both be set")
	}
	for name, pats := range map[string][]string{"include": in.include, "exclude": in.exclude} {
		for i, pat := range pats {
			pat = strings.TrimSuffix(strings.TrimPrefix(pat, "./"), "/")
			if _, err := path.Match(pat, ""); err != nil || pat == "" || strings.HasPrefix(pat, "/") ||
				slices.Contains(strings.Split(pat, "/"), "..") || fileattrs.ControlChar(pat) {
				return in, fmt.Errorf("the input %s has %q, not a pattern such as *.log or conf/* (relative, / between folders, no ..)", name, pats[i])
			}
			pats[i] = pat
		}
	}

	for name, dst := range map[string]*bool{"listFiles": &in.listFiles, "keepNewer": &in.keepNewer, "unsafeWrites": &in.unsafe} {
		if *dst, _, err = task.Bool(name); err != nil {
			return in, err
		}
	}
	v, set, err := task.Bool("validateCerts")
	if err != nil {
		return in, err
	}
	in.validateCerts = v || !set

	if in.bufSize, err = task.Int("ioBufferSize", 64<<10); err != nil {
		return in, err
	}
	if in.bufSize < 1 || in.bufSize > 64<<20 {
		return in, fmt.Errorf("the input ioBufferSize %d must be from 1 to %d bytes", in.bufSize, 64<<20)
	}
	in.attrs, err = fileattrs.Read(true)
	return in, err
}
