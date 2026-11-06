// SPDX-License-Identifier: Apache-2.0

// Package oidctest is a fake OpenID Connect provider for tests (ADR 0048): discovery, an
// authorization endpoint that signs in a chosen user at once, a token endpoint that checks the
// client secret and the PKCE verifier, and a JWKS with one RSA key.
package oidctest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"
)

// Provider is a running fake provider. Set User before a sign-in to choose who signs in.
type Provider struct {
	*httptest.Server
	ClientID, Secret string

	mu    sync.Mutex
	user  map[string]any
	key   *rsa.PrivateKey
	codes map[string]grant
}

type grant struct {
	challenge, nonce, redirect string
	claims                     map[string]any
}

var b64 = base64.RawURLEncoding.EncodeToString

// New starts a provider over TLS; its Client() trusts it. Close it when done.
func New(clientID, secret string) *Provider {
	p := &Provider{ClientID: clientID, Secret: secret, codes: map[string]grant{}}
	p.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize",
			"token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/jwks"})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig",
			"n": b64(p.key.N.Bytes()), "e": b64(big.NewInt(int64(p.key.E)).Bytes())}}})
	})
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewTLSServer(mux)
	return p
}

// SetUser chooses the claims of the next sign-ins: sub, email, email_verified, name, groups and
// so on. iss, aud, nonce, iat and exp are added.
func (p *Provider) SetUser(claims map[string]any) {
	p.mu.Lock()
	p.user = claims
	p.mu.Unlock()
}

// authorize signs the chosen user in at once and redirects back with a code.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != p.ClientID || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	code := b64(random(16))
	p.mu.Lock()
	p.codes[code] = grant{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), redirect: q.Get("redirect_uri"), claims: p.user}
	p.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	bq := back.Query()
	bq.Set("code", code)
	bq.Set("state", q.Get("state"))
	back.RawQuery = bq.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	id, secret, _ := r.BasicAuth()
	id, _ = url.QueryUnescape(id)
	secret, _ = url.QueryUnescape(secret)
	code := r.PostForm.Get("code")
	p.mu.Lock()
	g, ok := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if id != p.ClientID || secret != p.Secret || !ok || b64(sum[:]) != g.challenge || r.PostForm.Get("redirect_uri") != g.redirect {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	c := map[string]any{}
	for k, v := range g.claims {
		c[k] = v
	}
	c["iss"], c["aud"], c["nonce"], c["iat"], c["exp"] = p.URL, p.ClientID, g.nonce, time.Now().Unix(), time.Now().Add(5*time.Minute).Unix()
	json.NewEncoder(w).Encode(map[string]string{"id_token": p.sign(c), "token_type": "Bearer", "access_token": "unused"})
}

func (p *Provider) sign(claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	c, _ := json.Marshal(claims)
	in := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	return in + "." + b64(sig)
}

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}
