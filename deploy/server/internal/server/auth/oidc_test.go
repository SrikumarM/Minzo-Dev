// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var b64 = base64.RawURLEncoding.EncodeToString

// fakeIdP serves a JWKS with an RSA and an EC key; jwksHits counts its fetches.
type fakeIdP struct {
	srv      *httptest.Server
	rsa      *rsa.PrivateKey
	ec       *ecdsa.PrivateKey
	kids     []string // the kids published
	jwksHits atomic.Int32
}

func newFakeIdP(t *testing.T) *fakeIdP {
	f := &fakeIdP{kids: []string{"r1", "e1"}}
	f.rsa, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.ec, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.jwksHits.Add(1)
		x, y := f.ec.PublicKey.X.FillBytes(make([]byte, 32)), f.ec.PublicKey.Y.FillBytes(make([]byte, 32))
		keys := []map[string]string{
			{"kty": "RSA", "kid": f.kids[0], "n": b64(f.rsa.N.Bytes()), "e": b64(big.NewInt(int64(f.rsa.E)).Bytes())},
			{"kty": "EC", "kid": f.kids[1], "crv": "P-256", "x": b64(x), "y": b64(y)},
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) disc() Discovery {
	return Discovery{Issuer: "https://idp.example", AuthorizationEndpoint: f.srv.URL + "/auth", TokenEndpoint: f.srv.URL + "/token", JWKSURI: f.srv.URL + "/jwks"}
}

func (f *fakeIdP) sign(t *testing.T, alg, kid string, claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	c, _ := json.Marshal(claims)
	in := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(in))
	var sig []byte
	var err error
	switch alg {
	case "RS256":
		sig, err = rsa.SignPKCS1v15(rand.Reader, f.rsa, crypto.SHA256, sum[:])
	case "PS256":
		sig, err = rsa.SignPSS(rand.Reader, f.rsa, crypto.SHA256, sum[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	case "ES256":
		var r, s *big.Int
		r, s, err = ecdsa.Sign(rand.Reader, f.ec, sum[:])
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case "HS256":
		m := hmac.New(sha256.New, []byte("client-secret"))
		m.Write([]byte(in))
		sig = m.Sum(nil)
	case "none":
	}
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + b64(sig)
}

var now0 = time.Unix(1_800_000_000, 0)

func goodClaims() map[string]any {
	return map[string]any{"iss": "https://idp.example", "aud": "client-1", "sub": "u-1", "nonce": "n-1",
		"exp": now0.Add(5 * time.Minute).Unix(), "iat": now0.Unix(), "email": "a@example.com"}
}

func TestVerify(t *testing.T) {
	f := newFakeIdP(t)
	o := &OIDC{Client: f.srv.Client(), Now: func() time.Time { return now0 }}
	with := func(k string, v any) map[string]any {
		c := goodClaims()
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
		return c
	}
	cases := []struct {
		name, alg, kid string
		claims         map[string]any
		ok             bool
		want           string
	}{
		{"RS256", "RS256", "r1", goodClaims(), true, ""},
		{"PS256", "PS256", "r1", goodClaims(), true, ""},
		{"ES256", "ES256", "e1", goodClaims(), true, ""},
		{"alg none", "none", "r1", goodClaims(), false, "not accepted"},
		{"HS256 with the secret", "HS256", "r1", goodClaims(), false, "not accepted"},
		{"RS256 on an EC key", "RS256", "e1", goodClaims(), false, "signature"},
		{"wrong audience", "RS256", "r1", with("aud", "client-2"), false, "audience"},
		{"audience list without azp", "RS256", "r1", with("aud", []string{"client-1", "client-2"}), false, "authorized party"},
		{"foreign azp", "RS256", "r1", with("azp", "client-2"), false, "authorized party"},
		{"wrong issuer", "RS256", "r1", with("iss", "https://evil.example"), false, "issuer"},
		{"wrong nonce", "RS256", "r1", with("nonce", "n-2"), false, "nonce"},
		{"no nonce", "RS256", "r1", with("nonce", nil), false, "nonce"},
		{"expired past the skew", "RS256", "r1", with("exp", now0.Add(-61*time.Second).Unix()), false, "expired"},
		{"expired within the skew", "RS256", "r1", with("exp", now0.Add(-59*time.Second).Unix()), true, ""},
		{"issued in the future", "RS256", "r1", with("iat", now0.Add(2*time.Minute).Unix()), false, "future"},
		{"no subject", "RS256", "r1", with("sub", nil), false, "subject"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tok := f.sign(t, c.alg, c.kid, c.claims)
			got, err := o.Verify(context.Background(), f.disc(), false, tok, "client-1", "n-1")
			if c.ok {
				if err != nil || got.String("sub") != "u-1" {
					t.Fatalf("got %v, %v", got, err)
				}
				return
			}
			if !errors.Is(err, ErrToken) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}

	// A tampered payload fails the signature.
	tok := f.sign(t, "RS256", "r1", goodClaims())
	p := strings.Split(tok, ".")
	c, _ := json.Marshal(with("sub", "admin"))
	if _, err := o.Verify(context.Background(), f.disc(), false, p[0]+"."+b64(c)+"."+p[2], "client-1", "n-1"); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered: %v", err)
	}
}

func TestVerifyUnknownKidRefresh(t *testing.T) {
	f := newFakeIdP(t)
	now := now0
	o := &OIDC{Client: f.srv.Client(), Now: func() time.Time { return now }}
	ctx := context.Background()
	if _, err := o.Verify(ctx, f.disc(), false, f.sign(t, "RS256", "r1", goodClaims()), "client-1", "n-1"); err != nil {
		t.Fatal(err)
	}
	// The provider rotates: r2 is new. The first token naming it fetches the set again.
	f.kids[0] = "r2"
	if _, err := o.Verify(ctx, f.disc(), false, f.sign(t, "RS256", "r2", goodClaims()), "client-1", "n-1"); err != nil {
		t.Fatal(err)
	}
	if n := f.jwksHits.Load(); n != 2 {
		t.Fatalf("%d fetches, want 2", n)
	}
	// Forged kids fetch at most once a minute.
	for range 5 {
		if _, err := o.Verify(ctx, f.disc(), false, f.sign(t, "RS256", "zz", goodClaims()), "client-1", "n-1"); err == nil {
			t.Fatal("unknown kid accepted")
		}
	}
	if n := f.jwksHits.Load(); n != 2 {
		t.Fatalf("%d fetches after forged kids, want 2", n)
	}
	now = now.Add(61 * time.Second)
	o.Verify(ctx, f.disc(), false, f.sign(t, "RS256", "zz", goodClaims()), "client-1", "n-1")
	if n := f.jwksHits.Load(); n != 3 {
		t.Fatalf("%d fetches a minute later, want 3", n)
	}
}

func TestDiscoverChecksIssuer(t *testing.T) {
	var issuer string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "authorization_endpoint": "https://x/a", "token_endpoint": "https://x/t", "jwks_uri": "https://x/k"})
	}))
	defer srv.Close()
	o := &OIDC{Client: srv.Client()}
	issuer = "https://other.example"
	if _, err := o.Discover(context.Background(), srv.URL, false); err == nil {
		t.Fatal("a foreign issuer was accepted")
	}
	issuer = srv.URL
	if d, err := o.Discover(context.Background(), srv.URL, false); err != nil || d.TokenEndpoint != "https://x/t" {
		t.Fatal(d, err)
	}
}

func TestOIDCClientGuard(t *testing.T) {
	// The real guarded client refuses a loopback provider unless allowed.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, err := OIDCClient(false).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback: %v", err)
	}
	for _, c := range []struct {
		ip           string
		allow, wantF bool
	}{
		{"169.254.169.254", true, true}, {"127.0.0.1", false, true}, {"127.0.0.1", true, false},
		{"10.1.2.3", false, true}, {"10.1.2.3", true, false}, {"0.0.0.0", true, true}, {"203.0.113.9", false, false},
	} {
		if got := ForbiddenProviderAddr(netip.MustParseAddr(c.ip), c.allow); got != c.wantF {
			t.Errorf("%s allow=%v: %v", c.ip, c.allow, got)
		}
	}
	for raw, ok := range map[string]bool{"https://login.example/tenant/v2.0": true, "http://login.example": false,
		"https://u:p@login.example": false, "https://login.example?x=1": false, "https://": false} {
		if (CheckIssuer(raw) == nil) != ok {
			t.Errorf("CheckIssuer(%q) = %v", raw, CheckIssuer(raw))
		}
	}
}

func TestLoginPKCE(t *testing.T) {
	l := NewLogin(7, "/runs", now0)
	if len(l.Verifier) != 43 || l.State == l.Nonce || l.State == l.Verifier {
		t.Fatalf("login %+v", l)
	}
	// S256 of a fixed verifier, computed outside Go
	v := Login{Verifier: "dBjftJeZ4CVP-mJ92K9VXdu5yA-c4R6Vj2dRFE5XZvU"}
	if v.Challenge() != "eiVD6d4Lsf4NsV2nO4BGHrs2BGDj-iGgW6gfKiu8nnc" {
		t.Fatal(v.Challenge())
	}
	u, _ := url.Parse(l.AuthURL(Discovery{AuthorizationEndpoint: "https://idp/auth?tenant=x"}, "c", "openid email", "https://ci/cb"))
	q := u.Query()
	if q.Get("tenant") != "x" || q.Get("state") != l.State || q.Get("nonce") != l.Nonce || q.Get("code_challenge") != l.Challenge() ||
		q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Get("code_verifier") != "" {
		t.Fatal(u)
	}
}

func TestExchange(t *testing.T) {
	var got url.Values
	var user, pass string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.PostForm
		user, pass, _ = r.BasicAuth()
		if r.PostForm.Get("code") == "bad" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant","error_description":"secret detail"}`))
			return
		}
		w.Write([]byte(`{"id_token":"a.b.c"}`))
	}))
	defer srv.Close()
	o := &OIDC{Client: srv.Client()}
	d := Discovery{TokenEndpoint: srv.URL}
	tok, err := o.Exchange(context.Background(), d, false, "id:1", "s&cret", "c1", "v1", "https://ci/cb")
	if err != nil || tok.IDToken != "a.b.c" || user != "id%3A1" || pass != "s%26cret" || got.Get("code_verifier") != "v1" || got.Get("client_secret") != "" {
		t.Fatal(tok, err, user, pass, got)
	}
	d.TokenAuthMethods = []string{"client_secret_post"}
	o.Exchange(context.Background(), d, false, "id", "sec", "c1", "v1", "https://ci/cb")
	if got.Get("client_secret") != "sec" {
		t.Fatal(got)
	}
	_, err = o.Exchange(context.Background(), d, false, "id", "sec", "bad", "v1", "https://ci/cb")
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), "secret detail") {
		t.Fatal(err)
	}
}

func TestTOTPVectors(t *testing.T) {
	// RFC 6238 appendix B, SHA-1 seed, last 6 of the 8 digits
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := TOTPCode(secret, time.Unix(unix, 0)); got != want {
			t.Errorf("%d: %s, want %s", unix, got, want)
		}
	}
	at := time.Unix(1111111111, 0)
	step := at.Unix() / 30
	if CheckTOTP(secret, "050471", at, 0) != step {
		t.Fatal("current step")
	}
	if CheckTOTP(secret, TOTPCode(secret, at.Add(-30*time.Second)), at, 0) != step-1 || CheckTOTP(secret, TOTPCode(secret, at.Add(30*time.Second)), at, 0) != step+1 {
		t.Fatal("drift of one step")
	}
	if CheckTOTP(secret, TOTPCode(secret, at.Add(-90*time.Second)), at, 0) != 0 || CheckTOTP(secret, "12345", at, 0) != 0 {
		t.Fatal("too far or too short")
	}
	if u := TOTPURI("Minzo Dev", "dev tan", secret); u != "otpauth://totp/Minzo%20Dev:dev%20tan?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Minzo+Dev" {
		t.Fatal(u)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := NewRecoveryCodes(10)
	seen := map[string]bool{}
	for i, c := range codes {
		if len(c) != 19 || seen[c] || string(RecoveryHash(strings.ToUpper(strings.ReplaceAll(c, "-", " ")))) != string(hashes[i]) {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
	}
}

// TestAuthURLWithoutNonce: a plain OAuth 2.0 request has no ID token to bind a nonce to, so it
// sends none; the state and the PKCE challenge still go.
func TestAuthURLWithoutNonce(t *testing.T) {
	l := NewLogin(7, "/", now0)
	l.Nonce = ""
	u, _ := url.Parse(l.AuthURL(Discovery{AuthorizationEndpoint: "https://idp/auth"}, "c", "profile", "https://ci/cb"))
	q := u.Query()
	if _, sent := q["nonce"]; sent || q.Get("state") != l.State || q.Get("code_challenge") != l.Challenge() {
		t.Fatal(u)
	}
}

// TestExchangeAccessToken: an OAuth 2.0 provider answers no ID token, so the exchange must hand
// back the access token it did answer rather than refuse it.
func TestExchangeAccessToken(t *testing.T) {
	body := `{"access_token":"at-1","token_type":"Bearer"}`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	o := &OIDC{Client: srv.Client()}
	d := Discovery{TokenEndpoint: srv.URL}
	tok, err := o.Exchange(context.Background(), d, false, "id", "sec", "c1", "v1", "https://ci/cb")
	if err != nil || tok.AccessToken != "at-1" || tok.IDToken != "" || !tok.Bearer() {
		t.Fatal(tok, err)
	}
	// Neither token: there is nothing to sign in with.
	body = `{"scope":"profile"}`
	if _, err := o.Exchange(context.Background(), d, false, "id", "sec", "c1", "v1", "https://ci/cb"); err == nil {
		t.Fatal("a response without a token was accepted")
	}
	for tt, want := range map[string]bool{"": true, "Bearer": true, "bearer": true, "BEARER": true, "mac": false, "dpop": false} {
		if got := (Token{TokenType: tt}).Bearer(); got != want {
			t.Errorf("Bearer(%q) = %v", tt, got)
		}
	}
}

func TestUserInfo(t *testing.T) {
	var auth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/me":
			w.Write([]byte(`{"id":12345,"mail":"ana@corp.example","full_name":"Ana Lim","groups":["dev"]}`))
		case "/text":
			w.Write([]byte(`"not an object"`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	o := &OIDC{Client: srv.Client()}
	c, err := o.UserInfo(context.Background(), false, srv.URL+"/me", "at-1")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer at-1" {
		t.Fatalf("authorization header %q", auth)
	}
	// A numeric subject is read as its digits, not dropped.
	if c.String("id") != "12345" || c.String("mail") != "ana@corp.example" {
		t.Fatalf("claims %+v", c)
	}
	if g, ok := c.Strings("groups"); !ok || len(g) != 1 || g[0] != "dev" {
		t.Fatalf("groups %+v %v", g, ok)
	}
	if _, err := o.UserInfo(context.Background(), false, srv.URL+"/nope", "at-1"); err == nil {
		t.Fatal("HTTP 401 was accepted")
	}
	if _, err := o.UserInfo(context.Background(), false, srv.URL+"/text", "at-1"); err == nil {
		t.Fatal("a JSON string was accepted as the account")
	}
	if _, err := o.UserInfo(context.Background(), false, "http://"+srv.Listener.Addr().String()+"/me", "at-1"); err == nil {
		t.Fatal("a plain http userinfo address was called")
	}
}

func TestClaimMapApply(t *testing.T) {
	m := ClaimMap{Subject: "id", Email: "mail", Name: "full_name", Username: "login"}
	raw := Claims{"id": json.Number("12345"), "mail": "ana@corp.example", "full_name": "Ana Lim", "login": "ana",
		"groups": []any{"dev"}, "email": "someone.else@corp.example"}
	c, err := m.Apply(raw)
	if err != nil {
		t.Fatal(err)
	}
	// The mapping is the only source of the five names: a field it does not name is empty even
	// when the response carries one under the OpenID Connect name.
	if c.String("sub") != "12345" || c.String("email") != "ana@corp.example" || c.String("name") != "Ana Lim" ||
		c.String("preferred_username") != "ana" {
		t.Fatalf("claims %+v", c)
	}
	if g, ok := c.Strings("groups"); !ok || g[0] != "dev" {
		t.Fatalf("the group claim was lost: %+v", c)
	}
	// Without a word from the provider the email is unverified, so the allowed domains and the
	// link-by-email match refuse the sign-in; the switch is what trusts it.
	if c.Bool("email_verified") {
		t.Fatal("an unconfirmed email counted as verified")
	}
	if c, _ := (ClaimMap{Subject: "id", Email: "mail", TrustEmail: true}).Apply(raw); !c.Bool("email_verified") {
		t.Fatal("the trust switch did not verify the email")
	}
	if c, _ := m.Apply(Claims{"id": "u-1", "email_verified": true}); !c.Bool("email_verified") {
		t.Fatal("the provider's own email_verified was dropped")
	}
	// No subject: there is no account to sign in.
	if _, err := m.Apply(Claims{"mail": "ana@corp.example"}); err == nil || !errors.Is(err, ErrToken) {
		t.Fatalf("a response without a subject was accepted: %v", err)
	}
	if _, err := m.Apply(Claims{"id": map[string]any{"x": 1}}); err == nil {
		t.Fatal("an object subject was accepted")
	}
}
