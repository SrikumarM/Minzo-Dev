// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// Credential types and persistence, as Windows numbers them.
const (
	typeGeneric           = 1
	typeDomainPassword    = 2
	typeDomainCertificate = 3
	typeGenericCert       = 5

	persistLocal      = 2
	persistEnterprise = 3
)

var types = map[string]uint32{"generic_password": typeGeneric, "generic_certificate": typeGenericCert, "domain_password": typeDomainPassword, "domain_certificate": typeDomainCertificate}

// Limits Windows sets on a credential.
const (
	maxBlob       = 5 * 512
	maxString     = 256
	maxUser       = 513
	maxGeneric    = 32767
	maxDomainName = 337
	maxAttrs      = 64
	maxAttrValue  = 256
)

type attr struct {
	Keyword string
	Value   []byte
}

// cred is one Credential Manager entry. For a certificate type User is the upper-case SHA-1 thumbprint;
// the Windows side marshals it. BlobKnown is false when Windows did not give the secret back.
type cred struct {
	Type      uint32
	Target    string
	User      string
	Blob      []byte
	BlobKnown bool
	Persist   uint32
	Alias     string
	Comment   string
	Attrs     []attr
}

// store is the agent account's credential store. Write and Delete change it.
type store interface {
	// Read returns nil, nil when there is no entry of that target and type.
	Read(target string, typ uint32) (*cred, error)
	// Write creates or replaces the entry; keepBlob keeps the stored secret and ignores c.Blob.
	Write(c cred, keepBlob bool) error
	Delete(target string, typ uint32) error
}

type opener func() (store, error)

func isCert(t uint32) bool   { return t == typeGenericCert || t == typeDomainCertificate }
func isDomain(t uint32) bool { return t == typeDomainPassword || t == typeDomainCertificate }

// want is what the inputs ask for; a nil pointer or slice means "leave it".
type want struct {
	present               bool
	typ                   uint32
	target                string
	user, alias, comment  *string
	secret                []byte
	secretGiven, onCreate bool
	persist               uint32
	attrs                 []attr
	attrsGiven            bool
}

// utf16le encodes text as Windows stores a password: UTF-16 little-endian, without a terminator.
func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func optional(name string, max int) (*string, error) {
	v := task.Input(name)
	if v == "" {
		return nil, nil
	}
	if err := check.Line(name, v); err != nil {
		return nil, err
	}
	if n := utf8.RuneCountInString(v); n > max {
		return nil, fmt.Errorf("the input %s has %d characters; at most %d are allowed", name, n, max)
	}
	return &v, nil
}

// parseAttrs reads keyword=value lines; keyword:base64=value takes base64 bytes.
func parseAttrs(text string) ([]attr, error) {
	var out []attr
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" {
			return nil, fmt.Errorf("the input attributes has the line %q; write keyword=value", line)
		}
		val := []byte(v)
		if base, isB64 := strings.CutSuffix(k, ":base64"); isB64 {
			b, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return nil, fmt.Errorf("the input attributes has a value for %q that is not valid base64", base)
			}
			k, val = strings.TrimSpace(base), b
		}
		switch lk := strings.ToLower(k); {
		case k == "" || check.Line("attributes", k) != nil:
			return nil, fmt.Errorf("the input attributes has the line %q; write keyword=value", line)
		case utf8.RuneCountInString(k) > maxString:
			return nil, fmt.Errorf("the input attributes has a keyword longer than %d characters", maxString)
		case len(val) > maxAttrValue:
			return nil, fmt.Errorf("the input attributes has a value for %q of %d bytes; at most %d are allowed", k, len(val), maxAttrValue)
		case seen[lk]:
			return nil, fmt.Errorf("the input attributes names the keyword %q twice", k)
		default:
			seen[lk] = true
		}
		out = append(out, attr{k, val})
	}
	if len(out) > maxAttrs {
		return nil, fmt.Errorf("the input attributes has %d attributes; at most %d are allowed", len(out), maxAttrs)
	}
	return out, nil
}

func readInputs() (want, error) {
	var w want
	// The secret is read exactly as given and masked before anything else is written.
	raw := os.Getenv("INPUT_SECRET")
	if raw != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(raw))
	}
	name, err := task.Required("name")
	if err != nil {
		return w, err
	}
	typ, err := task.Choice("type", "generic_password", "generic_certificate", "domain_password", "domain_certificate")
	if err != nil {
		return w, err
	}
	if typ == "" {
		return w, errors.New("the input type is required")
	}
	w.typ, w.target = types[typ], name
	limit := maxGeneric
	if isDomain(w.typ) {
		limit = maxDomainName
	}
	if err := check.Line("name", name); err != nil {
		return w, err
	}
	if n := utf8.RuneCountInString(name); n > limit {
		return w, fmt.Errorf("the input name has %d characters; a %s entry's name has at most %d", n, typ, limit)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return w, err
	}
	w.present = state != "absent"
	if w.user, err = optional("username", maxUser); err != nil {
		return w, err
	}
	if w.user != nil && isCert(w.typ) {
		t := strings.ToUpper(strings.ReplaceAll(*w.user, " ", ""))
		if b, err := hex.DecodeString(t); err != nil || len(b) != 20 {
			return w, fmt.Errorf("the input username is %q; for a %s entry give the certificate's SHA-1 thumbprint, 40 hex digits", *w.user, typ)
		}
		w.user = &t
	}
	if w.alias, err = optional("alias", maxString); err != nil {
		return w, err
	}
	if w.comment, err = optional("comment", maxString); err != nil {
		return w, err
	}
	format, err := task.Choice("secretFormat", "text", "base64")
	if err != nil {
		return w, err
	}
	if raw != "" {
		w.secretGiven = true
		if format == "base64" {
			if w.secret, err = base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); err != nil {
				return w, errors.New("the input secret is not valid base64, as secretFormat base64 needs")
			}
		} else {
			if !utf8.ValidString(raw) {
				return w, errors.New("the input secret is not valid UTF-8 text")
			}
			w.secret = utf16le(raw)
		}
		if len(w.secret) > maxBlob {
			return w, fmt.Errorf("the input secret is %d bytes once encoded; at most %d are allowed", len(w.secret), maxBlob)
		}
	}
	update, err := task.Choice("updateSecret", "always", "on_create")
	if err != nil {
		return w, err
	}
	w.onCreate = update == "on_create"
	switch p, err := task.Choice("persistence", "local", "enterprise"); {
	case err != nil:
		return w, err
	case p == "local":
		w.persist = persistLocal
	case p == "enterprise":
		w.persist = persistEnterprise
	}
	if text := task.Input("attributes"); text != "" {
		if w.attrs, err = parseAttrs(text); err != nil {
			return w, err
		}
		w.attrsGiven = true
	}
	return w, nil
}

func val(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sameAttrs(a, b []attr) bool {
	key := func(x attr) string { return strings.ToLower(x.Keyword) + "\x00" + x.Keyword + "\x00" + string(x.Value) }
	ka, kb := make([]string, len(a)), make([]string, len(b))
	for i, x := range a {
		ka[i] = key(x)
	}
	for i, x := range b {
		kb[i] = key(x)
	}
	slices.Sort(ka)
	slices.Sort(kb)
	return slices.Equal(ka, kb)
}

func run(r *task.Run, open opener) error {
	w, err := readInputs()
	if err != nil {
		return err
	}
	s, err := open()
	if err != nil {
		return err
	}
	cur, err := s.Read(w.target, w.typ)
	if err != nil {
		return err
	}
	what := fmt.Sprintf("the credential %s", w.target)
	if !w.present {
		if cur == nil {
			task.Log("There is no credential %s of this type", w.target)
			return nil
		}
		return r.Change("delete "+what, func() error { return s.Delete(w.target, w.typ) })
	}
	if cur == nil {
		if isDomain(w.typ) && w.user == nil {
			return fmt.Errorf("the credential %s does not exist and creating a Windows (domain) entry needs the input username", w.target)
		}
		c := cred{Type: w.typ, Target: w.target, User: val(w.user), Blob: w.secret, BlobKnown: true, Persist: w.persist, Alias: val(w.alias), Comment: val(w.comment), Attrs: w.attrs}
		if c.Persist == 0 {
			c.Persist = persistLocal
		}
		return r.Change("create "+what, func() error { return s.Write(c, false) })
	}
	next := *cur
	var diffs []string
	field := func(label string, p *string, v *string) {
		if v != nil && *p != *v {
			diffs = append(diffs, fmt.Sprintf("%s %q to %q", label, *p, *v))
			*p = *v
		}
	}
	field("the user name from", &next.User, w.user)
	field("the alias from", &next.Alias, w.alias)
	field("the comment from", &next.Comment, w.comment)
	if w.persist != 0 && next.Persist != w.persist {
		diffs = append(diffs, "the persistence")
		next.Persist = w.persist
	}
	if w.attrsGiven && !sameAttrs(next.Attrs, w.attrs) {
		diffs = append(diffs, "the attributes")
		next.Attrs = w.attrs
	}
	newSecret := false
	switch {
	case !w.secretGiven:
	case w.onCreate:
		task.Log("The credential %s exists; its secret is kept, as updateSecret is on_create", w.target)
	case !cur.BlobKnown:
		task.Log("Windows does not give the secret of %s back, so it is written again", w.target)
		newSecret = true
	case !bytes.Equal(cur.Blob, w.secret):
		newSecret = true
	}
	if newSecret {
		diffs = append(diffs, "the secret")
		next.Blob, next.BlobKnown = w.secret, true
	}
	if len(diffs) == 0 {
		task.Log("The credential %s is already as wanted", w.target)
		return nil
	}
	return r.Change("change "+strings.Join(diffs, ", ")+" of "+what, func() error { return s.Write(next, !newSecret) })
}
