// SPDX-License-Identifier: Apache-2.0

package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

var ctx = context.Background()

// fixedIdle is an Authenticator.Idle that ignores the sign-in policy.
func fixedIdle(d time.Duration) func(context.Context) time.Duration {
	return func(context.Context) time.Duration { return d }
}

func TestPassword(t *testing.T) {
	h, err := auth.HashPassword(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash %s", h)
	}
	if ok, err := auth.CheckPassword(ctx, h, "correct horse battery"); !ok || err != nil {
		t.Fatalf("right password: %v, %v", ok, err)
	}
	if ok, err := auth.CheckPassword(ctx, h, "correct horse batterY"); ok || err != nil {
		t.Fatalf("wrong password: %v, %v", ok, err)
	}
	if ok, err := auth.CheckPassword(ctx, "", "anything at all"); ok || err != nil {
		t.Fatalf("unknown user: %v, %v", ok, err)
	}

	// Parameters in the stored string are honoured.
	f := strings.Split(h, "$")
	cheap := strings.Join([]string{"", "argon2id", "v=19", "m=8,t=1,p=1", f[4], f[5]}, "$")
	if ok, err := auth.CheckPassword(ctx, cheap, "correct horse battery"); ok || err != nil {
		t.Fatalf("other parameters: %v, %v (the key must not match)", ok, err)
	}
	for _, bad := range []string{
		"plain",
		"$argon2i$v=19$m=19456,t=2,p=1$" + f[4] + "$" + f[5],
		"$argon2id$v=19$m=1048576,t=2,p=1$" + f[4] + "$" + f[5],
		"$argon2id$v=19$m=19456,t=99,p=1$" + f[4] + "$" + f[5],
		"$argon2id$v=19$m=19456,t=2,p=1$!!$" + f[5],
	} {
		if _, err := auth.CheckPassword(ctx, bad, "x"); !errors.Is(err, auth.ErrBadHash) {
			t.Errorf("%s: err = %v, want ErrBadHash", bad, err)
		}
	}
}

func TestSecrets(t *testing.T) {
	for _, c := range []struct {
		prefix string
		f      func() (string, []byte)
	}{{"mzt_", auth.NewToken}, {"mz_", auth.NewRegToken}, {"mzs_", auth.NewAgentSecret}, {"mzj_", auth.NewJobToken}} {
		v, h := c.f()
		if !strings.HasPrefix(v, c.prefix) || len(v) != len(c.prefix)+43 || string(h) != string(auth.Hash(v)) {
			t.Fatalf("%s value %q", c.prefix, v)
		}
	}
	s1, _ := auth.NewSessionID()
	s2, _ := auth.NewSessionID()
	if s1 == s2 || len(s1) != 43 {
		t.Fatalf("session ids %q %q", s1, s2)
	}
	if p := auth.OneTimePassword(); len(p) < 12 {
		t.Fatalf("one-time password %q", p)
	}
}

// TestPrefixesDoNotCross: the user API's prefix and the agent API's prefixes name different
// credentials, so a value accepted on one side is refused on the other. A value with no known
// prefix is refused before any database lookup.
func TestPrefixesDoNotCross(t *testing.T) {
	for _, c := range []struct {
		value         string
		api, regToken bool
	}{
		{auth.TokenPrefix + "x", true, false},
		{auth.RegTokenPrefix + "x", false, true},
		{auth.AgentSecretPrefix + "x", false, false},
		{auth.AgentAccessPrefix + "x", false, false},
		{auth.JobTokenPrefix + "x", false, false},
		{"x", false, false},
	} {
		if auth.IsAPIToken(c.value) != c.api || auth.IsRegToken(c.value) != c.regToken {
			t.Errorf("%q: IsAPIToken %v, IsRegToken %v; want %v, %v", c.value,
				auth.IsAPIToken(c.value), auth.IsRegToken(c.value), c.api, c.regToken)
		}
	}
}

func TestClientAddr(t *testing.T) {
	ten := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, c := range []struct {
		name    string
		peer    string
		xff     []string
		trusted []netip.Prefix
		want    string
	}{
		{"no proxies", "1.2.3.4:5555", []string{"9.9.9.9"}, nil, "1.2.3.4"},
		{"trusted peer", "10.0.0.9:443", []string{"1.2.3.4, 10.0.0.5"}, ten, "1.2.3.4"},
		{"forged left entry", "10.0.0.9:443", []string{"6.6.6.6, 1.2.3.4"}, ten, "1.2.3.4"},
		{"junk entry", "10.0.0.9:443", []string{"1.2.3.4, junk"}, ten, "10.0.0.9"},
		{"no header", "10.0.0.9:443", nil, ten, "10.0.0.9"},
		{"two header lines", "10.0.0.9:443", []string{"1.2.3.4", "10.0.0.5"}, ten, "1.2.3.4"},
		{"untrusted peer ignores header", "8.8.8.8:1", []string{"1.2.3.4"}, ten, "8.8.8.8"},
		{"ipv6 peer", "[2001:db8::1]:443", nil, nil, "2001:db8::1"},
		{"mapped ipv4", "[::ffff:1.2.3.4]:443", nil, nil, "1.2.3.4"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := auth.ClientAddr(r, c.trusted); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAuthenticate(t *testing.T) {
	pool := storetest.New(t)
	u, err := store.CreateUser(ctx, pool, "dev.tan", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	cookie, sh := auth.NewSessionID()
	token, th := auth.NewToken()
	store.CreateSession(ctx, pool, u.ID, sh)
	tok, _ := store.CreateToken(ctx, pool, u.ID, "ci", th, 90)
	a := &auth.Authenticator{DB: pool, Idle: fixedIdle(time.Hour)}

	req := func(authz, sess string) *http.Request {
		r := httptest.NewRequest("GET", "/api/me", nil)
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		if sess != "" {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: sess})
		}
		return r
	}
	c, err := a.Authenticate(req("", cookie))
	if err != nil || c.Via != auth.ViaSession || c.User.ID != u.ID {
		t.Fatalf("cookie: %+v, %v", c, err)
	}
	c, err = a.Authenticate(req("Bearer "+token, ""))
	if err != nil || c.Via != auth.ViaToken || c.TokenID != tok.ID {
		t.Fatalf("token: %+v, %v", c, err)
	}
	if _, err := a.Authenticate(req("bearer "+token, "")); err != nil {
		t.Fatalf("lower-case scheme: %v", err)
	}
	for name, r := range map[string]*http.Request{
		"nothing":                 req("", ""),
		"junk bearer with cookie": req("Bearer junk", cookie),
		"unknown token":           req("Bearer mzt_unknown", ""),
		"basic":                   req("Basic abc", ""),
		"unknown cookie":          req("", "nope"),
	} {
		if _, err := a.Authenticate(r); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("%s: err = %v, want ErrUnauthenticated", name, err)
		}
	}

	// A bearer value without the prefix is refused before the database is asked.
	closed := &auth.Authenticator{DB: storetest.New(t), Idle: fixedIdle(time.Hour)}
	closed.DB.(interface{ Close() }).Close()
	if _, err := closed.Authenticate(req("Bearer junk", "")); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("junk bearer on a closed pool: %v", err)
	}
	if _, err := closed.Authenticate(req("", cookie)); err == nil || errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("store failure: err = %v, want a store error", err)
	}
}
