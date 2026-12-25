// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

var (
	start = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	end   = time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
)

// makeCerts returns a self-signed CA and a server certificate it signed.
func makeCerts(t *testing.T) (ca, leaf []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caT := &x509.Certificate{SerialNumber: big.NewInt(0x1a2b), Subject: pkix.Name{CommonName: "Minzo Test CA", Organization: []string{"Minzo"}},
		NotBefore: start, NotAfter: end, IsCA: true, BasicConstraintsValid: true, MaxPathLen: 1,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, SubjectKeyId: []byte{0xab, 0xcd}}
	ca, err = x509.CreateCertificate(rand.Reader, caT, caT, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leafT := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{OrganizationalUnit: []string{"mztest unit"}},
		NotBefore: start, NotAfter: end, DNSNames: []string{"mztest.local", "www.mztest.local"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, UnknownExtKeyUsage: []asn1.ObjectIdentifier{{1, 2, 3, 4}}}
	parent, _ := x509.ParseCertificate(ca)
	leaf, err = x509.CreateCertificate(rand.Reader, leafT, parent, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return ca, leaf
}

func thumb(der []byte) string { s := sha1.Sum(der); return strings.ToUpper(hex.EncodeToString(s[:])) }

type fake struct {
	certs []stored
	err   error
	calls []string
}

func (f *fake) Read(location, name string) ([]stored, error) {
	f.calls = append(f.calls, "Read "+location+`\`+name)
	return f.certs, f.err
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, []info, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range inputs {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		}
	}
	var res struct {
		Exists       bool   `json:"exists"`
		Certificates []info `json:"certificates"`
	}
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
	}
	return outs, out.String(), res.Certificates, err
}

func TestDescribe(t *testing.T) {
	ca, leaf := makeCerts(t)
	f := &fake{certs: []stored{{DER: leaf, FriendlyName: "mztest site", HasPrivateKey: true}, {DER: ca, Archive: true}}}
	outs, log, certs, err := runWith(t, f, nil)
	if err != nil || len(certs) != 2 {
		t.Fatal(certs, err)
	}
	if f.calls[0] != `Read LocalMachine\My` || !strings.Contains(log, `Found 2 certificates in LocalMachine\My`) {
		t.Fatalf("calls %q log %q", f.calls, log)
	}
	if outs["exists"] != "true" || outs["count"] != "2" || outs["json"] == "" {
		t.Fatalf("outputs %v", outs)
	}
	if certs[0].Thumbprint > certs[1].Thumbprint {
		t.Fatal("not sorted by thumbprint")
	}
	byThumb := map[string]info{certs[0].Thumbprint: certs[0], certs[1].Thumbprint: certs[1]}
	c := byThumb[thumb(ca)]
	if c.IssuedTo != "Minzo Test CA" || c.IssuedBy != "Minzo Test CA" || c.Subject != "CN=Minzo Test CA,O=Minzo" || c.SerialNumber != "1A2B" ||
		!c.Archived || c.HasPrivateKey || c.Version != 3 || c.SignatureAlgorithm != "ECDSA-SHA256" || c.SKI != "ABCD" {
		t.Fatalf("CA %+v", c)
	}
	if c.IsCA == nil || !*c.IsCA || c.PathLengthConstraint == nil || *c.PathLengthConstraint != 1 || strings.Join(c.KeyUsages, ",") != "KeyCertSign,CrlSign" || c.IntendedPurposes != nil {
		t.Fatalf("CA extensions %+v", c)
	}
	if c.ValidFrom != float64(start.Unix()) || c.ValidFromIso8601 != "2026-01-02T03:04:05Z" || c.ValidToIso8601 != "2027-01-02T03:04:05Z" {
		t.Fatalf("CA dates %+v", c)
	}
	if b, _ := base64.StdEncoding.DecodeString(c.CertData); !bytes.Equal(b, ca) || len(c.PublicKey) == 0 {
		t.Fatal("certData or publicKey")
	}
	l := byThumb[thumb(leaf)]
	if l.IssuedTo != "mztest unit" || l.FriendlyName != "mztest site" || !l.HasPrivateKey || strings.Join(l.DNSNames, ",") != "mztest.local,www.mztest.local" {
		t.Fatalf("leaf %+v", l)
	}
	if strings.Join(l.IntendedPurposes, ",") != "Server Authentication,1.2.3.4" || l.IsCA != nil || l.KeyUsages != nil || len(l.Extensions) == 0 {
		t.Fatalf("leaf extensions %+v", l)
	}
}

func TestThumbprint(t *testing.T) {
	ca, leaf := makeCerts(t)
	lower := strings.ToLower(thumb(leaf))
	spaced := "\u200e" + strings.Join(strings.SplitAfterN(lower, "", 40), " ")
	for _, tp := range []string{thumb(leaf), lower, spaced} {
		outs, _, certs, err := runWith(t, &fake{certs: []stored{{DER: ca}, {DER: leaf}}}, map[string]string{"thumbprint": tp})
		if err != nil || len(certs) != 1 || certs[0].Thumbprint != thumb(leaf) || outs["exists"] != "true" {
			t.Fatalf("%q: %v %v %v", tp, certs, outs, err)
		}
	}
	outs, _, certs, err := runWith(t, &fake{certs: []stored{{DER: ca}}}, map[string]string{"thumbprint": thumb(leaf), "storeLocation": "currentuser", "storeName": "Root"})
	if err != nil || len(certs) != 0 || outs["exists"] != "false" || outs["count"] != "0" {
		t.Fatalf("absent: %v %v %v", certs, outs, err)
	}
}

func TestStoreNames(t *testing.T) {
	for _, tc := range []struct{ loc, name, want string }{
		{"", "", `Read LocalMachine\My`},
		{"CurrentUser", "Root", `Read CurrentUser\Root`},
		{"localmachine", "WebHosting", `Read LocalMachine\WebHosting`},
		{"", "Remote Desktop", `Read LocalMachine\Remote Desktop`},
	} {
		f := &fake{}
		if _, _, _, err := runWith(t, f, map[string]string{"storeLocation": tc.loc, "storeName": tc.name}); err != nil || f.calls[0] != tc.want {
			t.Errorf("%v: %q %v", tc, f.calls, err)
		}
	}
}

func TestUnparsable(t *testing.T) {
	junk := []byte{0x30, 0x03, 0x02, 0x01, 0x01}
	_, _, certs, err := runWith(t, &fake{certs: []stored{{DER: junk, FriendlyName: "old"}}}, nil)
	if err != nil || len(certs) != 1 || certs[0].ParseError == "" || certs[0].Thumbprint != thumb(junk) || certs[0].FriendlyName != "old" {
		t.Fatal(certs, err)
	}
}

func TestReadError(t *testing.T) {
	outs, _, _, err := runWith(t, &fake{err: errors.New(`open the store LocalMachine\My: Access is denied.`)}, nil)
	if err == nil || len(outs) != 0 {
		t.Fatal(err, outs)
	}
}
