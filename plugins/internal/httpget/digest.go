// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"hash"
	"slices"
	"strings"
)

// challenge is one scheme of a WWW-Authenticate header with its parameters (names in lower case).
type challenge struct {
	scheme string // lower case
	params map[string]string
}

// digestHashes are the digest algorithms of RFC 7616; the "-sess" variants use the same hash.
var digestHashes = map[string]func() hash.Hash{"md5": md5.New, "sha-256": sha256.New, "sha-512-256": sha512.New512_256}

// digestOrder ranks digestHashes, weakest first.
var digestOrder = []string{"md5", "sha-256", "sha-512-256"}

// baseAlg is the hash name of a digest algorithm parameter: lower case, without -sess, md5 when empty.
func baseAlg(alg string) string {
	if a := strings.TrimSuffix(strings.ToLower(alg), "-sess"); a != "" {
		return a
	}
	return "md5"
}

// pickChallenge chooses the digest challenge with the strongest hash we know, else a basic one, else nil.
func pickChallenge(headers []string) *challenge {
	var best *challenge
	rank := -1
	for _, h := range headers {
		for _, c := range parseChallenges(h) {
			switch c.scheme {
			case "basic":
				if best == nil {
					best = &c
				}
			case "digest":
				if i := slices.Index(digestOrder, baseAlg(c.params["algorithm"])); i > rank && c.params["nonce"] != "" {
					rank, best = i, &c
				}
			}
		}
	}
	return best
}

// parseChallenges reads a WWW-Authenticate value: one or more "scheme name=value, ..." separated by commas.
// Text it cannot read is skipped.
func parseChallenges(s string) []challenge {
	var out []challenge
	p := parser{s: s}
	for {
		p.skip(" \t,")
		if p.done() {
			return out
		}
		scheme := p.token()
		if scheme == "" {
			p.i++ // a byte we cannot read: move on
			continue
		}
		c := challenge{scheme: strings.ToLower(scheme), params: map[string]string{}}
		for {
			p.skip(" \t")
			save := p.i
			name := p.token()
			p.skip(" \t")
			if name == "" || !p.eat('=') {
				p.i = save // the next challenge's scheme, or text we skip
				break
			}
			p.skip(" \t")
			var value string
			if p.peek() == '"' {
				value = p.quoted()
			} else {
				value = p.token()
			}
			c.params[strings.ToLower(name)] = value
			p.skip(" \t")
			if !p.eat(',') {
				break
			}
		}
		out = append(out, c)
	}
}

type parser struct {
	s string
	i int
}

func (p *parser) done() bool { return p.i >= len(p.s) }
func (p *parser) peek() byte {
	if p.done() {
		return 0
	}
	return p.s[p.i]
}
func (p *parser) eat(c byte) bool {
	if !p.done() && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}
func (p *parser) skip(set string) {
	for !p.done() && strings.IndexByte(set, p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *parser) token() string {
	j := p.i
	for j < len(p.s) && validName(p.s[j:j+1]) {
		j++
	}
	t := p.s[p.i:j]
	p.i = j
	return t
}

// quoted reads a quoted-string starting at '"', undoing backslash escapes; an unclosed one runs to the end.
func (p *parser) quoted() string {
	p.i++
	var b strings.Builder
	for !p.done() {
		c := p.s[p.i]
		p.i++
		switch {
		case c == '"':
			return b.String()
		case c == '\\' && !p.done():
			b.WriteByte(p.s[p.i])
			p.i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// newCnonce is the client nonce; tests replace it.
var newCnonce = func() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// authorization answers a digest challenge (RFC 7616) as the first use of its nonce (nc 00000001).
// body is needed for qop auth-int only.
// shortcut: no username* for names outside ASCII without userhash, add it if a server needs it.
func (c *challenge) authorization(user, pass, method, uri string, body []byte, cnonce string) (string, error) {
	alg := c.params["algorithm"]
	newHash := digestHashes[baseAlg(alg)]
	if newHash == nil {
		return "", errors.New("unknown digest algorithm " + alg)
	}
	h := func(s string) string {
		x := newHash()
		x.Write([]byte(s))
		return hex.EncodeToString(x.Sum(nil))
	}
	realm, nonce := c.params["realm"], c.params["nonce"]
	qop := ""
	if q, ok := c.params["qop"]; ok {
		opts := strings.Split(q, ",")
		for i := range opts {
			opts[i] = strings.ToLower(strings.TrimSpace(opts[i]))
		}
		switch {
		case slices.Contains(opts, "auth"):
			qop = "auth"
		case slices.Contains(opts, "auth-int"):
			qop = "auth-int"
		default:
			return "", errors.New("the server's digest qop is not auth or auth-int")
		}
	}
	const nc = "00000001"
	ha1 := h(user + ":" + realm + ":" + pass)
	if strings.HasSuffix(strings.ToLower(alg), "-sess") {
		ha1 = h(ha1 + ":" + nonce + ":" + cnonce)
	}
	ha2 := h(method + ":" + uri)
	if qop == "auth-int" {
		ha2 = h(method + ":" + uri + ":" + h(string(body)))
	}
	var resp string
	if qop == "" {
		resp = h(ha1 + ":" + nonce + ":" + ha2) // RFC 2069 form
	} else {
		resp = h(ha1 + ":" + nonce + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
	}
	name := user
	userhash := strings.EqualFold(c.params["userhash"], "true")
	if userhash {
		name = h(user + ":" + realm)
	}
	var b strings.Builder
	b.WriteString("Digest username=" + quote(name) + ", realm=" + quote(realm) + ", nonce=" + quote(nonce) +
		", uri=" + quote(uri))
	if alg != "" {
		b.WriteString(", algorithm=" + alg)
	}
	b.WriteString(", response=" + quote(resp))
	if o, ok := c.params["opaque"]; ok {
		b.WriteString(", opaque=" + quote(o))
	}
	if qop != "" {
		b.WriteString(", qop=" + qop + ", nc=" + nc + ", cnonce=" + quote(cnonce))
	}
	if userhash {
		b.WriteString(", userhash=true")
	}
	return b.String(), nil
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
