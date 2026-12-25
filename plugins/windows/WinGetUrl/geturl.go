// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/web"
)

// writeFile places the downloaded file, keeping an existing file's ACL, owner and links; tests record it.
var writeFile = textfile.WriteFrom

// checksumMax is the largest checksum file read from checksumUrl.
const checksumMax = 16 << 20

func run(r *task.Run) error {
	opts, err := web.Options()
	if err != nil {
		return err
	}
	u, err := web.URL("url", true)
	if err != nil {
		return err
	}
	dest, err := task.Required("dest")
	if err != nil {
		return err
	}
	if err := check.Path("dest", dest); err != nil {
		return err
	}
	if opts.Method, err = web.Method("urlMethod"); err != nil {
		return err
	}
	force, set, err := task.Bool("force")
	if err != nil {
		return err
	}
	force = force || !set
	algo, err := task.Choice("checksumAlgorithm", "md5", "sha1", "sha256", "sha384", "sha512")
	if err != nil {
		return err
	}
	if algo == "" {
		algo = "sha1"
	}
	// A checksum file lists the file under the URL's last part, whatever dest calls it.
	name := path.Base(u.Path)
	var want *checksum.Checksum
	if v := task.Input("checksum"); v != "" {
		if task.Input("checksumUrl") != "" {
			return errors.New("the input checksum and the input checksumUrl are both set; keep one")
		}
		c, err := checksum.Parse(v, algo, name, nil)
		if err != nil {
			return fmt.Errorf("the input checksum: %w", err)
		}
		want = &c
	}
	cu, err := web.URL("checksumUrl", false)
	if err != nil {
		return err
	}

	// Every input is checked: requests from here on.
	if cu != nil {
		c, err := checksum.Parse(cu.String(), algo, name, func(string) ([]byte, error) { return fetch(cu, u, opts) })
		if err != nil {
			return err
		}
		want = &c
	}
	if want != nil {
		algo = want.Algo // a checksum written as <algo>:<hex> names its own
	}
	fi, err := os.Stat(dest)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	isDir := err == nil && fi.IsDir()

	// The file may be kept without a download: by its checksum, or, without force, by its age.
	var head *http.Response
	if !force && want == nil && err == nil {
		head = headRequest(u, opts)
	}
	file := dest
	if isDir {
		file = ""
		if head != nil {
			if file, err = target(dest, true, head); err != nil {
				return err
			}
		}
	}
	if file != "" {
		if fi, err := os.Stat(file); err == nil && !fi.IsDir() {
			switch {
			case want != nil && checksum.Verify(file, *want) == nil:
				task.Log("%s already has the %s checksum %s, so it is not downloaded", file, algo, want.Hex)
				setOutputs(file, want.Hex, "", "", fi.Size(), u.Redacted())
				return nil
			case head != nil && notNewer(head, fi):
				sum, err := sumFile(algo, file)
				if err != nil {
					return err
				}
				task.Log("%s is not older than the server's copy, so it is not downloaded", file)
				setOutputs(file, sum, "", strconv.Itoa(head.StatusCode), fi.Size(), head.Request.URL.Redacted())
				return nil
			}
		}
	}

	if r.CheckOnly && !web.SafeMethod(opts.Method) {
		// A method that may change the server is not sent by a checkOnly run.
		return r.Change("download "+u.Redacted()+" with "+opts.Method+" to "+dest, func() error { return nil })
	}
	resp, err := httpget.Do(u.String(), opts)
	if resp != nil {
		defer resp.Body.Close()
		task.SetOutput("statusCode", strconv.Itoa(resp.StatusCode))
	}
	if err != nil {
		return err
	}
	from := resp.Request.URL.Redacted()
	if file, err = target(dest, isDir, resp); err != nil {
		return err
	}
	// The download goes to a temporary file first, hashed on the way, so dest changes only when it is complete,
	// matches the checksum and differs, and a large file is never held in memory.
	tmp, err := os.CreateTemp("", "WinGetUrl-*.tmp")
	if err != nil {
		return err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	h, err := checksum.New(algo)
	if err != nil {
		return err
	}
	size, err := io.Copy(io.MultiWriter(tmp, h), resp.Body)
	if err != nil {
		return fmt.Errorf("download %s: %w", from, err)
	}
	src := fmt.Sprintf("%x", h.Sum(nil))
	if want != nil && !strings.EqualFold(src, want.Hex) {
		return fmt.Errorf("the file downloaded from %s has the %s checksum %s, not %s; %s is left as it was", from, algo, src, want.Hex, file)
	}
	old := ""
	switch fi, err := os.Stat(file); {
	case err == nil && fi.IsDir():
		return fmt.Errorf("%s is a folder", file)
	case err == nil:
		if old, err = sumFile(algo, file); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if old == src {
		task.Log("%s already holds what %s sends", file, from)
	} else if err := r.Change("save "+from+" as "+file, func() error {
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return writeFile(file, tmp)
	}); err != nil {
		return err
	}
	setOutputs(file, src, src, "", size, from) // statusCode is set above
	return nil
}

// target is the file a response is saved as: dest, or in folder dest under the name the server gives.
func target(dest string, isDir bool, resp *http.Response) (string, error) {
	if !isDir {
		return dest, nil
	}
	name, err := httpget.FileName(resp.Header.Get("Content-Disposition"), resp.Request.URL)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dest, name)
	// FileName lets device names such as CON through.
	if err := check.Path("dest", file); err != nil {
		return "", fmt.Errorf("the server's file name %q cannot be used: %w", name, err)
	}
	return file, nil
}

// headRequest asks for the URL's headers; nil when the server refuses, so the file is downloaded and compared.
func headRequest(u *url.URL, o httpget.Options) *http.Response {
	o.Method = "HEAD"
	resp, err := httpget.Do(u.String(), o)
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil {
		task.Log("The HEAD request for the file's age failed, so the file is downloaded and compared: %v", err)
		return nil
	}
	return resp
}

// notNewer says whether the server's Last-Modified is not after the local file's time.
func notNewer(head *http.Response, fi fs.FileInfo) bool {
	t, err := http.ParseTime(head.Header.Get("Last-Modified"))
	return err == nil && !t.After(fi.ModTime())
}

// fetch reads the checksum file at cu with the download's options. The download's credentials, and its
// Authorization and Cookie headers, go only to the download's own host and scheme.
func fetch(cu, u *url.URL, o httpget.Options) ([]byte, error) {
	o.Method, o.Status = "GET", nil
	if !strings.EqualFold(cu.Host, u.Host) || cu.Scheme != u.Scheme {
		o.User, o.Password, o.ForceBasic = "", "", false
		o.Header = o.Header.Clone()
		o.Header.Del("Authorization")
		o.Header.Del("Cookie")
	}
	resp, err := httpget.Do(cu.String(), o)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, checksumMax+1))
	if err != nil {
		return nil, err
	}
	if len(b) > checksumMax {
		return nil, fmt.Errorf("the checksum file %s is larger than %d bytes", cu.Redacted(), checksumMax)
	}
	return b, nil
}

func sumFile(algo, file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return checksum.Sum(algo, f)
}

func setOutputs(file, sumDest, sumSrc, status string, size int64, from string) {
	task.SetOutput("dest", file)
	task.SetOutput("checksumDest", sumDest)
	task.SetOutput("checksumSrc", sumSrc)
	if status != "" {
		task.SetOutput("statusCode", status)
	}
	task.SetOutput("size", strconv.FormatInt(size, 10))
	task.SetOutput("url", from)
}
