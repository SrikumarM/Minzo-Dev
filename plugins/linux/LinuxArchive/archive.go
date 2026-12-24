// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// modeBits are the parts of a mode an archive keeps.
const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

type inputs struct {
	paths   []string
	dest    string
	format  string // tgz, tar or zip
	exclude []string
	remove  bool
	mode    fs.FileMode
}

// entry is one line of an archive's content listing; two archives with equal listings are the same.
type entry struct {
	name       string // with / separators, no trailing /
	mode       fs.FileMode
	size       int64
	mtime      int64 // Unix seconds
	uid, gid   int   // 0 in a zip, which has no owner
	link, hash string
}

func run(r *task.Run) error {
	in, err := readInputs()
	if err != nil {
		return err
	}

	destFi, err := os.Lstat(in.dest)
	destExists := err == nil
	if !destExists {
		if fi, err := os.Stat(filepath.Dir(in.dest)); err != nil || !fi.IsDir() {
			return fmt.Errorf("the folder of the input dest %s does not exist", in.dest)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the input dest %s cannot be read: %w", in.dest, err)
		}
	} else if !destFi.Mode().IsRegular() {
		return fmt.Errorf("the input dest %s is not a file", in.dest)
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(in.dest))
	if err != nil {
		return err
	}
	realDest := filepath.Join(realDir, filepath.Base(in.dest))

	var missing []string
	for _, p := range in.paths {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, p)
			continue
		} else if err != nil {
			return fmt.Errorf("the input paths names %s, which cannot be read: %w", p, err)
		}
		if real, err := filepath.EvalSymlinks(p); err == nil && within(real, realDest) {
			return fmt.Errorf("the input dest %s is inside the path %s; put the archive outside it", in.dest, p)
		}
		if in.remove {
			if wd, err := os.Getwd(); err == nil && within(p, wd) {
				return fmt.Errorf("the input removeSources would remove %s, which holds the working folder", p)
			}
		}
	}
	if len(missing) > 0 {
		if in.remove && destExists && len(missing) == len(in.paths) && holdsAll(in) {
			task.Log("The paths are gone and %s holds them: they were archived and removed before", in.dest)
			return nil
		}
		return fmt.Errorf("the input paths names %s, which does not exist", missing[0])
	}

	want, srcs, err := collect(in)
	if err != nil {
		return rights(err)
	}
	same := false
	if destExists {
		got, err := readArchive(in.dest, in.format)
		if err != nil {
			task.Log("%s is not a readable %s archive (%v); it will be written again", in.dest, in.format, err)
		}
		same = err == nil && slices.Equal(got, want)
	}
	switch {
	case !same:
		what := fmt.Sprintf("write %s with %d entries", in.dest, len(want))
		if err := r.Change(what, func() error { return write(in, want, srcs) }); err != nil {
			return rights(err)
		}
	// Windows keeps only a read-only bit, so the mode is compared on Linux only.
	case runtime.GOOS != "windows" && destFi.Mode().Perm() != in.mode:
		what := fmt.Sprintf("set the mode of %s to %04o", in.dest, uint32(in.mode))
		if err := r.Change(what, func() error { return os.Chmod(in.dest, in.mode) }); err != nil {
			return rights(err)
		}
	}
	if in.remove { // the archive at dest holds exactly the paths now: written and checked, or found equal
		for _, p := range in.paths {
			if err := r.Change("remove "+p, func() error { return os.RemoveAll(p) }); err != nil {
				return rights(err)
			}
		}
	}
	return nil
}

// holdsAll reports whether dest has a top entry for each path, so a mistyped path is not taken as removed.
func holdsAll(in inputs) bool {
	es, err := readArchive(in.dest, in.format)
	if err != nil {
		return false
	}
	for _, p := range in.paths {
		if !slices.ContainsFunc(es, func(e entry) bool { return e.name == filepath.Base(p) }) {
			return false
		}
	}
	return true
}

func rights(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (needs root, or an agent user with rights there)", err)
	}
	return err
}

// within reports whether p is base or inside it.
func within(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// lines splits a multiLine input at line breaks only, as a path may hold a comma.
func lines(name string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(task.Input(name), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func absPath(input, p string) error {
	switch {
	case !filepath.IsAbs(p) || slices.Contains(strings.Split(filepath.ToSlash(p), "/"), ".."):
		return fmt.Errorf("the input %s %q must be an absolute path without .. parts", input, p)
	case strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return fmt.Errorf("the input %s %q holds a control character", input, p)
	}
	if c := filepath.Clean(p); filepath.Dir(c) == c {
		return fmt.Errorf("the input %s %q is the root folder", input, p)
	}
	return nil
}

func readInputs() (in inputs, err error) {
	if in.paths = lines("paths"); len(in.paths) == 0 {
		return in, errors.New("the input paths is required: one absolute file or folder per line")
	}
	names := map[string]string{}
	for i, p := range in.paths {
		if err := absPath("paths", p); err != nil {
			return in, err
		}
		p = filepath.Clean(p)
		in.paths[i] = p
		if o, ok := names[filepath.Base(p)]; ok {
			return in, fmt.Errorf("the input paths names %s and %s, which would both be %s in the archive", o, p, filepath.Base(p))
		}
		names[filepath.Base(p)] = p
	}
	for _, a := range in.paths {
		for _, b := range in.paths {
			if a != b && within(a, b) {
				return in, fmt.Errorf("the input paths names %s, which is inside %s already", b, a)
			}
		}
	}

	if in.dest, err = task.Required("dest"); err != nil {
		return in, err
	}
	if err := absPath("dest", in.dest); err != nil {
		return in, err
	}
	if os.IsPathSeparator(in.dest[len(in.dest)-1]) {
		return in, fmt.Errorf("the input dest %q must name a file, not a folder", in.dest)
	}
	in.dest = filepath.Clean(in.dest)
	for _, p := range in.paths {
		if within(p, in.dest) {
			return in, fmt.Errorf("the input dest %s is inside the path %s; put the archive outside it", in.dest, p)
		}
	}

	format, err := task.Choice("format", "auto", "tgz", "tar", "zip")
	if err != nil {
		return in, err
	}
	ext := formatOf(in.dest)
	switch {
	case (format == "" || format == "auto") && ext == "":
		return in, fmt.Errorf("the input dest %s does not end in .tar.gz, .tgz, .tar or .zip; set the input format", in.dest)
	case format == "" || format == "auto":
		in.format = ext
	case ext != "" && ext != format:
		return in, fmt.Errorf("the input format %s does not match the input dest %s, a %s name", format, in.dest, ext)
	default:
		in.format = format
	}

	in.exclude = lines("exclude")
	for _, p := range in.exclude {
		if _, err := path.Match(p, ""); err != nil || strings.HasPrefix(p, "/") || slices.Contains(strings.Split(p, "/"), "..") {
			return in, fmt.Errorf("the input exclude has %q, not a pattern such as *.log or cache/* (relative, / between folders, no ..)", p)
		}
	}

	if in.remove, _, err = task.Bool("removeSources"); err != nil {
		return in, err
	}
	if in.remove && len(in.exclude) > 0 {
		return in, errors.New("the input removeSources does not go with exclude: it would remove files the archive does not hold")
	}

	in.mode = 0o644
	if m := task.Input("mode"); m != "" {
		n, err := strconv.ParseUint(m, 8, 32)
		if err != nil || n > 0o777 {
			return in, fmt.Errorf("the input mode %q is not an octal mode from 0000 to 0777, such as 0644", m)
		}
		in.mode = fs.FileMode(n)
	}
	return in, nil
}

func formatOf(dest string) string {
	switch d := strings.ToLower(dest); {
	case strings.HasSuffix(d, ".tar.gz"), strings.HasSuffix(d, ".tgz"):
		return "tgz"
	case strings.HasSuffix(d, ".tar"):
		return "tar"
	case strings.HasSuffix(d, ".zip"):
		return "zip"
	}
	return ""
}

func excluded(patterns []string, rel string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, rel); ok {
			return true
		}
		if ok, _ := path.Match(p, path.Base(rel)); ok && !strings.Contains(p, "/") {
			return true
		}
	}
	return false
}

// collect lists what the archive must hold, sorted by name, and where each file's content is.
func collect(in inputs) ([]entry, map[string]string, error) {
	var es []entry
	srcs := map[string]string{}
	for _, src := range in.paths {
		err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			name := filepath.Base(src)
			if rel = filepath.ToSlash(rel); rel != "." {
				if excluded(in.exclude, rel) {
					if d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				name += "/" + rel
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			e := entry{name: name, mode: fi.Mode() & (fs.ModeDir | fs.ModeSymlink | modeBits), mtime: fi.ModTime().Unix()}
			if in.format != "zip" {
				e.uid, e.gid, _ = textfile.Owner(fi)
			}
			switch fi.Mode().Type() {
			case 0:
				e.size = fi.Size()
				if e.hash, err = hashFile(p); err != nil {
					return err
				}
				srcs[name] = p
			case fs.ModeDir:
			case fs.ModeSymlink:
				if e.link, err = os.Readlink(p); err != nil {
					return err
				}
			default: // never opened: a FIFO would block
				if in.remove {
					return fmt.Errorf("%s is not a file, folder or link, so it cannot be archived, and removeSources would remove it", p)
				}
				task.Warning(fmt.Sprintf("%s is not a file, folder or link; it is left out", p))
				return nil
			}
			es = append(es, e)
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	slices.SortFunc(es, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	return es, srcs, nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// write writes the archive to a temporary file beside dest, checks it, and renames it over dest.
func write(in inputs, es []entry, srcs map[string]string) (err error) {
	f, err := os.CreateTemp(filepath.Dir(in.dest), "."+filepath.Base(in.dest)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	switch in.format {
	case "tgz":
		gz := gzip.NewWriter(f)
		if err = writeTar(gz, es, srcs); err == nil {
			err = gz.Close()
		}
	case "tar":
		err = writeTar(f, es, srcs)
	case "zip":
		err = writeZip(f, es, srcs)
	}
	if err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	got, err := readArchive(tmp, in.format)
	if err != nil {
		return err
	}
	if !slices.Equal(got, es) {
		return errors.New("the archive written does not match the paths; did they change while it was written?")
	}
	if err = os.Chmod(tmp, in.mode); err != nil {
		return err
	}
	if err = os.Rename(tmp, in.dest); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(in.dest)); err == nil { // the rename must last before removeSources
		d.Sync()
		d.Close()
	}
	return nil
}

func unixMode(m fs.FileMode) int64 {
	n := int64(m.Perm())
	for bit, flag := range map[int64]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if m&flag != 0 {
			n |= bit
		}
	}
	return n
}

func copyFile(w io.Writer, e entry, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.CopyN(w, f, e.size) // the check after writing catches a file that changed meanwhile
	return err
}

func writeTar(w io.Writer, es []entry, srcs map[string]string) error {
	tw := tar.NewWriter(w)
	for _, e := range es {
		// Numeric ids only, and whole seconds, so the listing reads back as it was written.
		h := &tar.Header{Name: e.name, Mode: unixMode(e.mode), Uid: e.uid, Gid: e.gid, ModTime: time.Unix(e.mtime, 0)}
		switch e.mode.Type() {
		case fs.ModeDir:
			h.Typeflag, h.Name = tar.TypeDir, e.name+"/"
		case fs.ModeSymlink:
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		default:
			h.Typeflag, h.Size = tar.TypeReg, e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := copyFile(tw, e, srcs[e.name]); err != nil {
				return err
			}
		}
	}
	return tw.Close()
}

func writeZip(w io.Writer, es []entry, srcs map[string]string) error {
	zw := zip.NewWriter(w)
	for _, e := range es {
		h := &zip.FileHeader{Name: e.name, Modified: time.Unix(e.mtime, 0).UTC()}
		h.SetMode(e.mode)
		switch e.mode.Type() {
		case fs.ModeDir:
			h.Name += "/"
		case fs.ModeSymlink:
		default:
			h.Method = zip.Deflate
		}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		switch e.mode.Type() {
		case fs.ModeSymlink:
			_, err = io.WriteString(fw, e.link)
		case 0:
			err = copyFile(fw, e, srcs[e.name])
		}
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// readArchive reads the content listing of the archive at p.
func readArchive(p, format string) ([]entry, error) {
	if format == "zip" {
		return readZip(p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if format == "tgz" {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		r = gz
	}
	tr := tar.NewReader(r)
	var es []entry
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return es, nil
		}
		if err != nil {
			return nil, err
		}
		e := entry{name: strings.TrimSuffix(h.Name, "/"), mode: h.FileInfo().Mode() & (fs.ModeType | modeBits),
			mtime: h.ModTime.Unix(), uid: h.Uid, gid: h.Gid, link: h.Linkname}
		if h.Typeflag == tar.TypeReg {
			if e.size, e.hash, err = hashReader(tr); err != nil {
				return nil, err
			}
		}
		es = append(es, e)
	}
}

func readZip(p string) ([]entry, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var es []entry
	for _, f := range zr.File {
		e := entry{name: strings.TrimSuffix(f.Name, "/"), mode: f.Mode() & (fs.ModeType | modeBits), mtime: f.Modified.Unix()}
		if t := e.mode.Type(); t == 0 || t == fs.ModeSymlink {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			if t == 0 {
				e.size, e.hash, err = hashReader(rc)
			} else {
				var b []byte
				b, err = io.ReadAll(io.LimitReader(rc, 1<<16))
				e.link = string(b)
			}
			rc.Close()
			if err != nil {
				return nil, err
			}
		}
		es = append(es, e)
	}
	return es, nil
}

func hashReader(r io.Reader) (int64, string, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	return n, hex.EncodeToString(h.Sum(nil)), err
}
