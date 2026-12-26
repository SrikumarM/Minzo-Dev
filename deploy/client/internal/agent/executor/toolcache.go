// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"minzo.dev/minzo/internal/agent/product"
	"minzo.dev/minzo/internal/version"
)

// The tool cache of the installer tasks (ADR 0028): <Agent.ToolsDirectory>/<tool>/<version>/<arch>/
// holds one tool, and <arch>.complete next to that folder is written last. A folder without its
// marker is a fill that did not finish and is fetched again.
//
// shortcut: installers download from the upstream URLs, not from the server's externals mirror,
// which does not exist yet; route them through it once it does (TD-101).

// toolClient fetches tool releases. The default transport honours HTTP_PROXY and HTTPS_PROXY.
var toolClient = &http.Client{}

// toolArch is the agent's CPU as the tool cache names it: x64, x86 or arm64.
func toolArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "x86"
	}
	return runtime.GOARCH
}

func (s *stepRun) toolsDir() string {
	d, _ := s.j.vars.get("Agent.ToolsDirectory")
	return d
}

// cachedTool is the folder of tool version arch when the cache holds a complete copy, else "".
func (s *stepRun) cachedTool(tool, version, arch string) string {
	dir := filepath.Join(s.toolsDir(), tool, version, arch)
	if _, err := os.Stat(dir + ".complete"); err != nil {
		return ""
	}
	return dir
}

// cachedVersions lists the versions of tool the cache holds complete for arch.
func (s *stepRun) cachedVersions(tool, arch string) []string {
	ents, _ := os.ReadDir(filepath.Join(s.toolsDir(), tool))
	var out []string
	for _, e := range ents {
		if e.IsDir() && s.cachedTool(tool, e.Name(), arch) != "" {
			out = append(out, e.Name())
		}
	}
	return out
}

// cacheTool fills the cache folder of tool version arch with fill and marks it complete. What
// an earlier fill left there is removed first; a failed fill is removed too.
func (s *stepRun) cacheTool(tool, version, arch string, fill func(dir string) error) (string, error) {
	dir := filepath.Join(s.toolsDir(), tool, version, arch)
	if err := os.Remove(dir + ".complete"); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := fill(dir); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	if err := os.WriteFile(dir+".complete", nil, 0o644); err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Cached %s %s (%s) in %s", tool, version, arch, dir))
	return dir, nil
}

// fetchOpts are how a tool download behaves. The zero value tries 3 times, waiting 1 s and
// then 2 s, with no time limit per request.
type fetchOpts struct {
	retries int           // extra attempts; -1 means none
	delay   time.Duration // fixed wait between attempts; 0 waits 1 s more after each attempt
	timeout time.Duration // per request; 0 means none
	header  http.Header
	client  *http.Client // nil means toolClient
}

func (o fetchOpts) tries() int {
	if o.retries == 0 {
		return 3
	}
	return max(o.retries, 0) + 1
}

// statusError is a GET that answered other than 200.
type statusError struct {
	url    string
	code   int
	status string
}

func (e *statusError) Error() string { return "GET " + e.url + " answered " + e.status }

// final says whether trying again cannot help: a client error other than a timeout or a rate
// limit.
func (e *statusError) final() bool {
	return e.code >= 400 && e.code < 500 && e.code != http.StatusRequestTimeout && e.code != http.StatusTooManyRequests
}

// isNotFound says whether err is a 404, or a 403, which S3-style hosts answer for a missing key.
func isNotFound(err error) bool {
	var se *statusError
	return errors.As(err, &se) && (se.code == http.StatusNotFound || se.code == http.StatusForbidden)
}

// redactURL is u for the log: without its query, which may carry a signature or token, and
// without user information.
func redactURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return "(a URL that does not parse)"
	}
	p.User, p.RawQuery, p.ForceQuery = nil, "", false
	return p.String()
}

// fetch GETs u and hands the body of a 200 answer and its announced length (-1 when unknown) to
// read, trying again after a network error, a server error, a timeout or a rate limit as o
// says.
func fetch(ctx context.Context, s *stepRun, u string, o fetchOpts, read func(r io.Reader, size int64) error) error {
	var err error
	for n := 1; ; n++ {
		err = fetchOnce(ctx, u, o, read)
		var se *statusError
		if err == nil || errors.As(err, &se) && se.final() || errors.Is(err, errPlainHTTP) || n >= o.tries() || ctx.Err() != nil {
			return err
		}
		wait := o.delay
		if wait == 0 {
			wait = time.Duration(n) * time.Second
		}
		s.log(fmt.Sprintf("Download attempt %d of %d failed, trying again in %s: %v", n, o.tries(), wait, err))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// errPlainHTTP refuses a tool download that is not https: a machine on the path could change the
// archive and its checksum together.
var errPlainHTTP = errors.New("a tool download must use https; plain http is allowed only to this machine (localhost)")

// toolURLAllowed says whether a tool may be downloaded from u: https, or http to a loopback host.
func toolURLAllowed(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	h := u.Hostname()
	ip := net.ParseIP(h)
	return u.Scheme == "http" && (strings.EqualFold(h, "localhost") || ip != nil && ip.IsLoopback())
}

func fetchOnce(ctx context.Context, u string, o fetchOpts, read func(io.Reader, int64) error) error {
	if o.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return &statusError{url: redactURL(u), code: 400, status: "a bad request: " + err.Error()}
	}
	for k, v := range o.header {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", product.Exe()+"/"+version.Version)
	c := o.client
	if c == nil { // a tool download, also its checksum and index: https only, redirects too
		if !toolURLAllowed(req.URL) {
			return fmt.Errorf("GET %s: %w", redactURL(u), errPlainHTTP)
		}
		tc := *toolClient // a copy: tests swap toolClient
		tc.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if !toolURLAllowed(r.URL) {
				return fmt.Errorf("a redirect to %s: %w", redactURL(r.URL.String()), errPlainHTTP)
			}
			return nil
		}
		c = &tc
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the error repeats the URL, query included
		}
		return fmt.Errorf("GET %s: %w", redactURL(u), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &statusError{url: redactURL(u), code: resp.StatusCode, status: resp.Status}
	}
	return read(resp.Body, resp.ContentLength)
}

// download saves u to a new file in the step's temp folder, named with ext, and returns it. A
// body shorter or longer than its Content-Length fails the attempt.
func download(ctx context.Context, s *stepRun, u, ext string, o fetchOpts) (string, error) {
	s.log("Downloading " + redactURL(u))
	f, err := os.CreateTemp(s.temp, "tool-*"+ext)
	if err != nil {
		return "", err
	}
	defer f.Close()
	err = fetch(ctx, s, u, o, func(r io.Reader, size int64) error {
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		n, err := io.Copy(f, ctxReader{ctx, r})
		switch {
		case err != nil:
			return fmt.Errorf("the download of %s stopped after %d bytes: %w", redactURL(u), n, err)
		case size >= 0 && n != size:
			return fmt.Errorf("the download of %s ended after %d of %d bytes", redactURL(u), n, size)
		}
		return nil
	})
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// maxIndexBytes bounds a release index read into memory.
const maxIndexBytes = 64 << 20

// getJSON reads the JSON document at u into v.
func getJSON(ctx context.Context, s *stepRun, u string, o fetchOpts, v any) error {
	return fetch(ctx, s, u, o, func(r io.Reader, _ int64) error {
		return json.NewDecoder(io.LimitReader(r, maxIndexBytes)).Decode(v)
	})
}

// getText reads the text document at u.
func getText(ctx context.Context, s *stepRun, u string, o fetchOpts) (string, error) {
	var b []byte
	err := fetch(ctx, s, u, o, func(r io.Reader, _ int64) (err error) {
		b, err = io.ReadAll(io.LimitReader(r, maxIndexBytes))
		return err
	})
	return string(b), err
}

// checkHash fails when the hex digest of file under h is not want.
func checkHash(file string, h hash.Hash, want string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, strings.TrimSpace(want)) {
		return fmt.Errorf("the download's checksum is %s, not the published %s", got, strings.TrimSpace(want))
	}
	return nil
}

// unpack extracts the zip, tar, tar.gz or tar.bz2 archive at file into dir, overwriting.
func unpack(ctx context.Context, s *stepRun, file, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	n, err := extractInto(ctx, s, file, root, true)
	if err != nil {
		return fmt.Errorf("extract %s: %w", file, err)
	}
	s.log(fmt.Sprintf("Extracted %d files", n))
	return nil
}

// homeFolder is the one folder dir holds when an archive put everything in a top folder, else
// dir itself.
func homeFolder(dir string) string {
	ents, err := os.ReadDir(dir)
	if err == nil && len(ents) == 1 && ents[0].IsDir() {
		return filepath.Join(dir, ents[0].Name())
	}
	return dir
}
