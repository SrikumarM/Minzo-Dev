// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// The examples of RFC 7616 section 3.9.
func TestDigestVectors(t *testing.T) {
	ch := challenge{scheme: "digest", params: map[string]string{"realm": "http-auth@example.org", "qop": "auth, auth-int",
		"nonce": "7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", "opaque": "FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS"}}
	const cnonce = "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ"
	for alg, want := range map[string]string{"MD5": "8ca523f5e9506fed4657c9700eebdbec",
		"SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1"} {
		ch.params["algorithm"] = alg
		h, err := ch.authorization("Mufasa", "Circle of Life", "GET", "/dir/index.html", nil, cnonce)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(h, `response="`+want+`"`) || !strings.Contains(h, "qop=auth, nc=00000001") ||
			!strings.Contains(h, `opaque="FQhe/`) || !strings.Contains(h, "algorithm="+alg) {
			t.Errorf("%s: %s", alg, h)
		}
	}
	// Section 3.9.2's published values do not come out with a UTF-8 or Latin-1 name, so userhash is checked here.
	ch.params["algorithm"], ch.params["userhash"] = "SHA-256", "true"
	h, err := ch.authorization("Mufasa", "Circle of Life", "GET", "/dir/index.html", nil, cnonce)
	sum := sha256.Sum256([]byte("Mufasa:http-auth@example.org"))
	if err != nil || !strings.Contains(h, `username="`+hex.EncodeToString(sum[:])+`"`) || !strings.Contains(h, "userhash=true") ||
		!strings.Contains(h, `response="753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1"`) {
		t.Errorf("userhash: %s, %v", h, err)
	}
	ch.params["algorithm"] = "SHA-512-256"
	if h, err := ch.authorization("a", "b", "GET", "/", nil, "c"); err != nil || !strings.Contains(h, "algorithm=SHA-512-256") {
		t.Errorf("SHA-512-256: %s, %v", h, err)
	}
	// RFC 2617 section 3.5, which RFC 7616 keeps for MD5.
	ch = challenge{scheme: "digest", params: map[string]string{"realm": "testrealm@host.com", "qop": "auth,auth-int",
		"nonce": "dcd98b7102dd2f0e8b11d0f600bfb0c093", "opaque": "5ccc069c403ebaf9f0171e9517f40e41"}}
	h, _ = ch.authorization("Mufasa", "Circle Of Life", "GET", "/dir/index.html", nil, "0a4f113b")
	if !strings.Contains(h, `response="6629fae49393a05397450978507c4ef1"`) || strings.Contains(h, "algorithm") {
		t.Errorf("RFC 2617: %s", h)
	}
	ch.params["qop"] = "something"
	if _, err := ch.authorization("a", "b", "GET", "/", nil, "c"); err == nil {
		t.Error("an unknown qop is answered")
	}
}

func TestParseChallenges(t *testing.T) {
	got := parseChallenges(`Basic realm="a, b", Digest realm="r\"q", nonce=abc, qop="auth,auth-int" , Bearer`)
	if len(got) != 3 || got[0].scheme != "basic" || got[0].params["realm"] != "a, b" ||
		got[1].scheme != "digest" || got[1].params["realm"] != `r"q` || got[1].params["nonce"] != "abc" ||
		got[1].params["qop"] != "auth,auth-int" || got[2].scheme != "bearer" {
		t.Errorf("got %+v", got)
	}
	for _, s := range []string{"", ",,,", `Digest realm="open`, "=x", "Digest a=", "Negotiate abc==", "\x00\xff"} {
		parseChallenges(s) // must not hang or panic
	}
	ch := pickChallenge([]string{`Basic realm="x"`, `Digest nonce="1", algorithm=MD5`, `Digest nonce="2", algorithm=SHA-256, Digest nonce="3", algorithm=SHA-1`})
	if ch == nil || ch.params["nonce"] != "2" {
		t.Errorf("pick = %+v", ch)
	}
	if ch := pickChallenge([]string{`Digest algorithm=MD5`, `Basic realm="x"`}); ch == nil || ch.scheme != "basic" {
		t.Errorf("a digest without nonce is picked: %+v", ch)
	}
	if ch := pickChallenge([]string{`Bearer`}); ch != nil {
		t.Errorf("pick = %+v", ch)
	}
}

func FuzzParseChallenges(f *testing.F) {
	for _, s := range []string{`Digest realm="a", nonce="b", qop=auth`, `Basic realm=x, Digest a="\"`, `a=b=c,,d "e"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, c := range parseChallenges(s) {
			if c.scheme == "" || c.scheme != strings.ToLower(c.scheme) {
				t.Errorf("scheme %q", c.scheme)
			}
		}
		pickChallenge([]string{s})
	})
}

// digestServer checks digest answers with its own code, written apart from the client's.
func digestServer(t *testing.T, alg, qop string, hits *int) *httptest.Server {
	const user, pass, realm, nonce, opaque = "joe", "p@ss w0rd", "test realm", "n0nce", "op"
	hash := func(s string) string {
		if strings.HasPrefix(alg, "SHA-256") {
			x := sha256.Sum256([]byte(s))
			return hex.EncodeToString(x[:])
		}
		x := md5.Sum([]byte(s))
		return hex.EncodeToString(x[:])
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		body, _ := io.ReadAll(r.Body)
		a := r.Header.Get("Authorization")
		if strings.HasPrefix(a, "Digest ") {
			chs := parseChallenges(a)
			p := chs[0].params
			ha1 := hash(user + ":" + realm + ":" + pass)
			if strings.HasSuffix(alg, "-sess") {
				ha1 = hash(ha1 + ":" + nonce + ":" + p["cnonce"])
			}
			ha2 := hash(r.Method + ":" + r.URL.RequestURI())
			if qop == "auth-int" {
				ha2 = hash(r.Method + ":" + r.URL.RequestURI() + ":" + hash(string(body)))
			}
			want := hash(ha1 + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":" + p["qop"] + ":" + ha2)
			if qop == "" {
				want = hash(ha1 + ":" + nonce + ":" + ha2)
			}
			if p["username"] == user && p["uri"] == r.URL.RequestURI() && p["response"] == want && p["opaque"] == opaque {
				fmt.Fprintf(w, "ok %s %s", r.Method, body)
				return
			}
		}
		q := ""
		if qop != "" {
			q = `, qop="` + qop + `"`
		}
		w.Header().Add("WWW-Authenticate", `Basic realm="`+realm+`"`)
		w.Header().Add("WWW-Authenticate", `Digest realm="`+realm+`", nonce="`+nonce+`", opaque="`+opaque+`", algorithm=`+alg+q)
		w.WriteHeader(http.StatusUnauthorized)
	}))
}

func TestDigestServer(t *testing.T) {
	for _, c := range []struct{ alg, qop string }{{"MD5", "auth"}, {"SHA-256", "auth"}, {"MD5-sess", "auth"},
		{"SHA-256-sess", "auth-int"}, {"MD5", ""}, {"SHA-256", "auth-int"}} {
		t.Run(c.alg+" "+c.qop, func(t *testing.T) {
			var hits int
			srv := digestServer(t, c.alg, c.qop, &hits)
			defer srv.Close()
			resp, err := Do(srv.URL+"/a/b?c=d", Options{Method: "POST", Body: "payload", User: "joe", Password: "p@ss w0rd"})
			if err != nil {
				t.Fatal(err)
			}
			if got := body(t, resp); got != "ok POST payload" || hits != 2 {
				t.Errorf("got %q after %d requests", got, hits)
			}
			resp, err = Do(srv.URL, Options{User: "joe", Password: "wrong"})
			if resp == nil || resp.StatusCode != 401 || err == nil {
				t.Fatalf("wrong password: %v", err)
			}
			resp.Body.Close()
		})
	}
}

func TestBasicAuth(t *testing.T) {
	var hits int
	var first string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			first = r.Header.Get("Authorization")
		}
		if u, p, ok := r.BasicAuth(); ok && u == "ann" && p == "s3cret" {
			io.WriteString(w, "ok")
			return
		}
		if r.URL.Path == "/force" {
			w.WriteHeader(http.StatusForbidden) // no challenge: only forced auth gets in
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	for _, c := range []struct {
		name, url string
		o         Options
		hits      int
		first     bool
	}{
		{"challenge", srv.URL, Options{User: "ann", Password: "s3cret"}, 2, false},
		{"force", srv.URL + "/force", Options{User: "ann", Password: "s3cret", ForceBasic: true}, 1, true},
		{"from url", strings.Replace(srv.URL, "://", "://ann:s3cret@", 1), Options{}, 2, false},
	} {
		hits, first = 0, ""
		resp, err := Do(c.url, c.o)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := body(t, resp); got != "ok" || hits != c.hits || (first != "") != c.first {
			t.Errorf("%s: %q, %d requests, first auth %q", c.name, got, hits, first)
		}
	}
	hits = 0
	resp, err := Do(srv.URL+"/force", Options{User: "ann", Password: "s3cret"})
	if err == nil || resp.StatusCode != 403 {
		t.Errorf("unforced: %v", err)
	}
	resp.Body.Close()
}

// Credentials go only to the URL's host, never to a host a redirect names.
func TestAuthOtherHost(t *testing.T) {
	var other string
	o := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other = r.Header.Get("Authorization")
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer o.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(o.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	}))
	defer srv.Close()
	for _, force := range []bool{false, true} {
		other = ""
		resp, _ := Do(srv.URL, Options{User: "ann", Password: "s3cret", ForceBasic: force, Status: []int{401}})
		if resp == nil || resp.StatusCode != 401 || other != "" {
			t.Errorf("force %v: the other host got %q", force, other)
		}
		if resp != nil {
			resp.Body.Close()
		}
	}
}

// No error or log line shows the password or the Authorization header.
func TestNoSecretsInErrorsOrLog(t *testing.T) {
	var log bytes.Buffer
	old := task.Out
	task.Out = &log
	defer func() { task.Out = old }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	dir := t.TempDir()
	var errs []string
	for _, u := range []string{srv.URL, strings.Replace(srv.URL, "://", "://ann:s3cret@", 1), "http://ann:s3cret@127.0.0.1:1/",
		"http://ann:s3cret@[bad"} {
		for _, o := range []Options{{User: "ann", Password: "s3cret", ForceBasic: true}, {Proxy: "http://pu:s3cret@127.0.0.1:1"}} {
			if _, err := Do(u, o); err != nil {
				errs = append(errs, err.Error())
			}
			if _, _, err := Download(&task.Run{}, u, dir, o, nil); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	all := strings.Join(errs, "\n") + log.String()
	if len(errs) < 8 || strings.Contains(all, "s3cret") || strings.Contains(all, "Authorization") || strings.Contains(all, "YW5uOnMzY3JldA") {
		t.Errorf("errors and log:\n%s", all)
	}
}
