// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// envProxyHits counts the requests the proxy named in HTTP_PROXY answered.
var envProxyHits int

func TestMain(m *testing.M) {
	// ProxyFromEnvironment reads the variables once per process, so they are set before any test runs.
	// Requests to 127.0.0.1 never use it, so only TestEnvProxy goes through it.
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envProxyHits++
		io.WriteString(w, "via env proxy "+r.URL.Host)
	}))
	os.Setenv("HTTP_PROXY", p.URL)
	os.Unsetenv("http_proxy")
	os.Unsetenv("NO_PROXY")
	os.Unsetenv("no_proxy")
	code := m.Run()
	p.Close()
	os.Exit(code)
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// echo answers with the method, the path, the headers that matter and the body.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" host="+r.Host+" ct="+r.Header.Get("Content-Type")+
		" x="+r.Header.Get("X-Test")+" body="+string(b))
})

func TestMethodHeadersBody(t *testing.T) {
	srv := httptest.NewServer(echo)
	defer srv.Close()
	for _, c := range []struct {
		name string
		o    Options
		want string
		err  string
	}{
		{"get", Options{}, "GET / host=" + srv.Listener.Addr().String() + " ct= x= body=", ""},
		{"raw", Options{Method: "PUT", Body: "a b"}, "PUT / host=" + srv.Listener.Addr().String() + " ct= x= body=a b", ""},
		{"json", Options{Method: "POST", Body: `{"a":1}`, BodyFormat: "json"}, `ct=application/json x= body={"a":1}`, ""},
		{"json own type", Options{Method: "POST", Body: `[1]`, BodyFormat: "JSON", Header: http.Header{"content-type": {"text/x"}}}, `ct=text/x x= body=[1]`, ""},
		{"bad json", Options{Method: "POST", Body: `{a}`, BodyFormat: "json"}, "", "not valid JSON"},
		{"form object", Options{Method: "POST", Body: `{"b":["x y","z"],"a":1.5,"c":true,"d":null}`, BodyFormat: "form-urlencoded"},
			"ct=application/x-www-form-urlencoded x= body=a=1.5&b=x+y&b=z&c=true&d=", ""},
		{"form text", Options{Method: "POST", Body: "a=1&b=2", BodyFormat: "form-urlencoded"}, "body=a=1&b=2", ""},
		{"form nested", Options{Method: "POST", Body: `{"a":{"b":1}}`, BodyFormat: "form-urlencoded"}, "", "holds an object"},
		{"form bad", Options{Method: "POST", Body: `{"a":`, BodyFormat: "form-urlencoded"}, "", "not a JSON object"},
		{"form trailing", Options{Method: "POST", Body: `{"a":1} x`, BodyFormat: "form-urlencoded"}, "", "text after"},
		{"bad format", Options{Body: "x", BodyFormat: "xml"}, "", "not raw, json or form-urlencoded"},
		{"header and host", Options{Header: http.Header{"X-Test": {"1"}, "Host": {"example.org"}}}, "GET / host=example.org ct= x=1", ""},
		{"bad redirects", Options{Redirects: "some"}, "", "not all, none or safe"},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, err := Do(srv.URL+"/", c.o)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := body(t, resp); !strings.Contains(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestBadURL(t *testing.T) {
	for _, u := range []string{"ftp://x/", "://x", "http://u:s3cret@[::1/"} {
		_, err := Do(u, Options{})
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("Do(%q) err = %v", u, err)
		}
	}
}

func TestStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, "missing")
	}))
	defer srv.Close()
	resp, err := Do(srv.URL+"/x", Options{})
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 404 || resp == nil {
		t.Fatalf("err = %v", err)
	}
	if got := body(t, resp); got != "missing" {
		t.Errorf("body = %q", got)
	}
	if !strings.Contains(err.Error(), "returned 404 Not Found, not 200") {
		t.Errorf("err = %v", err)
	}
	resp, err = Do(srv.URL, Options{Status: []int{200, 404}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/302", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/end", http.StatusFound) })
	mux.HandleFunc("/307", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/end", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.Handle("/end", echo)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, c := range []struct {
		mode, method, path string
		status             int
		body               string
	}{
		{"", "GET", "/302", 200, "GET /end"},
		{"safe", "HEAD", "/302", 200, ""},
		{"safe", "POST", "/302", 302, ""},
		{"safe", "POST", "/307", 307, ""},
		{"none", "GET", "/302", 302, ""},
		{"all", "POST", "/302", 200, "GET /end"},
		{"all", "POST", "/307", 200, "POST /end host=" + srv.Listener.Addr().String() + " ct= x= body=data"},
	} {
		resp, err := Do(srv.URL+c.path, Options{Method: c.method, Redirects: c.mode, Body: "data", Status: []int{c.status}})
		if err != nil {
			t.Errorf("%+v: %v", c, err)
			continue
		}
		if got := body(t, resp); !strings.HasPrefix(got, c.body) {
			t.Errorf("%+v: body %q", c, got)
		}
	}
	_, err := Do(srv.URL+"/loop", Options{MaxRedirects: 3})
	if err == nil || !strings.Contains(err.Error(), "stopped after 3 redirects") {
		t.Errorf("loop err = %v", err)
	}
}

func TestProxy(t *testing.T) {
	var gotAuth string
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Proxy-Authorization")
		io.WriteString(w, "via proxy "+r.URL.Host)
	}))
	defer p.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "direct") }))
	defer direct.Close()

	resp, err := Do("http://example.invalid/x", Options{Proxy: p.URL, ProxyUser: "pu", ProxyPassword: "pp"})
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); got != "via proxy example.invalid" || gotAuth != "Basic cHU6cHA=" {
		t.Errorf("got %q, auth %q", got, gotAuth)
	}
	// NoProxy wins over Proxy. The direct server stands in for the target: a proxy would answer "via proxy".
	resp, err = Do(direct.URL, Options{Proxy: p.URL, NoProxy: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); got != "direct" {
		t.Errorf("NoProxy got %q", got)
	}
	if _, err := Do(direct.URL, Options{Proxy: "::"}); err == nil {
		t.Error("a bad proxy URL is taken")
	}
}

// shortcut: HTTPS through a proxy (CONNECT) is not tested, only plain HTTP.
func TestEnvProxy(t *testing.T) {
	envProxyHits = 0
	resp, err := Do("http://example.invalid/", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); got != "via env proxy example.invalid" || envProxyHits != 1 {
		t.Errorf("got %q, hits %d", got, envProxyHits)
	}
	if _, err := Do("http://example.invalid/", Options{NoProxy: true, Timeout: 2 * time.Second}); err == nil {
		t.Error("NoProxy still used the environment's proxy")
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	start := time.Now()
	_, err := Do(srv.URL, Options{Timeout: 200 * time.Millisecond})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

// pemFile writes PEM blocks to a file in dir.
func pemFile(t *testing.T, dir, name, typ string, der ...[]byte) string {
	t.Helper()
	var b []byte
	for _, d := range der {
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: d})...)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTLS(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewTLSServer(echo)
	defer srv.Close()
	ca := pemFile(t, dir, "ca.pem", "CERTIFICATE", srv.Certificate().Raw)
	empty := filepath.Join(dir, "empty.pem")
	os.WriteFile(empty, []byte("no pem here"), 0o600)

	// A client certificate the second server requires.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "client"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	kder, _ := x509.MarshalPKCS8PrivateKey(key)
	certFile := pemFile(t, dir, "client.pem", "CERTIFICATE", der)
	keyFile := pemFile(t, dir, "client.key", "PRIVATE KEY", kder)
	both := filepath.Join(dir, "both.pem")
	c1, _ := os.ReadFile(certFile)
	k1, _ := os.ReadFile(keyFile)
	os.WriteFile(both, append(c1, k1...), 0o600)

	mtls := httptest.NewUnstartedServer(echo)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	mtls.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	mtls.StartTLS()
	defer mtls.Close()
	mca := pemFile(t, dir, "mca.pem", "CERTIFICATE", mtls.Certificate().Raw)

	for _, c := range []struct {
		name string
		url  string
		o    Options
		err  string
	}{
		{"unknown authority", srv.URL, Options{}, "certificate"},
		{"ca file", srv.URL, Options{CAFile: ca}, ""},
		{"insecure", srv.URL, Options{Insecure: true}, ""},
		{"ca file without pem", srv.URL, Options{CAFile: empty}, "holds no PEM"},
		{"missing ca file", srv.URL, Options{CAFile: filepath.Join(dir, "nope")}, "read the CA file"},
		{"no client cert", mtls.URL, Options{CAFile: mca}, "certificate"},
		{"client cert", mtls.URL, Options{CAFile: mca, CertFile: certFile, KeyFile: keyFile}, ""},
		{"client cert and key in one file", mtls.URL, Options{CAFile: mca, CertFile: both}, ""},
		{"key without cert", mtls.URL, Options{CAFile: mca, KeyFile: keyFile}, "needs a client certificate"},
		{"bad cert", mtls.URL, Options{CAFile: mca, CertFile: empty}, "load the client certificate"},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, err := Do(c.url, c.o)
			if c.err == "" {
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("err = %v, want %q", err, c.err)
			}
		})
	}
}

func TestParseHeaders(t *testing.T) {
	h, err := ParseHeaders("Accept: a, b\r\n\nx-one:1\nX-One: 2 \nEmpty:")
	if err != nil {
		t.Fatal(err)
	}
	if h.Get("Accept") != "a, b" || len(h.Values("X-One")) != 2 || h.Values("X-One")[1] != "2" || len(h.Values("Empty")) != 1 {
		t.Errorf("h = %v", h)
	}
	for _, bad := range []string{"no colon", ": v", "bad name: v", "X: a\x00b", "Authorization Bearer s3cret", "X-Api-Key s3cret", "Cookie session=s3cret"} {
		_, err := ParseHeaders(bad)
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("ParseHeaders(%q) err = %v", bad, err)
		}
	}
}

func FuzzParseHeaders(f *testing.F) {
	for _, s := range []string{"A: b", "a:b\nc: d", ": x", "x\x00: y", "A: \x7f"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		h, err := ParseHeaders(s)
		if err != nil {
			return
		}
		for k, vs := range h {
			if !validName(k) {
				t.Errorf("name %q", k)
			}
			for _, v := range vs {
				if strings.ContainsAny(v, "\r\n\x00") {
					t.Errorf("value %q", v)
				}
			}
		}
	})
}

func TestRedact(t *testing.T) {
	h := http.Header{"Authorization": {"Basic x"}, "proxy-authorization": {"y"}, "X-A": {"keep"}}
	r := Redact(h)
	if r.Get("Authorization") != "********" || r["proxy-authorization"][0] != "********" || r.Get("X-A") != "keep" {
		t.Errorf("Redact = %v", r)
	}
	if h.Get("Authorization") != "Basic x" {
		t.Error("Redact changed its input")
	}
}

func FuzzFormValues(f *testing.F) {
	for _, s := range []string{`{"a":1}`, `{"a":[1,"x",null,true]}`, `{"a":{}}`, "a=b", `{`, ` {"a":"b"} `} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		formValues(s)
	})
}

// A redirect from https to plain http never carries credentials, and HTTPSOnly refuses it before it is sent.
func TestDowngradeRedirect(t *testing.T) {
	var got []string
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization")+"|"+r.Header.Get("Cookie"))
		io.WriteString(w, "plain")
	}))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	ca := pemFile(t, t.TempDir(), "ca.pem", "CERTIFICATE", srv.Certificate().Raw)
	h := http.Header{"Authorization": {"Bearer mzT0ken"}, "Cookie": {"s=1"}}
	for _, o := range []Options{
		{CAFile: ca, Header: h},
		{CAFile: ca, User: "mz", Password: "pw", ForceBasic: true},
	} {
		resp, err := Do(srv.URL, o)
		if err != nil {
			t.Fatal(err)
		}
		if b := body(t, resp); b != "plain" {
			t.Fatalf("body %q", b)
		}
	}
	if len(got) != 2 || got[0] != "|" || got[1] != "|" {
		t.Fatalf("credentials reached plain http: %q", got)
	}
	got = nil
	_, err := Do(srv.URL, Options{CAFile: ca, Header: h, HTTPSOnly: true})
	if err == nil || !strings.Contains(err.Error(), "only https is allowed") || len(got) != 0 {
		t.Fatalf("HTTPSOnly: err %v, requests %q", err, got)
	}
}
