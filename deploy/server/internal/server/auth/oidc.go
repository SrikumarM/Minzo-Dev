// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// OIDC is the server's OpenID Connect client (ADR 0048): discovery, JWKS, the code exchange and
// ID token verification, with the standard library only. It caches each issuer's discovery
// document and keys. It is safe for concurrent use.
type OIDC struct {
	// Client, when set, makes every call; tests set it. Nil: a guarded client per call (OIDCClient).
	Client *http.Client
	// Now is the clock; nil: time.Now.
	Now func() time.Time

	mu    sync.Mutex
	cache map[string]*issuerCache
}

type issuerCache struct {
	disc      Discovery
	discAt    time.Time
	keys      map[string]crypto.PublicKey
	keysAt    time.Time // zero until fetched
	refetchAt time.Time // the last fetch for an unknown kid
}

// Discovery is the part of /.well-known/openid-configuration the server uses.
type Discovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	// IssParameter says the provider names itself in every authorization response (RFC 9207).
	IssParameter bool `json:"authorization_response_iss_parameter_supported"`
}

const (
	discoveryTTL = time.Hour
	keysTTL      = 24 * time.Hour
	// refetchGap bounds the JWKS fetches a token naming an unknown kid can cause.
	refetchGap = time.Minute
	clockSkew  = 60 * time.Second
	maxBody    = 1 << 20
)

// ErrToken is wrapped by every ID token check that fails; the message says which, never the
// token's contents.
var ErrToken = errors.New("id token rejected")

func (o *OIDC) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o *OIDC) client(allowPrivate bool) *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return OIDCClient(allowPrivate)
}

// OIDCClient returns the client of the provider calls: timeouts, no redirects, no proxy from the
// environment (a proxy would be dialled in place of the provider and escape the guard), and a dial
// guard on the resolved address. allowPrivate admits private and loopback addresses.
func OIDCClient(allowPrivate bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip, err := netip.ParseAddr(host); err != nil || ForbiddenProviderAddr(ip, allowPrivate) {
			return errors.New("the provider's address is not allowed; an admin can allow private addresses for this provider")
		}
		return nil
	}}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, MaxIdleConns: 4, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ForbiddenProviderAddr reports whether a provider call may not go to ip. Link-local (where cloud
// metadata listens), unspecified and multicast are always refused; loopback and private ranges
// unless the admin allowed them.
func ForbiddenProviderAddr(ip netip.Addr, allowPrivate bool) bool {
	ip = ip.Unmap()
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	return !allowPrivate && (ip.IsLoopback() || ip.IsPrivate())
}

// CheckIssuer checks an issuer URL an admin typed: https, a host, no user info, query or fragment.
func CheckIssuer(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 500 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("issuer must be an https URL of at most 500 characters without user info, query or fragment")
	}
	return nil
}

// CheckEndpoint checks an OAuth 2.0 endpoint URL an admin typed: https, a host, no user info and
// no fragment. A query is allowed, because some providers carry a tenant in one.
func CheckEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 400 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("each endpoint must be an https URL of at most 400 characters without user info or a fragment")
	}
	return nil
}

func (o *OIDC) getJSON(ctx context.Context, hc *http.Client, raw string, out any) error {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" {
		return fmt.Errorf("the provider named a URL that is not https")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the provider: %w", unwrapURL(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the provider answered HTTP %d", res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out); err != nil {
		return errors.New("the provider's answer is not valid JSON")
	}
	return nil
}

// unwrapURL drops the url.Error wrapper, whose text repeats the URL.
func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (o *OIDC) entry(issuer string) *issuerCache {
	if o.cache == nil {
		o.cache = map[string]*issuerCache{}
	}
	c := o.cache[issuer]
	if c == nil {
		c = &issuerCache{}
		o.cache[issuer] = c
	}
	return c
}

// Discover returns the issuer's discovery document, from the cache when it is under an hour old.
// The document's issuer must equal the configured one exactly (OpenID Connect Discovery 4.3).
func (o *OIDC) Discover(ctx context.Context, issuer string, allowPrivate bool) (Discovery, error) {
	o.mu.Lock()
	c := o.entry(issuer)
	if !c.discAt.IsZero() && o.now().Sub(c.discAt) < discoveryTTL {
		d := c.disc
		o.mu.Unlock()
		return d, nil
	}
	o.mu.Unlock()
	var d Discovery
	if err := o.getJSON(ctx, o.client(allowPrivate), strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", &d); err != nil {
		return Discovery{}, err
	}
	switch {
	case d.Issuer != issuer:
		return Discovery{}, fmt.Errorf("the discovery document names the issuer %q, not the configured one", d.Issuer)
	case !isHTTPS(d.AuthorizationEndpoint) || !isHTTPS(d.TokenEndpoint) || !isHTTPS(d.JWKSURI):
		return Discovery{}, errors.New("the discovery document lacks an https authorization, token or jwks endpoint")
	}
	o.mu.Lock()
	c = o.entry(issuer)
	c.disc, c.discAt = d, o.now()
	o.mu.Unlock()
	return d, nil
}

func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// Forget drops the cached discovery document and keys of issuer, after its provider changed.
func (o *OIDC) Forget(issuer string) {
	o.mu.Lock()
	delete(o.cache, issuer)
	o.mu.Unlock()
}

// key returns the issuer's key named kid, fetching the JWKS when none is cached, when the cache is
// a day old, or, at most once a minute, when kid is unknown (the provider rotated its keys).
func (o *OIDC) key(ctx context.Context, d Discovery, allowPrivate bool, kid string) (crypto.PublicKey, error) {
	o.mu.Lock()
	c := o.entry(d.Issuer)
	k, ok := c.keys[kid]
	now := o.now()
	fetch := c.keysAt.IsZero() || now.Sub(c.keysAt) > keysTTL
	if !ok && !fetch && now.Sub(c.refetchAt) >= refetchGap {
		fetch, c.refetchAt = true, now
	}
	o.mu.Unlock()
	if ok && !fetch {
		return k, nil
	}
	if fetch {
		keys, err := o.fetchKeys(ctx, d.JWKSURI, allowPrivate)
		if err != nil {
			return nil, err
		}
		o.mu.Lock()
		c = o.entry(d.Issuer)
		c.keys, c.keysAt = keys, o.now()
		k, ok = keys[kid]
		o.mu.Unlock()
	}
	if !ok {
		return nil, fmt.Errorf("%w: the token is signed with a key the provider does not publish", ErrToken)
	}
	return k, nil
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (o *OIDC) fetchKeys(ctx context.Context, uri string, allowPrivate bool) (map[string]crypto.PublicKey, error) {
	var set struct{ Keys []jwk }
	if err := o.getJSON(ctx, o.client(allowPrivate), uri, &set); err != nil {
		return nil, err
	}
	out := map[string]crypto.PublicKey{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if pk, err := parseJWK(k); err == nil {
			out[k.Kid] = pk
		}
	}
	return out, nil
}

func parseJWK(k jwk) (crypto.PublicKey, error) {
	b := base64.RawURLEncoding.DecodeString
	switch k.Kty {
	case "RSA":
		n, err1 := b(k.N)
		e, err2 := b(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 || len(n) < 256 {
			return nil, errors.New("bad RSA key")
		}
		var ev int
		for _, x := range e {
			ev = ev<<8 | int(x)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: ev}, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, errors.New("unsupported curve")
		}
		x, err1 := b(k.X)
		y, err2 := b(k.Y)
		if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
			return nil, errors.New("bad EC key")
		}
		// the uncompressed point form checks the point is on the curve
		pt := append(append([]byte{4}, x...), y...)
		pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pt)
		if err != nil {
			return nil, err
		}
		return pk, nil
	}
	return nil, errors.New("unsupported key type")
}

// Claims are a verified ID token's claims.
type Claims map[string]any

// String returns the string claim name, or "". A number reads as its digits: a userinfo response
// may carry the subject as one.
func (c Claims) String(name string) string {
	switch v := c[name].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

// Bool returns a boolean claim; some providers send "true" as a string.
func (c Claims) Bool(name string) bool {
	switch v := c[name].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// Strings returns a claim that is a string or a list of strings, and whether it was present.
func (c Claims) Strings(name string) ([]string, bool) {
	switch v := c[name].(type) {
	case string:
		return []string{v}, true
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	}
	return nil, false
}

// Verify checks an ID token from the issuer d for clientID and nonce and returns its claims. Only
// RS256, PS256 and ES256 are accepted; none and HS* never are, and the algorithm must fit the key.
// Header fields that point at keys elsewhere (jku, jwk, x5u) are ignored.
func (o *OIDC) Verify(ctx context.Context, d Discovery, allowPrivate bool, token, clientID, nonce string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: not a signed JWT", ErrToken)
	}
	var h struct{ Alg, Kid string }
	if err := decodeSegment(parts[0], &h); err != nil {
		return nil, fmt.Errorf("%w: bad header", ErrToken)
	}
	if h.Alg != "RS256" && h.Alg != "PS256" && h.Alg != "ES256" {
		return nil, fmt.Errorf("%w: the algorithm %q is not accepted", ErrToken, h.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("%w: bad signature encoding", ErrToken)
	}
	key, err := o.key(ctx, d, allowPrivate, h.Kid)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !verifySig(h.Alg, key, sum[:], sig) {
		return nil, fmt.Errorf("%w: the signature does not verify", ErrToken)
	}
	var c Claims
	if err := decodeSegment(parts[1], &c); err != nil {
		return nil, fmt.Errorf("%w: bad claims", ErrToken)
	}
	return c, checkClaims(c, d.Issuer, clientID, nonce, o.now())
}

func decodeSegment(seg string, out any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	return dec.Decode(out)
}

func verifySig(alg string, key crypto.PublicKey, sum, sig []byte) bool {
	switch k := key.(type) {
	case *rsa.PublicKey:
		switch alg {
		case "RS256":
			return rsa.VerifyPKCS1v15(k, crypto.SHA256, sum, sig) == nil
		case "PS256":
			return rsa.VerifyPSS(k, crypto.SHA256, sum, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
	case *ecdsa.PublicKey:
		// JWS carries the raw R||S form, not ASN.1
		if alg == "ES256" && len(sig) == 64 {
			return ecdsa.Verify(k, sum, new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
		}
	}
	return false
}

func checkClaims(c Claims, issuer, clientID, nonce string, now time.Time) error {
	bad := func(what string) error { return fmt.Errorf("%w: %s", ErrToken, what) }
	if c.String("iss") != issuer {
		return bad("the issuer does not match")
	}
	aud, _ := c.Strings("aud")
	if !slices.Contains(aud, clientID) {
		return bad("the audience does not include this client")
	}
	azp := c.String("azp")
	if (len(aud) > 1 && azp == "") || (azp != "" && azp != clientID) {
		return bad("the authorized party is not this client")
	}
	exp, ok1 := numClaim(c, "exp")
	iat, ok2 := numClaim(c, "iat")
	if !ok1 || !ok2 {
		return bad("exp or iat is missing")
	}
	if now.After(time.Unix(exp, 0).Add(clockSkew)) {
		return bad("the token has expired")
	}
	if time.Unix(iat, 0).After(now.Add(clockSkew)) {
		return bad("the token is issued in the future")
	}
	if c.String("nonce") == "" || c.String("nonce") != nonce {
		return bad("the nonce does not match")
	}
	if c.String("sub") == "" {
		return bad("the subject is missing")
	}
	return nil
}

func numClaim(c Claims, name string) (int64, bool) {
	n, ok := c[name].(json.Number)
	if !ok {
		return 0, false
	}
	if i, err := n.Int64(); err == nil {
		return i, true
	}
	f, err := n.Float64()
	return int64(f), err == nil
}

// Login is one sign-in attempt's secrets, sealed into the state cookie between the redirect and the
// callback.
type Login struct {
	Provider int64  `json:"p"`
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	Expires  int64  `json:"e"`
}

// NewLogin returns a sign-in attempt with fresh state, nonce and PKCE verifier (43 characters,
// 256 bits), valid for ten minutes.
func NewLogin(provider int64, next string, now time.Time) Login {
	return Login{Provider: provider, State: random32(), Nonce: random32(), Verifier: random32(), Next: next, Expires: now.Add(10 * time.Minute).Unix()}
}

// Challenge is the PKCE S256 challenge of the verifier.
func (l Login) Challenge() string {
	s := sha256.Sum256([]byte(l.Verifier))
	return base64.RawURLEncoding.EncodeToString(s[:])
}

// AuthURL returns the authorization request URL. A login without a nonce (a plain OAuth 2.0
// provider, which has no ID token to bind it to) sends none.
func (l Login) AuthURL(d Discovery, clientID, scopes, redirect string) string {
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "scope": {scopes},
		"state": {l.State}, "code_challenge": {l.Challenge()}, "code_challenge_method": {"S256"}}
	if l.Nonce != "" {
		q.Set("nonce", l.Nonce)
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode()
}

// Token is what the token endpoint answered. An OpenID Connect sign-in uses IDToken; a plain
// OAuth 2.0 sign-in uses AccessToken at the userinfo endpoint. Neither is ever logged or audited.
type Token struct {
	IDToken     string `json:"id_token"`
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
}

// Bearer reports whether the access token is a bearer token, which is the only type the userinfo
// call can present. An endpoint that names no type is taken at its word (RFC 6749 requires it,
// and some providers omit it).
func (t Token) Bearer() bool {
	return t.TokenType == "" || strings.EqualFold(t.TokenType, "bearer")
}

// Exchange trades an authorization code for the tokens at the token endpoint. The client
// authenticates with HTTP Basic (client_secret_basic, the default) unless the provider lists only
// client_secret_post.
func (o *OIDC) Exchange(ctx context.Context, d Discovery, allowPrivate bool, clientID, secret, code, verifier, redirect string) (Token, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	post := len(d.TokenAuthMethods) > 0 && !slices.Contains(d.TokenAuthMethods, "client_secret_basic") && slices.Contains(d.TokenAuthMethods, "client_secret_post")
	if post {
		form.Set("client_id", clientID)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if !post {
		// RFC 6749 2.3.1: both parts are form-encoded before Basic
		req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	}
	res, err := o.client(allowPrivate).Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("could not reach the token endpoint: %w", unwrapURL(err))
	}
	defer res.Body.Close()
	var body struct {
		Token
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&body)
	if res.StatusCode != http.StatusOK || (body.IDToken == "" && body.AccessToken == "") {
		// the error code is a fixed word from RFC 6749 5.2; the description is not used
		if body.Error != "" && len(body.Error) < 64 {
			return Token{}, fmt.Errorf("the token endpoint refused the code (%s)", body.Error)
		}
		return Token{}, fmt.Errorf("the token endpoint answered HTTP %d without a token", res.StatusCode)
	}
	return body.Token, nil
}

// UserInfo reads the account of a plain OAuth 2.0 sign-in from the provider's userinfo endpoint,
// presenting the access token as a bearer token. It is the identity of an OAuth 2.0 provider, in
// place of the ID token OpenID Connect verifies: the call goes to the stored endpoint over https
// through the same guarded client, so a provider cannot redirect it elsewhere. Numbers stay
// json.Number, so a numeric subject still reads as a string.
func (o *OIDC) UserInfo(ctx context.Context, allowPrivate bool, raw, accessToken string) (Claims, error) {
	if !isHTTPS(raw) {
		return nil, errors.New("the userinfo address is not an https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	res, err := o.client(allowPrivate).Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the userinfo endpoint: %w", unwrapURL(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the userinfo endpoint answered HTTP %d", res.StatusCode)
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, maxBody))
	dec.UseNumber()
	var c Claims
	if err := dec.Decode(&c); err != nil || c == nil {
		return nil, errors.New("the userinfo endpoint did not answer a JSON object")
	}
	return c, nil
}

// ClaimMap names the fields of an OAuth 2.0 provider's userinfo response that carry the account
// (ADR 0062). Providers disagree on the names, so an admin gives them per provider.
type ClaimMap struct {
	// Subject is the field holding the account's stable id; it is required.
	Subject string
	// Email, Name and Username may be empty, which leaves that detail unset.
	Email, Name, Username string
	// TrustEmail counts the address as verified although the response did not say so. With it off
	// an unconfirmed address is unverified, so the allowed domains and the link-by-email match
	// refuse the sign-in rather than trust the provider.
	TrustEmail bool
}

// Apply reads raw under m's names and returns the claims under the OpenID Connect names the rest
// of the server reads: sub, email, email_verified, name and preferred_username. Every other field
// of raw is kept, so a group claim is still found under its own name. The mapping is the only
// source of the five: a field the mapping does not name is left empty even when raw carries one
// under the OpenID Connect name. ErrToken wraps the error when the subject is missing.
func (m ClaimMap) Apply(raw Claims) (Claims, error) {
	sub := raw.String(m.Subject)
	if sub == "" {
		return nil, fmt.Errorf("%w: the userinfo response carries no %q", ErrToken, m.Subject)
	}
	out := Claims{}
	for k, v := range raw {
		out[k] = v
	}
	out["sub"] = sub
	out["email"] = raw.String(m.Email)
	out["name"] = raw.String(m.Name)
	out["preferred_username"] = raw.String(m.Username)
	out["email_verified"] = m.TrustEmail || raw.Bool("email_verified")
	return out, nil
}
