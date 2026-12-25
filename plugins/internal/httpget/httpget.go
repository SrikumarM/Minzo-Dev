// SPDX-License-Identifier: Apache-2.0

// Package httpget makes the HTTP requests of the URL and download tasks: method, headers, a raw, JSON or form
// body, a redirect policy, proxies, basic and digest auth, client certificates, a CA file, a timeout and the
// expected status codes. It never logs; its errors show URLs without their password.
package httpget

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Options says how to make a request. The zero value is a safe GET: certificates checked, redirects of GET
// and HEAD followed, the proxy taken from the environment, status 200 expected, no timeout.
type Options struct {
	Method string      // GET when empty
	Header http.Header // a Host header sets the request's host
	// Body is sent as BodyFormat says: "raw" (or empty) as it is, "json" checked to be JSON, "form-urlencoded"
	// a JSON object encoded as a form, or any other text sent as it is. json and form-urlencoded set the
	// Content-Type unless Header has one.
	Body       string
	BodyFormat string
	// Redirects is "all" (follow every redirect), "none" (return the redirect response) or "safe"
	// (the default: follow only when the request is a GET or HEAD).
	Redirects    string
	MaxRedirects int  // 10 when 0
	HTTPSOnly    bool // refuse a redirect to any URL that is not https, before it is sent
	// Private makes Download save the file as 0600, for a caller that sets its own mode after: a secret is
	// then never readable by others, not even for a moment.
	Private bool

	Proxy                    string // proxy URL; empty means the HTTP_PROXY, HTTPS_PROXY and NO_PROXY variables
	ProxyUser, ProxyPassword string // credentials for Proxy
	NoProxy                  bool   // connect directly, whatever Proxy and the environment say

	// User and Password answer a basic or digest challenge (a 401) of the URL's host. A user and password in
	// the URL are used when User is empty. ForceBasic sends basic auth with the first request instead.
	User, Password string
	ForceBasic     bool

	CertFile, KeyFile string // PEM client certificate and key; KeyFile empty means the key is in CertFile
	CAFile            string // PEM CA certificates trusted on top of the system ones
	Insecure          bool   // do not check the server certificate

	// Timeout limits connecting, the TLS handshake and the wait for the response headers; 0 means no limit.
	// shortcut: a body that stalls after the headers is not timed out, add an idle read timer if jobs hang there.
	Timeout time.Duration
	Status  []int // expected status codes; 200 when empty
}

// StatusError is the error of Do when the response has a status that Options.Status does not list.
type StatusError struct {
	Method, URL string // URL without its password
	Code        int
	Status      string
	Want        []int
}

func (e *StatusError) Error() string {
	want := make([]string, len(e.Want))
	for i, c := range e.Want {
		want[i] = strconv.Itoa(c)
	}
	return fmt.Sprintf("%s %s returned %s, not %s", e.Method, e.URL, e.Status, strings.Join(want, " or "))
}

// Do sends the request and returns the response; the caller closes its body. When the status is not one
// of o.Status, Do returns the open response too, with a *StatusError, so the caller can still read it.
func Do(rawURL string, o Options) (*http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("the URL %q is not valid: %w", redactRaw(rawURL), errors.Unwrap(err))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("the URL %s is not http or https", u.Redacted())
	}
	user, pass := o.User, o.Password
	if u.User != nil {
		if user == "" {
			user = u.User.Username()
			pass, _ = u.User.Password()
		}
		// Go would send URL credentials as basic auth with every request, also before a digest challenge.
		u.User = nil
	}
	body, ctype, err := encodeBody(o.BodyFormat, o.Body)
	if err != nil {
		return nil, err
	}
	method := o.Method
	if method == "" {
		method = http.MethodGet
	}
	var rd *bytes.Reader // a *bytes.Reader sets GetBody, so 307, 308 and an auth retry can send the body again
	if body != nil {
		rd = bytes.NewReader(body)
	}
	var req *http.Request
	if rd != nil {
		req, err = http.NewRequest(method, u.String(), rd)
	} else {
		req, err = http.NewRequest(method, u.String(), nil)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, u.Redacted(), err)
	}
	for k, v := range o.Header {
		req.Header[http.CanonicalHeaderKey(k)] = slices.Clone(v)
	}
	if h := req.Header.Get("Host"); h != "" {
		req.Host = h
		req.Header.Del("Host")
	}
	if ctype != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", ctype)
	}
	c, err := client(o, u.Scheme, u.Host, user, pass)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		// The client's url.Error already shows the URL without its password.
		return nil, err
	}
	want := o.Status
	if len(want) == 0 {
		want = []int{http.StatusOK}
	}
	if !slices.Contains(want, resp.StatusCode) {
		return resp, &StatusError{Method: method, URL: u.Redacted(), Code: resp.StatusCode, Status: resp.Status, Want: want}
	}
	return resp, nil
}

// redactRaw hides the password of a URL that does not parse.
func redactRaw(s string) string {
	if i := strings.Index(s, "://"); i >= 0 {
		if j := strings.LastIndex(s, "@"); j > i {
			return s[:i+3] + "xxxxx" + s[j:]
		}
	}
	return s
}

func client(o Options, scheme, host, user, pass string) (*http.Client, error) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	switch {
	case o.NoProxy:
		t.Proxy = nil
	case o.Proxy != "":
		p, err := url.Parse(o.Proxy)
		if err != nil || p.Host == "" {
			return nil, fmt.Errorf("the proxy %q is not a URL", redactRaw(o.Proxy))
		}
		if o.ProxyUser != "" {
			p.User = url.UserPassword(o.ProxyUser, o.ProxyPassword)
		}
		t.Proxy = http.ProxyURL(p)
	default:
		// shortcut: the Windows system (Internet Options) proxy is not read, only the variables; read it if users ask.
		t.Proxy = http.ProxyFromEnvironment
	}
	tc := &tls.Config{InsecureSkipVerify: o.Insecure}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read the CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("the CA file %s holds no PEM certificate", o.CAFile)
		}
		tc.RootCAs = pool
	}
	if o.CertFile != "" {
		key := o.KeyFile
		if key == "" {
			key = o.CertFile
		}
		// shortcut: a key encrypted with a password is not read, decrypt it first; add it if a task needs it.
		cert, err := tls.LoadX509KeyPair(o.CertFile, key)
		if err != nil {
			return nil, fmt.Errorf("load the client certificate: %w", err)
		}
		tc.Certificates = []tls.Certificate{cert}
	} else if o.KeyFile != "" {
		return nil, errors.New("a client key needs a client certificate")
	}
	t.TLSClientConfig = tc
	if o.Timeout > 0 {
		t.DialContext = (&net.Dialer{Timeout: o.Timeout, KeepAlive: 30 * time.Second}).DialContext
		t.TLSHandshakeTimeout = o.Timeout
		t.ResponseHeaderTimeout = o.Timeout
	}
	max := o.MaxRedirects
	if max <= 0 {
		max = 10
	}
	mode := o.Redirects
	if mode == "" {
		mode = "safe"
	}
	if mode != "all" && mode != "none" && mode != "safe" {
		return nil, fmt.Errorf("the redirect policy %q is not all, none or safe", o.Redirects)
	}
	c := &http.Client{Transport: t, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// via[0] is the first request: Go has already turned a redirected POST into a GET.
		if mode == "none" || mode == "safe" && via[0].Method != http.MethodGet && via[0].Method != http.MethodHead {
			return http.ErrUseLastResponse
		}
		if len(via) >= max {
			return fmt.Errorf("stopped after %d redirects", max)
		}
		if o.HTTPSOnly && req.URL.Scheme != "https" {
			return fmt.Errorf("refusing the redirect to %s: only https is allowed", req.URL.Redacted())
		}
		// Go keeps headers such as Authorization on a same-host redirect, also from https to plain http.
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			for _, k := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
				req.Header.Del(k)
			}
		}
		return nil
	}}
	if user != "" {
		c.Transport = &authTransport{base: t, scheme: scheme, host: strings.ToLower(host), user: user, pass: pass, force: o.ForceBasic}
	}
	return c, nil
}

// authTransport adds the credentials, only for requests to the URL's own host.
type authTransport struct {
	base                     http.RoundTripper
	scheme, host, user, pass string
	force                    bool
}

func (a *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Credentials go only to the URL's own host, and never over plain http when the URL was https.
	if strings.ToLower(req.URL.Host) != a.host || a.scheme == "https" && req.URL.Scheme != "https" {
		return a.base.RoundTrip(req)
	}
	if a.force {
		r := req.Clone(req.Context())
		r.SetBasicAuth(a.user, a.pass)
		return a.base.RoundTrip(r)
	}
	resp, err := a.base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	ch := pickChallenge(resp.Header.Values("Www-Authenticate"))
	if ch == nil || req.Body != nil && req.GetBody == nil {
		return resp, nil
	}
	r := req.Clone(req.Context())
	var body []byte
	if req.GetBody != nil {
		rc, err := req.GetBody()
		if err != nil {
			return resp, nil
		}
		var buf bytes.Buffer
		_, err = buf.ReadFrom(rc)
		rc.Close()
		if err != nil {
			return resp, nil
		}
		body = buf.Bytes()
		r.Body = readCloser{bytes.NewReader(body)}
	}
	if ch.scheme == "basic" {
		r.SetBasicAuth(a.user, a.pass)
	} else {
		h, err := ch.authorization(a.user, a.pass, req.Method, req.URL.RequestURI(), body, newCnonce())
		if err != nil {
			return resp, nil
		}
		r.Header.Set("Authorization", h)
	}
	resp.Body.Close()
	return a.base.RoundTrip(r)
}

type readCloser struct{ *bytes.Reader }

func (readCloser) Close() error { return nil }

// encodeBody gives the bytes to send and the Content-Type they need ("" for none).
func encodeBody(format, text string) ([]byte, string, error) {
	switch strings.ToLower(format) {
	case "", "raw":
		if text == "" {
			return nil, "", nil
		}
		return []byte(text), "", nil
	case "json":
		if !json.Valid([]byte(text)) {
			return nil, "", errors.New("the body is not valid JSON")
		}
		return []byte(text), "application/json", nil
	case "form-urlencoded":
		v, err := formValues(text)
		if err != nil {
			return nil, "", err
		}
		return []byte(v), "application/x-www-form-urlencoded", nil
	}
	return nil, "", fmt.Errorf("the body format %q is not raw, json or form-urlencoded", format)
}

// formValues encodes a JSON object of strings, numbers, booleans, nulls or lists of them as a form; any
// text that is not a JSON object is taken as already encoded.
// shortcut: no multipart form bodies, add form-multipart when a task needs file uploads.
func formValues(text string) (string, error) {
	if !strings.HasPrefix(strings.TrimSpace(text), "{") {
		return text, nil
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return "", fmt.Errorf("the form body is not a JSON object: %w", err)
	}
	if d.More() {
		return "", errors.New("the form body has text after the JSON object")
	}
	form := url.Values{}
	for k, v := range m {
		items, ok := v.([]any)
		if !ok {
			items = []any{v}
		}
		for _, it := range items {
			switch x := it.(type) {
			case string:
				form.Add(k, x)
			case json.Number:
				form.Add(k, x.String())
			case bool:
				form.Add(k, strconv.FormatBool(x))
			case nil:
				form.Add(k, "")
			default:
				return "", fmt.Errorf("the form field %q holds an object or a list of lists", k)
			}
		}
	}
	return form.Encode(), nil
}

// ParseHeaders reads headers written one per line as "Name: value". Empty lines are skipped.
func ParseHeaders(text string) (http.Header, error) {
	h := http.Header{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !validName(name) {
			// Not the line itself: without its colon a secret value cannot be told apart from the name.
			return nil, fmt.Errorf("the header line %d is not Name: value", i+1)
		}
		value = strings.TrimSpace(value)
		if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
			return nil, fmt.Errorf("the header %s holds a control character", name)
		}
		h.Add(name, value)
	}
	return h, nil
}

// validName says whether s is an HTTP token (RFC 9110 section 5.6.2).
func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// sensitive are the headers Redact hides.
var sensitive = []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie"}

// Redact gives a copy of h for a log or an output, with the values of the credential and cookie headers hidden.
func Redact(h http.Header) http.Header {
	out := h.Clone()
	for k, v := range out {
		for _, s := range sensitive {
			if strings.EqualFold(k, s) {
				for i := range v {
					v[i] = "********"
				}
			}
		}
	}
	return out
}
