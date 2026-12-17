// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// archiveCaps bound what one downloaded archive may expand to (R50); tests lower them.
var archiveCaps = struct{ bytes, entries int64 }{protocol.MaxExpandedBytes, protocol.MaxArchiveEntries}

// packCount is what packArchive packed: files and links, and the bytes of the files before packing.
type packCount struct{ files, bytes int64 }

// packArchive writes root, a folder or one file, to w as tar+gzip (KTD12): a sorted walk of
// regular files, folders and links that stay inside root, with permission bits only and no
// owners. A single file is a one-entry archive.
func packArchive(ctx context.Context, root string, w io.Writer) (packCount, error) {
	var n packCount
	top, err := filepath.EvalSymlinks(root)
	if err != nil {
		return n, err
	}
	fi, err := os.Stat(top)
	if err != nil {
		return n, err
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if fi.IsDir() {
		err = filepath.WalkDir(top, func(p string, _ fs.DirEntry, err error) error {
			if err != nil || p == top {
				return err
			}
			rel, err := filepath.Rel(top, p)
			if err != nil {
				return err
			}
			return packEntry(ctx, tw, p, filepath.ToSlash(rel), &n)
		})
	} else {
		err = packEntry(ctx, tw, top, filepath.Base(root), &n)
	}
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = gz.Close()
	}
	return n, err
}

// packEntry writes the entry name of the file at p (R45: a link must stay inside the archive).
func packEntry(ctx context.Context, tw *tar.Writer, p, name string, n *packCount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	h := &tar.Header{Name: name, Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime()}
	switch {
	case fi.Mode().IsRegular():
		h.Typeflag, h.Size = tar.TypeReg, fi.Size()
		n.files++
		n.bytes += fi.Size()
	case fi.IsDir():
		h.Typeflag, h.Name = tar.TypeDir, name+"/"
	case fi.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(p)
		if err != nil {
			return err
		}
		if !linkInside(name, target) {
			return fmt.Errorf("the link %s points to %s, outside the folder to publish", p, target)
		}
		h.Typeflag, h.Linkname = tar.TypeSymlink, filepath.ToSlash(target)
		n.files++
	default:
		return fmt.Errorf("%s is not a file, a folder or a link, so it cannot be published", p)
	}
	if err := tw.WriteHeader(h); err != nil || h.Typeflag != tar.TypeReg {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, ctxReader{ctx, f})
	return err
}

// linkInside reports whether the link name (slash form) with target resolves inside the
// archive's folder, read as written: relative, without a volume, and not above the top.
func linkInside(name, target string) bool {
	t := filepath.FromSlash(target)
	return !filepath.IsAbs(t) && filepath.VolumeName(t) == "" && !strings.HasPrefix(filepath.ToSlash(t), "/") &&
		filepath.IsLocal(filepath.Join(filepath.Dir(filepath.FromSlash(name)), t))
}

// ctxReader ends a copy when ctx ends (R46).
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// sizeCap counts the bytes of an archive being written and fails past MaxArtifactSize (R8).
type sizeCap struct{ n int64 }

func (c *sizeCap) Write(p []byte) (int, error) {
	if c.n += int64(len(p)); c.n > protocol.MaxArtifactSize {
		return 0, fmt.Errorf("the archive is over %d bytes, the most one artifact may hold", int64(protocol.MaxArtifactSize))
	}
	return len(p), nil
}

// readArchive calls fn with each entry of the tar+gzip file at path, until fn fails or ctx ends.
func readArchive(ctx context.Context, path string, fn func(*tar.Header, io.Reader) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("the archive cannot be read: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		switch {
		case err == io.EOF:
			return nil
		case errors.Is(err, tar.ErrInsecurePath):
			return fmt.Errorf("the archive entry %q would land outside the target folder", h.Name)
		case err != nil:
			return fmt.Errorf("the archive cannot be read: %w", err)
		}
		if err := fn(h, tr); err != nil {
			return err
		}
	}
}

// scanArchive checks every entry of the archive at path before anything of it is written (R10,
// R45, R50) and returns how many files and links it holds.
func scanArchive(ctx context.Context, archive string) (int, error) {
	var files, entries, size int64
	links := map[string]string{} // link name -> target, slash form
	err := readArchive(ctx, archive, func(h *tar.Header, _ io.Reader) error {
		if entries++; entries > archiveCaps.entries {
			return fmt.Errorf("the archive holds more than %d entries, the most one artifact may hold", archiveCaps.entries)
		}
		if err := checkEntry(h); err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, ok := links[dir]; ok {
				return fmt.Errorf("the archive entry %q lies under the link %q", h.Name, dir)
			}
		}
		if h.Typeflag == tar.TypeSymlink {
			links[name] = h.Linkname
		}
		if h.Typeflag != tar.TypeDir {
			files++
		}
		if size += h.Size; size > archiveCaps.bytes {
			return fmt.Errorf("the archive expands to more than %d bytes, the most one artifact may expand to", archiveCaps.bytes)
		}
		return nil
	})
	if err != nil {
		return int(files), err
	}
	// A target checked as written may still leave the folder through another link of the
	// archive, wherever that link comes in the archive.
	isLink := func(p string) bool { _, ok := links[p]; return ok }
	for name, target := range links {
		if throughLink(name, target, isLink) {
			return int(files), fmt.Errorf("the archive link %q points to %q, through another link of the archive", name, target)
		}
	}
	return int(files), nil
}

// throughLink reports whether the target of the link name (both slash form) passes through a
// folder for which isLink is true, where reading it as written no longer holds.
func throughLink(name, target string, isLink func(string) bool) bool {
	p := path.Dir(name)
	for _, c := range strings.Split(target, "/") {
		if p != "." && isLink(p) {
			return true
		}
		p = path.Join(p, c)
	}
	return false
}

// checkEntry refuses an entry that is not a file, a folder or a link, whose name is not a plain
// relative path on Linux and on Windows, or a link that leaves the archive's folder.
func checkEntry(h *tar.Header) error {
	if err := checkEntryName(h.Name); err != nil {
		return err
	}
	name := strings.TrimSuffix(h.Name, "/")
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeDir:
	case tar.TypeSymlink:
		if runtime.GOOS == "windows" {
			return fmt.Errorf("the archive holds the link %q, which a Windows agent does not extract", h.Name)
		}
		if strings.ContainsAny(h.Linkname, `\:`) || !linkInside(name, h.Linkname) {
			return fmt.Errorf("the archive link %q points to %q, outside the target folder", h.Name, h.Linkname)
		}
	default:
		return fmt.Errorf("the archive entry %q is not a file, a folder or a link", h.Name)
	}
	return nil
}

// checkEntryName refuses a tar or zip entry name that is not a plain relative path on Linux and
// on Windows (KTD3).
func checkEntryName(name string) error {
	n := strings.TrimSuffix(name, "/")
	if strings.ContainsAny(n, `\:`) || !filepath.IsLocal(filepath.FromSlash(n)) {
		return fmt.Errorf("the archive entry %q would land outside the target folder or is not a valid name", name)
	}
	return nil
}

// extractArchive writes the entries of the scanned archive at path that keep matches into
// root, with permission bits only, and returns how many files and links it wrote. root refuses
// any path that leaves it, through links already on disk too.
func extractArchive(ctx context.Context, path string, root *os.Root, keep func(string) bool) (int, error) {
	n := 0
	err := readArchive(ctx, path, func(h *tar.Header, r io.Reader) error {
		slash := strings.TrimSuffix(h.Name, "/")
		if !keep(slash) {
			return nil
		}
		name, perm := filepath.FromSlash(slash), fs.FileMode(h.Mode).Perm()
		if h.Typeflag == tar.TypeDir {
			return root.MkdirAll(name, perm|0o700)
		}
		if dir := filepath.Dir(name); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		n++
		if h.Typeflag == tar.TypeSymlink {
			// A targetPath that is not emptied first may hold links of its own.
			onDisk := func(p string) bool {
				fi, err := root.Lstat(filepath.FromSlash(p))
				return err == nil && fi.Mode()&fs.ModeSymlink != 0
			}
			if throughLink(slash, h.Linkname, onDisk) {
				return fmt.Errorf("the archive link %q points to %q, through a link in the target folder", h.Name, h.Linkname)
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return root.Symlink(filepath.FromSlash(h.Linkname), name)
		}
		// Remove first: a read-only file, such as one of a Go module cache, refuses to be opened.
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, ctxReader{ctx, r})
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	})
	return n, err
}

// itemPattern is the itemPattern input of ArtifactDownload@1, one pattern a line: ** for any
// folders, * and ? within a name, and a ! line that keeps what its pattern does not match. A
// file is kept when any line keeps it, so a ! line never removes what another line kept.
type itemPattern []string

func newItemPattern(text string) itemPattern {
	var p itemPattern
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			p = append(p, l)
		}
	}
	if len(p) == 0 {
		return itemPattern{"**"}
	}
	return p
}

// keep reports whether a line keeps the entry name (slash form).
func (p itemPattern) keep(name string) bool {
	for _, l := range p {
		neg := strings.HasPrefix(l, "!")
		if globSegs(strings.Split(strings.TrimPrefix(l, "!"), "/"), strings.Split(name, "/"), true) != neg {
			return true
		}
	}
	return false
}
