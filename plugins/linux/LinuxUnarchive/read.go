// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"minzo.dev/plugins/linux/internal/fileattrs"
)

// entry is one member of an archive.
type entry struct {
	raw   string // the name as the archive has it, for messages
	name  string // checked and cleaned, / separated, no trailing /; "" for the archive's top (./)
	typ   byte   // f file, d folder, l symbolic link, h hard link, x anything else (device, FIFO)
	mode  fs.FileMode
	size  int64
	mtime time.Time
	link  string // the target of l and h
}

// lookPath finds the xz and zstd programs; tests replace it.
var lookPath = exec.LookPath

// kinds by their first bytes; tar has "ustar" at offset 257.
var magic = []struct {
	kind string
	sig  []byte
}{
	{"zip", []byte("PK\x03\x04")}, {"zip", []byte("PK\x05\x06")}, {"gzip", []byte{0x1f, 0x8b}}, {"bzip2", []byte("BZh")},
	{"xz", []byte{0xfd, '7', 'z', 'X', 'Z', 0}}, {"zstd", []byte{0x28, 0xb5, 0x2f, 0xfd}},
}

// detect says what kind of archive the file at p is, from its content, and checks the tool a kind needs.
func detect(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 263)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	kind := ""
	for _, m := range magic {
		if bytes.HasPrefix(head, m.sig) {
			kind = m.kind
			break
		}
	}
	if kind == "" && len(head) >= 262 && string(head[257:262]) == "ustar" {
		kind = "tar"
	}
	switch kind {
	case "":
		return "", fmt.Errorf("the input src %s is not a zip, tar, gzip, bzip2, xz or zstd archive", p)
	case "xz", "zstd":
		if _, err := lookPath(kind); err != nil {
			return "", fmt.Errorf("the input src %s is %s compressed, which needs the %s program; it is not on this machine (install it, or use a .tar.gz or .zip)", p, kind, kind)
		}
	}
	return kind, nil
}

// walk calls fn for each entry of the archive at p in order. body holds a file's content; fn may leave
// it unread. An entry whose name is unsafe stops the walk with an error.
func walk(p, kind string, fn func(e entry, body io.Reader) error) error {
	if kind == "zip" {
		return walkZip(p, fn)
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	switch kind {
	case "gzip":
		gz, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("read the gzip data of %s: %w", p, err)
		}
		defer gz.Close()
		r = gz
	case "bzip2":
		r = bzip2.NewReader(f)
	case "xz", "zstd":
		var stderr bytes.Buffer
		cmd := exec.Command(kind, "-dc") // reads the archive on stdin, so no file name reaches its argv
		cmd.Stdin, cmd.Stderr = f, &stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("run %s: %w", kind, err)
		}
		werr := walkTar(p, out, fn)
		if werr != nil {
			cmd.Process.Kill()
		} else {
			io.Copy(io.Discard, out) // let the program end on its own
		}
		if err := cmd.Wait(); werr == nil && err != nil {
			return fmt.Errorf("%s could not read %s: %v %s", kind, p, err, strings.TrimSpace(stderr.String()))
		}
		return werr
	}
	return walkTar(p, r, fn)
}

func walkTar(p string, r io.Reader, fn func(e entry, body io.Reader) error) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) { // names are checked below
			return fmt.Errorf("read the tar archive %s: %w", p, err)
		}
		e := entry{raw: h.Name, mode: fs.FileMode(h.Mode) & fs.ModePerm, size: h.Size, mtime: h.ModTime, link: h.Linkname}
		if h.Mode&0o4000 != 0 {
			e.mode |= fs.ModeSetuid
		}
		if h.Mode&0o2000 != 0 {
			e.mode |= fs.ModeSetgid
		}
		if h.Mode&0o1000 != 0 {
			e.mode |= fs.ModeSticky
		}
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeRegA, tar.TypeGNUSparse:
			e.typ = 'f'
		case tar.TypeDir:
			e.typ = 'd'
		case tar.TypeSymlink:
			e.typ = 'l'
		case tar.TypeLink:
			e.typ = 'h'
		default:
			e.typ = 'x'
		}
		if err := clean(&e); err != nil {
			return err
		}
		if err := fn(e, tr); err != nil {
			return err
		}
	}
}

func walkZip(p string, fn func(e entry, body io.Reader) error) error {
	zr, err := zip.OpenReader(p)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return fmt.Errorf("read the zip archive %s: %w", p, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		m := f.Mode()
		e := entry{raw: f.Name, mode: m & fileattrs.ModeBits, size: int64(f.UncompressedSize64), mtime: f.Modified}
		switch {
		case m.IsDir() || strings.HasSuffix(f.Name, "/"):
			e.typ = 'd'
		case m&fs.ModeSymlink != 0:
			e.typ = 'l'
		case m.IsRegular():
			e.typ = 'f'
		default:
			e.typ = 'x'
		}
		var body io.ReadCloser
		if e.typ == 'f' || e.typ == 'l' {
			if body, err = f.Open(); err != nil {
				return fmt.Errorf("read %s in %s: %w", f.Name, p, err)
			}
		}
		if e.typ == 'l' {
			b, err := io.ReadAll(io.LimitReader(body, 4096))
			body.Close()
			if err != nil {
				return fmt.Errorf("read %s in %s: %w", f.Name, p, err)
			}
			e.link, body = string(b), nil
		}
		err := clean(&e)
		if err == nil {
			var r io.Reader = strings.NewReader("")
			if body != nil {
				r = body
			}
			err = fn(e, r)
		}
		if body != nil {
			body.Close()
		}
		if err != nil {
			return err
		}
	}
	return nil
}
