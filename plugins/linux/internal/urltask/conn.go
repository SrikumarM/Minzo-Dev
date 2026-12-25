// SPDX-License-Identifier: Apache-2.0

// Package urltask is what LinuxGetUrl and LinuxUri share: the request inputs, and the owner, group and
// mode of a saved file.
package urltask

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// Conn is the shared request inputs, read and checked.
type Conn struct {
	URL        *url.URL        // the url input, without its user info
	Opts       httpget.Options // without credentials: ForURL adds them for each host
	user, pass string          // urlUsername and urlPassword, else the URL's own
	netrc      bool            // useNetrc
	Strip      []string        // unredirectedHeaders
	Timeout    time.Duration
}

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// Secret masks s in the step log.
func Secret(s string) {
	if s != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
	}
}

// secretHeader says whether a header's value may be a credential, so it is masked.
func secretHeader(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"auth", "cookie", "token", "key", "secret", "password"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// Control reports whether s holds a control character.
func Control(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// ReadConn reads the shared inputs; defTimeout is the timeout in seconds when the input is empty.
// Secrets are masked first, before any error could show them.
func ReadConn(defTimeout int) (*Conn, error) {
	c := &Conn{}
	c.pass = textfile.Input("urlPassword")
	Secret(c.pass)
	raw := task.Input("url")
	u, uerr := url.Parse(raw)
	if uerr == nil && u.User != nil {
		p, _ := u.User.Password()
		Secret(p)
	}
	headers := task.Input("headers")
	for _, line := range strings.Split(headers, "\n") {
		if name, value, ok := strings.Cut(line, ":"); ok && secretHeader(name) {
			Secret(strings.TrimSpace(value))
		}
	}

	if raw == "" {
		return nil, errors.New("the input url is required")
	}
	if uerr != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return nil, errors.New("the input url must be an http or https URL such as https://example.com/file, without spaces")
	}
	h, err := httpget.ParseHeaders(headers)
	if err != nil {
		return nil, fmt.Errorf("the input headers: %w", err)
	}
	c.Opts.Header = h
	c.user = task.Input("urlUsername")
	if Control(c.user) || strings.Contains(c.user, ":") {
		return nil, errors.New("the input urlUsername holds a control character or a colon")
	}
	if c.user == "" && u.User != nil {
		c.user = u.User.Username()
		c.pass, _ = u.User.Password()
	}
	u.User = nil
	c.URL = u
	if c.Opts.ForceBasic, _, err = task.Bool("forceBasicAuth"); err != nil {
		return nil, err
	}
	var useProxy, validate, decompress bool
	for _, b := range []struct {
		name string
		p    *bool
	}{{"useProxy", &useProxy}, {"validateCerts", &validate}, {"useNetrc", &c.netrc}, {"decompress", &decompress}} {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return nil, err
		}
		*b.p = v || !set // these default to true
	}
	c.Opts.NoProxy, c.Opts.Insecure = !useProxy, !validate
	for _, f := range []struct {
		name string
		p    *string
	}{{"clientCert", &c.Opts.CertFile}, {"clientKey", &c.Opts.KeyFile}, {"caPath", &c.Opts.CAFile}} {
		if *f.p, err = readableFile(f.name); err != nil {
			return nil, err
		}
	}
	if c.Opts.KeyFile != "" && c.Opts.CertFile == "" {
		return nil, errors.New("the input clientKey needs clientCert")
	}
	secs, err := task.Int("timeout", defTimeout)
	if err != nil {
		return nil, err
	}
	if secs < 1 || secs > 86400 {
		return nil, fmt.Errorf("the input timeout is %d, not 1 to 86400 seconds", secs)
	}
	c.Timeout = time.Duration(secs) * time.Second
	c.Opts.Timeout = c.Timeout
	if agent := task.Input("httpAgent"); agent != "" {
		if Control(agent) {
			return nil, errors.New("the input httpAgent holds a control character")
		}
		if h.Get("User-Agent") == "" {
			h.Set("User-Agent", agent)
		}
	}
	if !decompress && h.Get("Accept-Encoding") == "" {
		h.Set("Accept-Encoding", "identity") // any Accept-Encoding of ours stops Go's transparent gunzip
	}
	for _, n := range task.List("unredirectedHeaders") {
		if !headerName.MatchString(n) {
			return nil, fmt.Errorf("the input unredirectedHeaders has %q, which is not a header name", n)
		}
		c.Strip = append(c.Strip, n)
	}
	return c, nil
}

// readableFile reads an input naming a file that must exist; empty when the input is.
func readableFile(name string) (string, error) {
	p := task.Input(name)
	if p == "" {
		return "", nil
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("the input %s %q is not a file on this machine", name, p)
	}
	return p, nil
}

// AbsPath checks an input that must be an absolute path without .. parts.
func AbsPath(name, p string) error {
	if !filepath.IsAbs(p) || strings.Contains("/"+filepath.ToSlash(p)+"/", "/../") || Control(p) {
		return fmt.Errorf("the input %s %q must be an absolute path without .. parts", name, p)
	}
	return nil
}

// ForURL gives o the credentials for u: urlUsername and urlPassword (or the url's own) only for the url
// input's host, .netrc for any host; it also drops the credential headers for another host, as Go's own
// redirects do. A plain http URL counts as another host when the url input is https: each hop of Send is a
// new request, so httpget's own downgrade check never sees it.
func (c *Conn) ForURL(u *url.URL, o httpget.Options) httpget.Options {
	o.User, o.Password = "", ""
	if strings.EqualFold(u.Host, c.URL.Host) && (c.URL.Scheme != "https" || u.Scheme == "https") {
		o.User, o.Password = c.user, c.pass
	} else {
		o.Header = o.Header.Clone()
		o.Header.Del("Authorization")
		o.Header.Del("Cookie")
	}
	if o.User == "" && c.netrc {
		o.User, o.Password = netrcLogin(u.Hostname())
		Secret(o.Password)
	}
	return o
}

// Send makes the request to u. With unredirectedHeaders it follows the redirects itself, so those headers
// stay off every redirected request; else httpget follows them. The response is open, also with an error.
func (c *Conn) Send(u *url.URL, o httpget.Options) (*http.Response, error) {
	if len(c.Strip) == 0 {
		return httpget.Do(u.String(), c.ForURL(u, o))
	}
	policy, first := o.Redirects, o.Method
	if first == "" {
		first = http.MethodGet
	}
	o.Redirects = "none"
	for hop := 0; ; hop++ {
		resp, err := httpget.Do(u.String(), c.ForURL(u, o))
		if resp == nil {
			return nil, err
		}
		code, loc := resp.StatusCode, resp.Header.Get("Location")
		redirect := code == 301 || code == 302 || code == 303 || code == 307 || code == 308
		safe := first == http.MethodGet || first == http.MethodHead
		if loc == "" || !redirect || policy == "none" || policy != "all" && !safe {
			return resp, err
		}
		resp.Body.Close()
		if hop == 9 {
			return nil, fmt.Errorf("%s stopped after 10 redirects", c.URL.Redacted())
		}
		next, err := u.Parse(loc)
		if err != nil || next.Scheme != "http" && next.Scheme != "https" {
			return nil, fmt.Errorf("%s redirects to a Location that is not an http or https URL", u.Redacted())
		}
		next.User = nil
		if code <= 303 && o.Method != "" && o.Method != http.MethodGet && o.Method != http.MethodHead {
			o.Method, o.Body, o.BodyFormat = http.MethodGet, "", "" // as browsers and Go do
		}
		o.Header = o.Header.Clone()
		for _, h := range c.Strip {
			o.Header.Del(h)
		}
		u = next
	}
}

// netrcLogin is the login and password that ~/.netrc, or the file $NETRC names, gives host, else its default entry.
// shortcut: a macdef ends the reading, so entries after a macro are not seen; skip macro bodies if a user needs them.
func netrcLogin(host string) (user, pass string) {
	path := os.Getenv("NETRC")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", ""
		}
		path = filepath.Join(home, ".netrc")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	type entry struct {
		machine, login, password string
		def                      bool
	}
	var es []entry
	f := strings.Fields(string(data))
loop:
	for i := 0; i < len(f); i++ {
		switch f[i] {
		case "machine", "default":
			es = append(es, entry{def: f[i] == "default"})
			if f[i] == "machine" && i+1 < len(f) {
				i++
				es[len(es)-1].machine = f[i]
			}
		case "login", "password", "account":
			if i+1 >= len(f) || len(es) == 0 {
				continue
			}
			i++
			if f[i-1] == "login" {
				es[len(es)-1].login = f[i]
			} else if f[i-1] == "password" {
				es[len(es)-1].password = f[i]
			}
		case "macdef":
			break loop
		}
	}
	for _, def := range []bool{false, true} {
		for _, e := range es {
			if e.def == def && (def || strings.EqualFold(e.machine, host)) && e.login != "" {
				return e.login, e.password
			}
		}
	}
	return "", ""
}
