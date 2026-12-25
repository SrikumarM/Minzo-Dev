// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// stored is one certificate of a store as Windows gives it: its DER bytes and the store's properties of it.
type stored struct {
	DER                    []byte
	FriendlyName           string
	HasPrivateKey, Archive bool
}

// system reads a certificate store. A store that does not exist reads as empty.
type system interface {
	Read(location, name string) ([]stored, error)
}

// info is one certificate in the result. The fields that come from an extension are left out when the
// certificate has none.
type info struct {
	Thumbprint           string      `json:"thumbprint"`
	Subject              string      `json:"subject"`
	Issuer               string      `json:"issuer"`
	IssuedTo             string      `json:"issuedTo"`
	IssuedBy             string      `json:"issuedBy"`
	FriendlyName         string      `json:"friendlyName"`
	HasPrivateKey        bool        `json:"hasPrivateKey"`
	Archived             bool        `json:"archived"`
	SerialNumber         string      `json:"serialNumber"`
	Version              int         `json:"version"`
	SignatureAlgorithm   string      `json:"signatureAlgorithm"`
	ValidFrom            float64     `json:"validFrom"`
	ValidFromIso8601     string      `json:"validFromIso8601"`
	ValidTo              float64     `json:"validTo"`
	ValidToIso8601       string      `json:"validToIso8601"`
	DNSNames             []string    `json:"dnsNames"`
	PublicKey            string      `json:"publicKey"`
	CertData             string      `json:"certData"`
	Extensions           []extension `json:"extensions"`
	IntendedPurposes     []string    `json:"intendedPurposes,omitempty"`
	KeyUsages            []string    `json:"keyUsages,omitempty"`
	IsCA                 *bool       `json:"isCa,omitempty"`
	PathLengthConstraint *int        `json:"pathLengthConstraint,omitempty"`
	SKI                  string      `json:"ski,omitempty"`
	ParseError           string      `json:"parseError,omitempty"`
}

type extension struct {
	OID      string `json:"oid"`
	Critical bool   `json:"critical"`
	Value    string `json:"value"` // base64 of the extension's DER value
}

type inputs struct {
	thumb          string // upper-case hex, "" for every certificate
	location, name string
}

func readInputs() (in inputs, err error) {
	if t := task.Input("thumbprint"); t != "" {
		// Spaces, colons and the invisible marks a copy from the certificate dialog brings are dropped (as WinCertificate does).
		s := strings.Map(func(r rune) rune {
			switch r {
			case ' ', ':', '\u200e', '\u200f', '\ufeff':
				return -1
			}
			return r
		}, t)
		if b, err := hex.DecodeString(s); err != nil || len(b) != sha1.Size {
			return in, fmt.Errorf("the input thumbprint is %q; give the 40 hex characters of the SHA-1 thumbprint", t)
		}
		in.thumb = strings.ToUpper(s)
	}
	if in.location, err = task.Choice("storeLocation", "LocalMachine", "CurrentUser"); err != nil {
		return in, err
	}
	if in.location == "" {
		in.location = "LocalMachine"
	}
	if in.name = task.Input("storeName"); in.name == "" {
		in.name = "My"
	}
	if err := check.Line("storeName", in.name); err != nil {
		return in, err
	}
	if strings.ContainsAny(in.name, `\/`) || len(in.name) > 128 {
		return in, fmt.Errorf("the input storeName is %q; a store name, such as My or Root, has no \\ or / and at most 128 characters", in.name)
	}
	return in, nil
}

func run(s system) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	all, err := s.Read(in.location, in.name)
	if err != nil {
		return err
	}
	certs := []info{}
	for _, c := range all {
		ci := describe(c)
		if in.thumb == "" || ci.Thumbprint == in.thumb {
			certs = append(certs, ci)
		}
	}
	slices.SortFunc(certs, func(a, b info) int { return strings.Compare(a.Thumbprint, b.Thumbprint) })
	task.Log(`Found %d certificates in %s\%s`, len(certs), in.location, in.name)
	exists := len(certs) > 0
	return infoout.Write("WinCertificateInfo", map[string]any{"exists": exists, "certificates": certs},
		map[string]string{"exists": strconv.FormatBool(exists), "count": strconv.Itoa(len(certs))})
}

var keyUsages = []string{"DigitalSignature", "NonRepudiation", "KeyEncipherment", "DataEncipherment", "KeyAgreement",
	"KeyCertSign", "CrlSign", "EncipherOnly", "DecipherOnly"}

var extKeyUsages = map[x509.ExtKeyUsage]string{x509.ExtKeyUsageAny: "Any Purpose", x509.ExtKeyUsageServerAuth: "Server Authentication",
	x509.ExtKeyUsageClientAuth: "Client Authentication", x509.ExtKeyUsageCodeSigning: "Code Signing",
	x509.ExtKeyUsageEmailProtection: "Secure Email", x509.ExtKeyUsageIPSECEndSystem: "IP security end system",
	x509.ExtKeyUsageIPSECTunnel: "IP security tunnel termination", x509.ExtKeyUsageIPSECUser: "IP security user",
	x509.ExtKeyUsageTimeStamping: "Time Stamping", x509.ExtKeyUsageOCSPSigning: "OCSP Signing",
	x509.ExtKeyUsageMicrosoftServerGatedCrypto: "Microsoft Server Gated Crypto", x509.ExtKeyUsageNetscapeServerGatedCrypto: "Netscape Server Gated Crypto",
	x509.ExtKeyUsageMicrosoftCommercialCodeSigning: "Microsoft Commercial Code Signing", x509.ExtKeyUsageMicrosoftKernelCodeSigning: "Microsoft Kernel Code Signing"}

var (
	oidEKU              = asn1.ObjectIdentifier{2, 5, 29, 37}
	oidKeyUsage         = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidBasicConstraints = asn1.ObjectIdentifier{2, 5, 29, 19}
)

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// describe reads c. A certificate Go cannot parse, such as an old root with a negative serial number,
// keeps its thumbprint, data and store properties, with the reason in parseError.
func describe(c stored) info {
	sum := sha1.Sum(c.DER)
	in := info{Thumbprint: strings.ToUpper(hex.EncodeToString(sum[:])), FriendlyName: c.FriendlyName, HasPrivateKey: c.HasPrivateKey,
		Archived: c.Archive, CertData: base64.StdEncoding.EncodeToString(c.DER), DNSNames: []string{}, Extensions: []extension{}}
	x, err := x509.ParseCertificate(c.DER)
	if err != nil {
		in.ParseError = err.Error()
		return in
	}
	in.Subject, in.Issuer = x.Subject.String(), x.Issuer.String()
	in.IssuedTo, in.IssuedBy = simpleName(x.Subject), simpleName(x.Issuer)
	in.SerialNumber = strings.ToUpper(hex.EncodeToString(x.SerialNumber.Bytes()))
	in.Version, in.SignatureAlgorithm = x.Version, x.SignatureAlgorithm.String()
	in.ValidFrom, in.ValidFromIso8601 = float64(x.NotBefore.Unix()), iso(x.NotBefore)
	in.ValidTo, in.ValidToIso8601 = float64(x.NotAfter.Unix()), iso(x.NotAfter)
	in.DNSNames = append(in.DNSNames, x.DNSNames...)
	var spki struct {
		Algorithm pkix.AlgorithmIdentifier
		Key       asn1.BitString
	}
	if _, err := asn1.Unmarshal(x.RawSubjectPublicKeyInfo, &spki); err == nil {
		in.PublicKey = base64.StdEncoding.EncodeToString(spki.Key.Bytes)
	}
	for _, e := range x.Extensions {
		in.Extensions = append(in.Extensions, extension{e.Id.String(), e.Critical, base64.StdEncoding.EncodeToString(e.Value)})
		switch {
		case e.Id.Equal(oidEKU):
			in.IntendedPurposes = []string{}
			for _, u := range x.ExtKeyUsage {
				if n, ok := extKeyUsages[u]; ok {
					in.IntendedPurposes = append(in.IntendedPurposes, n)
				}
			}
			for _, o := range x.UnknownExtKeyUsage {
				in.IntendedPurposes = append(in.IntendedPurposes, o.String())
			}
		case e.Id.Equal(oidKeyUsage):
			in.KeyUsages = []string{}
			for i, n := range keyUsages {
				if x.KeyUsage&(1<<i) != 0 {
					in.KeyUsages = append(in.KeyUsages, n)
				}
			}
		case e.Id.Equal(oidBasicConstraints):
			ca := x.IsCA
			in.IsCA = &ca
			if x.MaxPathLen > 0 || x.MaxPathLenZero {
				n := max(x.MaxPathLen, 0)
				in.PathLengthConstraint = &n
			}
		}
	}
	if len(x.SubjectKeyId) > 0 {
		in.SKI = strings.ToUpper(hex.EncodeToString(x.SubjectKeyId))
	}
	return in
}

// simpleName is the common name, else the first organization unit, organization or e-mail, else the whole name.
func simpleName(n pkix.Name) string {
	if n.CommonName != "" {
		return n.CommonName
	}
	for _, l := range [][]string{n.OrganizationalUnit, n.Organization} {
		if len(l) > 0 {
			return l[0]
		}
	}
	for _, a := range n.Names {
		if a.Type.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}) {
			return fmt.Sprint(a.Value)
		}
	}
	return n.String()
}
