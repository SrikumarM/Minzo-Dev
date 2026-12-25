// SPDX-License-Identifier: Apache-2.0

// Package web reads the request inputs the Windows URL tasks share: WinGetUrl, WinUri and WinPackage.
package web

import (
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
)

// methodName is an HTTP method as these tasks accept it: letters and dashes, such as GET or VERSION-CONTROL.
var methodName = regexp.MustCompile(`^[A-Za-z][A-Za-z-]{0,31}$`)

// SafeMethod says whether a request with method only reads, so checkOnly may send it.
func SafeMethod(m string) bool {
	return m == "GET" || m == "HEAD" || m == "OPTIONS" || m == "TRACE"
}

// Method reads the method input: upper case, GET when empty.
func Method(input string) (string, error) {
	m := task.Input(input)
	if m == "" {
		return "GET", nil
	}
	if !methodName.MatchString(m) {
		return "", fmt.Errorf("the input %s is %q; give an HTTP method such as GET or POST", input, m)
	}
	return strings.ToUpper(m), nil
}

// secret masks s in the step log from now on.
func secret(s string) {
	if s != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
	}
}

// URL reads input as an http or https URL with a host. A password in it is masked first, and errors show
// the URL without it.
func URL(input string, required bool) (*url.URL, error) {
	v := task.Input(input)
	if v == "" {
		if required {
			return nil, fmt.Errorf("the input %s is required", input)
		}
		return nil, nil
	}
	u, err := url.Parse(v)
	if err != nil {
		// Not shown: it may hold a password that cannot be told apart from the rest.
		return nil, fmt.Errorf("the input %s is not a valid URL", input)
	}
	if p, ok := u.User.Password(); ok {
		secret(p)
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return nil, fmt.Errorf("the input %s is %q; give an http:// or https:// URL with a host", input, u.Redacted())
	}
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f || r == ' ' }) {
		return nil, fmt.Errorf("the input %s holds a space or a control character; encode it as %%20 or leave it out", input)
	}
	return u, nil
}

// Options reads the inputs the tasks share into request options. Passwords are masked first.
func Options() (httpget.Options, error) {
	var o httpget.Options
	// Read without trimming: a password may start or end with a space.
	o.Password, o.ProxyPassword = textfile.Input("urlPassword"), textfile.Input("proxyPassword")
	secret(o.Password)
	secret(o.ProxyPassword)

	o.User = task.Input("urlUsername")
	if err := check.Line("urlUsername", o.User); err != nil {
		return o, err
	}
	if strings.Contains(o.User, ":") {
		return o, fmt.Errorf("the input urlUsername is %q; basic auth cannot send a user name with a colon", o.User)
	}
	if o.User == "" && o.Password != "" {
		return o, fmt.Errorf("the input urlPassword needs the input urlUsername")
	}
	force, _, err := task.Bool("forceBasicAuth")
	if err != nil {
		return o, err
	}
	if force && o.User == "" {
		return o, fmt.Errorf("the input forceBasicAuth needs the input urlUsername")
	}
	o.ForceBasic = force

	if o.Header, err = httpget.ParseHeaders(task.Input("headers")); err != nil {
		return o, fmt.Errorf("the input headers: %w", err)
	}
	if agent := task.Input("httpAgent"); agent != "" {
		if err := check.Line("httpAgent", agent); err != nil {
			return o, err
		}
		if o.Header.Get("User-Agent") != "" {
			return o, fmt.Errorf("the input httpAgent and a User-Agent line in the input headers both set the agent; keep one")
		}
		o.Header.Set("User-Agent", agent)
	}

	timeout, err := task.Int("urlTimeout", 30)
	if err != nil {
		return o, err
	}
	if timeout < 0 || timeout > math.MaxInt32 {
		return o, fmt.Errorf("the input urlTimeout is %d, not between 0 and %d seconds", timeout, math.MaxInt32)
	}
	o.Timeout = time.Duration(timeout) * time.Second

	if o.Redirects, err = task.Choice("followRedirects", "all", "none", "safe"); err != nil {
		return o, err
	}
	if o.MaxRedirects, err = task.Int("maximumRedirection", 50); err != nil {
		return o, err
	}
	if o.MaxRedirects < 0 || o.MaxRedirects > 1000 {
		return o, fmt.Errorf("the input maximumRedirection is %d, not between 0 and 1000", o.MaxRedirects)
	}
	if o.MaxRedirects == 0 {
		o.Redirects = "none" // httpget reads 0 as its default of 10
	}

	useProxy, set, err := task.Bool("useProxy")
	if err != nil {
		return o, err
	}
	o.NoProxy = set && !useProxy
	if p := task.Input("proxyUrl"); p != "" {
		u, err := url.Parse(p)
		if err != nil {
			return o, fmt.Errorf("the input proxyUrl is not a valid URL")
		}
		if pw, ok := u.User.Password(); ok {
			secret(pw)
		}
		switch {
		case u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h" || u.Host == "" ||
			strings.ContainsFunc(p, func(r rune) bool { return r <= ' ' || r == 0x7f }):
			return o, fmt.Errorf("the input proxyUrl is %q; give it as http://host:port (or https, socks5)", u.Redacted())
		case o.NoProxy:
			return o, fmt.Errorf("the input proxyUrl is set but the input useProxy is false; keep one")
		}
		o.Proxy = u.String()
	}
	o.ProxyUser = task.Input("proxyUsername")
	if err := check.Line("proxyUsername", o.ProxyUser); err != nil {
		return o, err
	}
	switch {
	case o.ProxyUser != "" && o.Proxy == "":
		// httpget sends proxy credentials only to a proxy given here, not one from the environment.
		return o, fmt.Errorf("the input proxyUsername needs the input proxyUrl")
	case o.ProxyPassword != "" && o.ProxyUser == "":
		return o, fmt.Errorf("the input proxyPassword needs the input proxyUsername")
	}

	validate, set, err := task.Bool("validateCerts")
	if err != nil {
		return o, err
	}
	o.Insecure = set && !validate

	if c := task.Input("clientCert"); c != "" {
		ext := strings.ToLower(filepath.Ext(c))
		if strings.HasPrefix(strings.ToLower(c), "cert:") || ext == ".pfx" || ext == ".p12" {
			return o, fmt.Errorf("the input clientCert is %q; certificate store paths and PFX files are not read, give a PEM file holding the certificate and its unencrypted key", c)
		}
		if err := check.Path("clientCert", c); err != nil {
			return o, err
		}
		o.CertFile = c
	}
	return o, nil
}
