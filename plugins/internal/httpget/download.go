// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// Download saves rawURL at dest and returns the file's path. When dest is a folder, the file name comes from
// the Content-Disposition header, else from the end of the (last, after redirects) URL.
//
// matches, when not nil, says whether a file has the wanted content (a checksum check). An existing dest
// file that matches is kept without any request. A download that does not match fails and leaves the old file.
// A download with the same bytes as the existing file changes nothing. Otherwise the file is replaced
// atomically through r.Change: a temporary file in the same folder, then a rename; with checkOnly the
// download happens but the file stays. resp is nil when no request was made; its body is closed.
func Download(r *task.Run, rawURL, dest string, o Options, matches func(path string) (bool, error)) (file string, resp *http.Response, err error) {
	if real, err := filepath.EvalSymlinks(dest); err == nil {
		dest = real
	}
	fi, err := os.Stat(dest)
	isDir := err == nil && fi.IsDir()
	if err == nil && !isDir && matches != nil {
		ok, err := matches(dest)
		if err != nil {
			return "", nil, err
		}
		if ok {
			return dest, nil, nil
		}
	}
	resp, err = Do(rawURL, o)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return "", resp, err
	}
	defer resp.Body.Close()
	file = dest
	if isDir {
		name, err := FileName(resp.Header.Get("Content-Disposition"), resp.Request.URL)
		if err != nil {
			return "", resp, err
		}
		file = filepath.Join(dest, name)
		if real, err := filepath.EvalSymlinks(file); err == nil {
			file = real
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*.tmp")
	if err != nil {
		return "", resp, err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name()) // a no-op after the rename
	}()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		return "", resp, fmt.Errorf("download %s: %w", resp.Request.URL.Redacted(), err)
	}
	if err := tmp.Sync(); err != nil {
		return "", resp, err
	}
	if err := tmp.Close(); err != nil {
		return "", resp, err
	}
	if matches != nil {
		ok, err := matches(tmp.Name())
		if err != nil {
			return "", resp, err
		}
		if !ok {
			return "", resp, fmt.Errorf("the file downloaded from %s does not have the wanted checksum", resp.Request.URL.Redacted())
		}
	}
	mode := fs.FileMode(0o644)
	if old, err := os.Stat(file); err == nil {
		if old.IsDir() {
			return "", resp, fmt.Errorf("%s is a folder", file)
		}
		same, err := sameContent(file, tmp.Name())
		if err != nil {
			return "", resp, err
		}
		if same {
			return file, resp, nil
		}
		mode = old.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", resp, err
	}
	if o.Private {
		mode = 0o600
	}
	// shortcut: the replaced file's owner and ACL are not kept, only its mode; the get-url tasks set them after.
	return file, resp, r.Change("save "+resp.Request.URL.Redacted()+" as "+file, func() error {
		if err := os.Chmod(tmp.Name(), mode); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), file)
	})
}

// sameContent says whether two files hold the same bytes.
func sameContent(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	if sa, sb := fileSize(fa), fileSize(fb); sa != sb || sa < 0 {
		return false, nil
	}
	ba, bb := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if na != nb || !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if ea != nil || eb != nil {
			if (ea == io.EOF || ea == io.ErrUnexpectedEOF) && (eb == io.EOF || eb == io.ErrUnexpectedEOF) {
				return true, nil
			}
			return false, errors.Join(ignoreEOF(ea), ignoreEOF(eb))
		}
	}
}

func fileSize(f *os.File) int64 {
	fi, err := f.Stat()
	if err != nil {
		return -1
	}
	return fi.Size()
}

func ignoreEOF(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil
	}
	return err
}

// FileName is the name to save a download under: the filename of the Content-Disposition header cd, else the
// last part of u's path. Names with / \ : .. or a control character are refused, so a file cannot land
// outside the folder.
// shortcut: Windows device names (CON, NUL) and trailing dots or spaces are not refused; refuse them if a
// server is not trusted to send sane names.
func FileName(cd string, u *url.URL) (string, error) {
	name := ""
	if _, params, err := mime.ParseMediaType(cd); err == nil {
		name = params["filename"]
	}
	if name == "" && u != nil {
		name = path.Base(u.Path)
	}
	if name == "" || name == "." || name == "/" || strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") ||
		strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", fmt.Errorf("the download's file name %q is not a plain file name; give dest as a file path", name)
	}
	return name, nil
}
