// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/urltask"
)

// maxBody is the most response bytes read for content or dest; a bigger file is for LinuxGetUrl.
const maxBody = 64 << 20

// maxContent is the most bytes of the content output, counted after escaping, as a job's outputs are capped.
const maxContent = 16 << 10

// minSecretCookie is the shortest cookie value masked as a secret; shorter ones are no session tokens.
const minSecretCookie = 8

// maxHeader is the most bytes of the url, location and cookies outputs, which the server sets.
const maxHeader = 4 << 10

var method = regexp.MustCompile(`^[A-Z][A-Z-]{0,31}$`)

// call is what to do with the response.
type call struct {
	returnContent bool
	dest          string
	a             urltask.Attrs
}

func run(r *task.Run) error {
	c, err := urltask.ReadConn(30)
	if err != nil {
		return err
	}
	m := strings.ToUpper(task.Input("method"))
	if m == "" {
		m = http.MethodGet
	}
	if !method.MatchString(m) {
		return fmt.Errorf("the input method %q is not an HTTP method such as GET or POST", task.Input("method"))
	}
	format, err := task.Choice("bodyFormat", "raw", "json", "form-urlencoded")
	if err != nil {
		return err
	}
	body := textfile.Input("body")
	if strings.TrimSpace(body) == "" {
		body = ""
	}
	src := task.Input("src")
	remoteSrc, _, err := task.Bool("remoteSrc")
	if err != nil {
		return err
	}
	switch {
	case src != "" && body != "":
		return errors.New("give the input body or src, not both")
	case remoteSrc && src == "":
		return errors.New("the input remoteSrc needs src")
	case src != "" && remoteSrc:
		if err := urltask.AbsPath("src", src); err != nil {
			return err
		}
	case src != "" && (strings.Contains("/"+filepath.ToSlash(src)+"/", "/../") || urltask.Control(src)):
		return fmt.Errorf("the input src %q must be a path without .. parts", src)
	}
	if src != "" {
		if fi, err := os.Stat(src); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("the input src %q is not a file on this machine", src)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("read the input src: %w", err)
		}
		body = string(data)
	}
	// httpget checks the body only when it sends it, which a check-only run does not.
	if (format == "json" || format == "form-urlencoded" && strings.HasPrefix(strings.TrimSpace(body), "{")) && !json.Valid([]byte(body)) {
		return fmt.Errorf("the input body is not valid JSON, as bodyFormat %s needs", format)
	}
	var status []int
	for _, s := range task.List("statusCode") {
		n, err := strconv.Atoi(s)
		if err != nil || n < 100 || n > 599 {
			return fmt.Errorf("the input statusCode has %q, not a status code from 100 to 599", s)
		}
		status = append(status, n)
	}
	policy, err := task.Choice("followRedirects", "all", "none", "safe", "urllib2")
	if err != nil {
		return err
	}
	if policy == "urllib2" || policy == "" {
		policy = "safe"
	}
	var k call
	if k.returnContent, _, err = task.Bool("returnContent"); err != nil {
		return err
	}
	if k.dest = task.Input("dest"); k.dest != "" {
		if err := urltask.AbsPath("dest", k.dest); err != nil {
			return err
		}
	}
	if k.a, err = urltask.ReadAttrs(); err != nil {
		return err
	}
	if k.a.Set() && k.dest == "" {
		return errors.New("the inputs owner, group and mode are for the dest file: set dest too")
	}
	var gates cmdrun.Cmd
	for _, g := range []struct {
		name string
		p    *string
	}{{"creates", &gates.Creates}, {"removes", &gates.Removes}} {
		v := task.Input(g.name)
		if _, err := filepath.Match(v, ""); err != nil || urltask.Control(v) {
			return fmt.Errorf("the input %s %q is not a valid path pattern", g.name, v)
		}
		*g.p = v
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	sock := task.Input("unixSocket")
	if sock != "" {
		if err := urltask.AbsPath("unixSocket", sock); err != nil {
			return err
		}
		if fi, err := os.Stat(sock); err != nil || fi.Mode()&fs.ModeSocket == 0 {
			return fmt.Errorf("the input unixSocket %q is not a socket on this machine", sock)
		}
	}

	if skip, err := cmdrun.Skip(gates); err != nil || skip {
		return err
	}
	o := c.Opts
	o.Method, o.Body, o.BodyFormat, o.Redirects, o.Status = m, body, format, policy, status
	if force && o.Header.Get("Cache-Control") == "" {
		o.Header.Set("Cache-Control", "no-cache")
	}
	if sock != "" {
		useUnixSocket(sock, c.Timeout)
		o.NoProxy, o.Timeout = true, 0
	}
	if m == http.MethodGet {
		return k.do(r, c, o)
	}
	return r.Change("send "+m+" "+c.URL.Redacted(), func() error { return k.do(r, c, o) })
}

// do sends the request, sets the outputs, and saves the response at dest.
func (k call) do(r *task.Run, c *urltask.Conn, o httpget.Options) error {
	start := time.Now()
	resp, err := c.Send(c.URL, o)
	if resp == nil {
		return err
	}
	defer resp.Body.Close()
	var data []byte
	if k.returnContent || k.dest != "" {
		var rerr error
		if data, rerr = io.ReadAll(io.LimitReader(resp.Body, maxBody+1)); rerr != nil {
			return fmt.Errorf("read the response of %s: %w", c.URL.Redacted(), rerr)
		}
		if len(data) > maxBody {
			return fmt.Errorf("the response of %s is over %d MiB; use LinuxGetUrl to save big files", c.URL.Redacted(), maxBody>>20)
		}
	}
	final := resp.Request.URL
	task.SetOutput("status", strconv.Itoa(resp.StatusCode))
	task.SetOutput("url", capped("url", final.Redacted()))
	task.SetOutput("location", capped("location", resp.Header.Get("Location")))
	task.SetOutput("redirected", strconv.FormatBool(final.String() != c.URL.String()))
	task.SetOutput("elapsed", strconv.Itoa(int(time.Since(start).Seconds())))
	cookies := map[string]string{}
	for _, ck := range resp.Cookies() {
		// The log masker has no minimum length: masking a short value such as lang=en would hide every "en".
		if len(ck.Value) >= minSecretCookie {
			urltask.Secret(ck.Value)
		}
		cookies[ck.Name] = ck.Value
	}
	cj, _ := json.Marshal(cookies)
	task.SetOutput("cookies", capped("cookies", string(cj)))
	if k.returnContent {
		content, cut := clip(string(data), maxContent)
		if cut {
			task.Log("The content output holds the first %d of %d bytes of the response", len(content), len(data))
		}
		task.SetOutput("content", content)
		if strings.Contains(resp.Header.Get("Content-Type"), "json") && json.Valid(data) {
			if err := infoout.Write("uri", json.RawMessage(data), nil); err != nil {
				return err
			}
		}
	}
	if err != nil { // a status that statusCode does not list: the outputs above tell which
		return err
	}
	if k.dest == "" {
		return nil
	}
	return k.save(r, data, final)
}

// save writes data at dest, or in it with the URL's file name when dest is a folder, when it differs.
func (k call) save(r *task.Run, data []byte, u *url.URL) error {
	file := k.dest
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	if fi, err := os.Stat(file); err == nil && fi.IsDir() {
		name, err := httpget.FileName("", u)
		if err != nil {
			return err
		}
		file = filepath.Join(file, name)
	}
	same := false
	if fi, err := os.Stat(file); err == nil && fi.Size() == int64(len(data)) {
		old, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		same = bytes.Equal(old, data)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !same {
		if err := r.Change("save the response as "+file, func() error { return textfile.Write(file, data) }); errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("needs root: run the agent as root to write %s: %w", file, err)
		} else if err != nil {
			return err
		}
	}
	return k.a.Apply(r, file)
}

// capped is v, or "" with a log line when its escaped form is over maxHeader bytes: a server's headers can
// reach 1 MiB, past one logging command line and the job's output cap.
func capped(name, v string) string {
	if n := len(task.Escape(v)); n > maxHeader {
		task.Log("The %s output is left empty: it would be %d bytes, over %d", name, n, maxHeader)
		return ""
	}
	return v
}

// clip cuts s at a rune so that its escaped form fits n bytes, and says whether it cut.
func clip(s string, n int) (string, bool) {
	size := 0
	for i, r := range s {
		if size += len(task.Escape(string(r))); size > n {
			return s[:i], true
		}
	}
	return s, false
}

// useUnixSocket sends every request to the unix socket path.
// shortcut: httpget has no dialer option, so this goes through http.DefaultTransport, which httpget clones with
// its dialer and timeouts when Options.Timeout is 0; add a Dial option to httpget if another task needs one.
func useUnixSocket(path string, timeout time.Duration) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: timeout}
	t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "unix", path) }
	t.TLSHandshakeTimeout, t.ResponseHeaderTimeout = timeout, timeout
	http.DefaultTransport = t
}
