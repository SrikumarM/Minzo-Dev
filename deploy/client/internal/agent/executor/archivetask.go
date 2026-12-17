// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// runFileArchive packs rootFolderOrFile into archiveFile as zip, tar or tar.gz (R5, KTD3). An
// archive is always written to a temp file and renamed into place; adding to an existing zip or
// plain tar copies its entries into that file first, except those the new files replace.
func runFileArchive(ctx context.Context, s *stepRun) (string, error) {
	root := s.underWorkDir(inputOr(s, "rootFolderOrFile", "$(Build.BinariesDirectory)"))
	archive := s.underWorkDir(inputOr(s, "archiveFile", "$(Build.ArtifactStagingDirectory)/$(Build.BuildId).zip"))
	// The compiler refuses other literal values; a $(macro) may still bring one.
	format, comp := strings.ToLower(inputOr(s, "archiveType", "zip")), strings.ToLower(inputOr(s, "tarCompression", "gz"))
	switch {
	case format == "tar" && comp == "gz":
		format = "tar.gz"
	case format == "tar" && comp == "none", format == "zip":
	default:
		return "", fmt.Errorf("the archive type '%s' with tarCompression '%s' is not supported: use zip, or tar with gz or none", format, comp)
	}
	verbose, quiet := boolInput(s, "verbose", false), boolInput(s, "quiet", false)
	fi, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("the folder or file to archive cannot be read: %w", err)
	}
	appendTo := ""
	if _, err := os.Stat(archive); err == nil {
		if boolInput(s, "replaceExistingArchive", true) {
			if err := os.Remove(archive); err != nil {
				return "", err
			}
		} else {
			appendTo = archive
		}
	}
	// Every file is found before anything is written; the archive never packs itself.
	type item struct{ path, name string }
	var items []item
	if !fi.IsDir() {
		items = append(items, item{root, filepath.Base(root)})
	} else {
		prefix := ""
		if boolInput(s, "includeRootFolder", true) {
			prefix = filepath.Base(root) + "/"
		}
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || samePath(p, archive) {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			if rel = filepath.ToSlash(rel); rel == "." {
				rel = ""
			}
			if name := strings.TrimSuffix(prefix+rel, "/"); name != "" {
				items = append(items, item{p, name})
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	if !quiet || verbose {
		s.log("Writing " + archive)
	}
	adding := map[string]bool{}
	for _, it := range items {
		adding[it.name] = true
	}
	n := 0
	err = writeShared(archive, func(w io.Writer) error {
		out := newArchiveOut(w, format)
		if appendTo != "" {
			if err := out.copyOld(appendTo, adding); err != nil {
				return err
			}
		}
		for _, it := range items {
			fi, err := os.Stat(it.path) // a file link packs its content
			if err != nil {
				return err
			}
			if fi.IsDir() && !isDirEntry(it.path) {
				s.log("Skipped the folder link " + it.path)
				continue
			}
			if err := out.add(ctx, it.path, it.name, fi); err != nil {
				return err
			}
			if !fi.IsDir() {
				n++
			}
			if verbose {
				s.log("Added " + it.name)
			}
		}
		return out.close()
	})
	if err != nil {
		return "", fmt.Errorf("write the archive %s: %w", archive, err)
	}
	s.log(fmt.Sprintf("Archived %d files to %s", n, archive))
	return protocol.Succeeded, nil
}

// isDirEntry reports whether p is a folder itself, not a link to one.
func isDirEntry(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}

// archiveOut writes a zip, tar or tar.gz archive.
type archiveOut struct {
	zw *zip.Writer
	tw *tar.Writer
	gz *gzip.Writer
}

func newArchiveOut(w io.Writer, format string) *archiveOut {
	switch format {
	case "zip":
		return &archiveOut{zw: zip.NewWriter(w)}
	case "tar.gz":
		gz := gzip.NewWriter(w)
		return &archiveOut{tw: tar.NewWriter(gz), gz: gz}
	}
	return &archiveOut{tw: tar.NewWriter(w)}
}

// add writes the file or folder at p, of info fi, as the entry name.
func (a *archiveOut) add(ctx context.Context, p, name string, fi fs.FileInfo) error {
	var w io.Writer
	var err error
	if a.zw != nil {
		h, herr := zip.FileInfoHeader(fi)
		if herr != nil {
			return herr
		}
		h.Name, h.Method = name, zip.Deflate
		if fi.IsDir() {
			h.Name, h.Method = name+"/", zip.Store
		}
		w, err = a.zw.CreateHeader(h)
	} else {
		h := &tar.Header{Name: name, Typeflag: tar.TypeReg, Size: fi.Size(), Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime()}
		if fi.IsDir() {
			h.Name, h.Typeflag, h.Size = name+"/", tar.TypeDir, 0
		}
		w, err = a.tw, a.tw.WriteHeader(h)
	}
	if err != nil || fi.IsDir() {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, ctxReader{ctx, f})
	return err
}

func (a *archiveOut) close() error {
	if a.zw != nil {
		return a.zw.Close()
	}
	if err := a.tw.Close(); err != nil || a.gz == nil {
		return err
	}
	return a.gz.Close()
}

// copyOld copies the entries of the existing archive at p, other than those named in skip.
// Only a zip or a plain tar takes new files (R5).
func (a *archiveOut) copyOld(p string, skip map[string]bool) error {
	if a.zw != nil {
		zr, err := zip.OpenReader(p)
		if err != nil {
			return fmt.Errorf("the existing archive cannot be read as a zip: %w", err)
		}
		defer zr.Close()
		for _, f := range zr.File {
			if !skip[strings.TrimSuffix(f.Name, "/")] {
				if err := a.zw.Copy(f); err != nil {
					return err
				}
			}
		}
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	if kind, err := sniffArchive(f); err != nil || kind != "tar" || a.gz != nil {
		return fmt.Errorf("files cannot be added to a compressed or non-tar archive: only a zip or an uncompressed tar takes new files")
	}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return err
		}
		if skip[strings.TrimSuffix(h.Name, "/")] {
			continue
		}
		if err := a.tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(a.tw, tr); err != nil {
			return err
		}
	}
}

// writeAtomic writes p through fn into a temp file beside it and renames that over p.
func writeAtomic(p string, fn func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = fn(tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// writeShared is writeAtomic for a file that other accounts may read: it keeps the mode of the file it
// replaces, and a new one gets 0644, not the 0600 of a temp file.
func writeShared(p string, fn func(io.Writer) error) error {
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(p); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := writeAtomic(p, fn); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}

// sniffArchive reads the format of the archive in f from its header (KTD3): zip, gzip or tar,
// or "" for none of them. It leaves f at its start.
func sniffArchive(f *os.File) (string, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	head = head[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")):
		return "zip", nil
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		return "gzip", nil
	case bytes.HasPrefix(head, []byte("BZh")):
		return "bzip2", nil
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		return "tar", nil
	}
	return "", nil
}

// runFileExtract extracts every archive archiveFilePatterns matches into destinationFolder, in
// match order (R6, KTD3).
func runFileExtract(ctx context.Context, s *stepRun) (string, error) {
	archives, err := globFind(s.sources, inputOr(s, "archiveFilePatterns", "**/*.zip"), false, true)
	if err != nil {
		return "", err
	}
	if len(archives) == 0 {
		return "", fmt.Errorf("no archive matches 'archiveFilePatterns'")
	}
	dest, err := inputPath(s, "destinationFolder")
	if err != nil {
		return "", err
	}
	if boolInput(s, "cleanDestinationFolder", true) {
		if err := cleanFolder(s, dest); err != nil {
			return "", err
		}
	} else if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return "", err
	}
	defer root.Close()
	overwrite := boolInput(s, "overwriteExistingFiles", false)
	for _, a := range archives {
		s.log("Extracting " + a)
		n, err := extractInto(ctx, s, a, root, overwrite)
		if err != nil {
			return "", fmt.Errorf("extract %s: %w", a, err)
		}
		s.log(fmt.Sprintf("Extracted %d files from %s", n, a))
	}
	return protocol.Succeeded, nil
}

// extractInto writes the zip, tar or tar.gz archive at p into root, checking each entry as it
// is reached and counting bytes as they are read against the caps (R6, KTD3). Without
// overwrite, an existing file is kept and logged. It returns how many files it wrote.
func extractInto(ctx context.Context, s *stepRun, p string, root *os.Root, overwrite bool) (int, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	kind, err := sniffArchive(f)
	if err != nil {
		return 0, err
	}
	var entries, size int64
	n := 0
	// Links are deferred: a symlink written as it is read can be made to point through another link
	// that comes LATER in the archive, which the on-disk check cannot yet see. Collect every link
	// first, then run the whole-archive throughLink guard (as scanArchive does) before creating any,
	// so the streaming path has the artifact/cache path's guarantee (F12).
	links := map[string]string{} // link name (slash) -> target
	var order []string           // creation order, deterministic
	each := func(h *tar.Header, r io.Reader) error {
		if entries++; entries > archiveCaps.entries {
			return fmt.Errorf("the archive holds more than %d entries", archiveCaps.entries)
		}
		if err := checkEntry(h); err != nil {
			return err
		}
		slash := strings.TrimSuffix(h.Name, "/")
		// An entry under a link already seen would be written through that link; refuse it as the
		// whole-archive scan does, rather than silently resolving it (F12).
		for dir := path.Dir(slash); dir != "."; dir = path.Dir(dir) {
			if _, ok := links[dir]; ok {
				return fmt.Errorf("the archive entry %q lies under the link %q", h.Name, dir)
			}
		}
		if h.Typeflag == tar.TypeSymlink {
			if _, dup := links[slash]; !dup {
				order = append(order, slash)
			}
			links[slash] = h.Linkname
			return nil
		}
		wrote, err := writeEntry(ctx, s, root, h, &capReader{r: r, n: &size}, overwrite)
		if wrote {
			n++
		}
		return err
	}
	read := func() error {
		switch kind {
		case "zip":
			fi, err := f.Stat()
			if err != nil {
				return err
			}
			zr, err := zip.NewReader(f, fi.Size())
			if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
				return fmt.Errorf("the archive cannot be read: %w", err)
			}
			for _, zf := range zr.File {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := eachZip(zf, each); err != nil {
					return err
				}
			}
			return nil
		case "gzip", "bzip2", "tar":
			var r io.Reader = f
			switch kind {
			case "gzip":
				gz, err := gzip.NewReader(f)
				if err != nil {
					return fmt.Errorf("the archive cannot be read: %w", err)
				}
				r = gz
			case "bzip2":
				r = bzip2.NewReader(f)
			}
			tr := tar.NewReader(r)
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				h, err := tr.Next()
				if err == io.EOF {
					return nil
				}
				if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
					return fmt.Errorf("the archive cannot be read: %w", err)
				}
				if err := each(h, tr); err != nil {
					return err
				}
			}
		}
		return fmt.Errorf("the file is not a zip, tar, or gzip- or bzip2-compressed tar archive")
	}
	if err := read(); err != nil {
		return n, err
	}
	isLink := func(p string) bool { _, ok := links[p]; return ok }
	for _, name := range order {
		if throughLink(name, links[name], isLink) {
			return n, fmt.Errorf("the archive link %q points to %q, through another link of the archive", name, links[name])
		}
	}
	for _, name := range order {
		wrote, err := writeLink(s, root, name, links[name], overwrite)
		if wrote {
			n++
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// writeLink creates one deferred symlink. The whole-archive throughLink guard in extractInto has
// already run, so this does not repeat the on-disk check; it only honours overwrite and the parent.
func writeLink(s *stepRun, root *os.Root, slash, target string, overwrite bool) (bool, error) {
	name := filepath.FromSlash(slash)
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
	}
	if _, err := root.Lstat(name); err == nil && !overwrite {
		s.log("Skipped " + slash + ": it exists and overwriteExistingFiles is not set")
		return false, nil
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, root.Symlink(filepath.FromSlash(target), name)
}

// eachZip calls each with a zip entry as a tar header: \ in its name read as /, and a link's
// target as its Linkname.
func eachZip(zf *zip.File, each func(*tar.Header, io.Reader) error) error {
	h := &tar.Header{Name: strings.ReplaceAll(zf.Name, `\`, "/"), Typeflag: tar.TypeReg, Mode: int64(zf.Mode().Perm())}
	if h.Mode == 0 {
		h.Mode = 0o644
	}
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	switch m := zf.Mode(); {
	case strings.HasSuffix(h.Name, "/") || m.IsDir():
		h.Typeflag = tar.TypeDir
	case m&fs.ModeSymlink != 0:
		target, err := io.ReadAll(io.LimitReader(rc, 4096))
		if err != nil {
			return err
		}
		h.Typeflag, h.Linkname = tar.TypeSymlink, string(target)
	case !m.IsRegular():
		h.Typeflag = tar.TypeFifo // refused by checkEntry
	}
	return each(h, rc)
}

// capReader fails once the bytes read through every capReader sharing n pass the cap (R50).
type capReader struct {
	r io.Reader
	n *int64
}

func (c *capReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	if *c.n += int64(k); *c.n > archiveCaps.bytes {
		return k, fmt.Errorf("the archive expands to more than %d bytes", archiveCaps.bytes)
	}
	return k, err
}

// rootChtimes sets a file's times; tests make it fail.
var rootChtimes = (*os.Root).Chtimes

// writeEntry writes one checked entry into root and reports whether it wrote a file or link.
func writeEntry(ctx context.Context, s *stepRun, root *os.Root, h *tar.Header, r io.Reader, overwrite bool) (bool, error) {
	slash := strings.TrimSuffix(h.Name, "/")
	name, perm := filepath.FromSlash(slash), fs.FileMode(h.Mode).Perm()
	if h.Typeflag == tar.TypeDir {
		return false, root.MkdirAll(name, perm|0o700)
	}
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
	}
	if _, err := root.Lstat(name); err == nil && !overwrite {
		s.log("Skipped " + slash + ": it exists and overwriteExistingFiles is not set")
		return false, nil
	}
	// Symlinks are deferred and created by writeLink after extractInto's whole-archive link guard.
	if overwrite { // removed first, as a read-only file refuses to be opened
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if errors.Is(err, fs.ErrExist) && !overwrite {
		s.log("Skipped " + slash + ": it exists and overwriteExistingFiles is not set")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = io.Copy(out, ctxReader{ctx, r})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	// The archive's times, so make sees a source tree's generated files as up to date. A file
	// system that refuses them, such as some network mounts, keeps the extraction going.
	if err == nil && !h.ModTime.IsZero() {
		if terr := rootChtimes(root, name, h.ModTime, h.ModTime); terr != nil {
			s.warnOnce("chtimes", "the archive's file times could not be kept: "+terr.Error())
		}
	}
	return true, err
}
