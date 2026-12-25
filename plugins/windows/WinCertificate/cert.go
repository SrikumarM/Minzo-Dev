// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	precheck "minzo.dev/plugins/windows/internal/ready"
)

// maxFile caps the certificate file read; a pfx with a long chain is a few tens of KB.
const maxFile = 1 << 20

// pfxCert is one certificate of a pfx file: its DER and whether the file holds its private key.
type pfxCert struct {
	DER    []byte
	HasKey bool
}

// system is the part of Windows the task uses; tests replace it with a fake.
type system interface {
	// ReadPFX decodes a pfx in memory only, keeping none of its keys on the machine.
	ReadPFX(data []byte, password string) ([]pfxCert, error)
	// Open opens a system store such as LocalMachine\My, or with location Service a service's store such as
	// W3SVC\My; write asks for the rights to change it.
	Open(location, name string, write bool) (store, error)
}

// store is one opened certificate store. Thumbprints are the 20 bytes of the SHA-1 of the DER.
type store interface {
	// Find reports whether the certificate is in the store, and whether a private key is linked to it.
	Find(thumb []byte) (found, hasKey bool, err error)
	AddCert(der []byte) error
	// ImportPFX imports the certificate thumb of the pfx with its private key, kept in the machine's key store
	// when machineKey is true, else in the agent user's.
	ImportPFX(data []byte, password string, thumb []byte, exportable, machineKey bool) error
	Delete(thumb []byte) error
	Close()
}

var pfxExt = map[string]bool{".pfx": true, ".p12": true}
var certExt = map[string]bool{".cer": true, ".crt": true, ".pem": true}

// inputs are the checked inputs of one run.
type inputs struct {
	path, password    string
	thumb             []byte // nil when the thumbprint input is empty
	location, name    string // location Service: name is <service>\<store>
	exportable, isPFX bool
	present           bool
	machineKey        bool
	fileType          string // auto, der, pem or pkcs12
}

// checkService accepts a Windows service's short name, as sc.exe and the Services console list it.
func checkService(v string) error {
	if v == "" || len(v) > 256 || strings.ContainsAny(v, `\/`) || strings.HasPrefix(v, "-") || check.Line("serviceName", v) != nil {
		return fmt.Errorf("the input serviceName is %q; give the short name of a service, such as W3SVC, at most 256 characters, without \\ or /", v)
	}
	return nil
}

// readInputs checks every input; it reads no file and opens no store.
func readInputs() (inputs, error) {
	var in inputs
	// The password is read exactly as given and masked before anything else is written.
	in.password = os.Getenv("INPUT_PASSWORD")
	if in.password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(in.password))
	}
	if err := checkPassword(in.password); err != nil {
		return in, err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return in, err
	}
	in.present = state != "absent"
	if in.location, err = task.Choice("storeLocation", "LocalMachine", "CurrentUser"); err != nil {
		return in, err
	}
	if in.location == "" {
		in.location = "LocalMachine"
	}
	if in.name, err = task.Choice("storeName", "My", "Root", "CA", "TrustedPeople", "TrustedPublisher", "WebHosting"); err != nil {
		return in, err
	}
	if in.name == "" {
		in.name = "My"
	}
	storeType, err := task.Choice("storeType", "system", "service")
	if err != nil {
		return in, err
	}
	svc := task.Input("serviceName")
	switch {
	case storeType == "service" && in.location != "LocalMachine":
		return in, fmt.Errorf("the input storeLocation %s does not go with storeType service: a service's store is on the machine", in.location)
	case storeType == "service":
		if err := checkService(svc); err != nil {
			return in, err
		}
		in.location, in.name = "Service", svc+`\`+in.name
	case svc != "":
		return in, fmt.Errorf("the input serviceName needs storeType service")
	}
	keyStorage, err := task.Choice("keyStorage", "default", "machine", "user")
	if err != nil {
		return in, err
	}
	in.machineKey = keyStorage == "machine" || (keyStorage == "" || keyStorage == "default") && in.location != "CurrentUser"
	if in.fileType, err = task.Choice("fileType", "auto", "der", "pem", "pkcs12"); err != nil {
		return in, err
	}
	if in.fileType == "" {
		in.fileType = "auto"
	}
	if in.exportable, _, err = task.Bool("keyExportable"); err != nil {
		return in, err
	}
	if t := task.Input("thumbprint"); t != "" {
		if in.thumb, err = parseThumbprint(t); err != nil {
			return in, err
		}
	}
	in.path = task.Input("path")
	if in.path != "" {
		if err := check.Path("path", in.path); err != nil {
			return in, err
		}
		ext := strings.ToLower(filepath.Ext(in.path))
		if in.fileType == "auto" && !pfxExt[ext] && !certExt[ext] {
			return in, fmt.Errorf("the input path is %q; give a .pfx, .p12, .cer, .crt or .pem file, or set the input fileType", in.path)
		}
		in.isPFX = pfxExt[ext] && in.fileType == "auto" || in.fileType == "pkcs12"
	}
	switch {
	case in.present && in.path == "":
		return in, fmt.Errorf("the input path is required for the state present: give the certificate file to import")
	case !in.present && in.path == "" && in.thumb == nil:
		return in, fmt.Errorf("the state absent needs the input thumbprint or path, to know which certificate to remove")
	case in.password != "" && !in.isPFX:
		return in, fmt.Errorf("the input password applies only to a .pfx or .p12 file given in path")
	case in.exportable && (!in.isPFX || !in.present):
		return in, fmt.Errorf("the input keyExportable applies only to importing a .pfx or .p12 file with the state present")
	case keyStorage != "" && keyStorage != "default" && (!in.isPFX || !in.present):
		return in, fmt.Errorf("the input keyStorage applies only to importing a .pfx or .p12 file with the state present")
	case in.fileType != "auto" && in.path == "":
		return in, fmt.Errorf("the input fileType needs the input path")
	}
	return in, nil
}

// checkPassword refuses a NUL, which would cut the password short in the Windows call. The agent
// cannot pass one in an environment variable; this guards the call all the same.
func checkPassword(pw string) error {
	if strings.ContainsRune(pw, 0) {
		return fmt.Errorf("the input password holds a NUL character")
	}
	return nil
}

// parseThumbprint accepts 40 hex characters, with spaces or colons between them as the Windows
// certificate dialog shows them, and the invisible direction marks a copy from that dialog brings.
func parseThumbprint(t string) ([]byte, error) {
	s := strings.Map(func(r rune) rune {
		switch r {
		case ' ', ':', '\u200e', '\u200f', '\ufeff':
			return -1
		}
		return r
	}, t)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha1.Size {
		return nil, fmt.Errorf("the input thumbprint is %q; give the 40 hex characters of the SHA-1 thumbprint", t)
	}
	return b, nil
}

// thumbOf is the SHA-1 thumbprint of a DER certificate, the value Windows shows and finds by.
func thumbOf(der []byte) []byte { s := sha1.Sum(der); return s[:] }

func showThumb(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }

// readFile reads the certificate file, refusing a folder, an empty file or one over maxFile.
func readFile(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("the input path: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("the input path: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the input path %s is not a file", p)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("the input path: %w", err)
	case len(data) == 0:
		return nil, fmt.Errorf("the input path %s is an empty file", p)
	case len(data) > maxFile:
		return nil, fmt.Errorf("the input path %s is over %d bytes, too big for a certificate file", p, maxFile)
	}
	return data, nil
}

// parseCertFile reads one certificate from a DER or PEM file; fileType der or pem allows that one only.
func parseCertFile(p, fileType string, data []byte) (*x509.Certificate, error) {
	isPEM := bytes.Contains(data, []byte("-----BEGIN"))
	if fileType == "der" && isPEM || fileType == "pem" && !isPEM {
		return nil, fmt.Errorf("the input path %s is not a %s file, as the input fileType says", p, strings.ToUpper(fileType))
	}
	if !isPEM {
		c, err := x509.ParseCertificate(data)
		if err != nil {
			return nil, fmt.Errorf("the input path %s is not a DER or PEM certificate: %v", p, err)
		}
		return c, nil
	}
	var ders [][]byte
	key := false
	for rest := data; ; {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			break
		}
		switch {
		case b.Type == "CERTIFICATE":
			ders = append(ders, b.Bytes)
		case strings.HasSuffix(b.Type, "PRIVATE KEY"):
			key = true
		}
	}
	if len(ders) != 1 {
		return nil, fmt.Errorf("the input path %s holds %d PEM certificates; give a file with exactly one", p, len(ders))
	}
	c, err := x509.ParseCertificate(ders[0])
	if err != nil {
		return nil, fmt.Errorf("the input path %s does not hold a valid certificate: %v", p, err)
	}
	if key {
		task.Warning("the file " + p + " also holds a private key, which is not imported: use a .pfx file to import a certificate with its key")
	}
	return c, nil
}

// pickLeaf chooses the certificate of a pfx to import: the one with the private key, else the only
// certificate, else the one certificate that issued none of the others.
func pickLeaf(p string, certs []pfxCert) (*x509.Certificate, bool, error) {
	if len(certs) == 0 {
		return nil, false, fmt.Errorf("the pfx file %s holds no certificate", p)
	}
	parsed := make([]*x509.Certificate, len(certs))
	var keyed []int
	for i, c := range certs {
		x, err := x509.ParseCertificate(c.DER)
		if err != nil {
			return nil, false, fmt.Errorf("the pfx file %s holds a certificate that cannot be read: %v", p, err)
		}
		parsed[i] = x
		if c.HasKey {
			keyed = append(keyed, i)
		}
	}
	switch {
	case len(keyed) == 1:
		return parsed[keyed[0]], true, nil
	case len(keyed) > 1:
		return nil, false, fmt.Errorf("the pfx file %s holds %d certificates with private keys; this task imports one, so give a pfx with a single key", p, len(keyed))
	case len(parsed) == 1:
		return parsed[0], false, nil
	}
	var leaves []int
	for i, c := range parsed {
		issuer := false
		for j, o := range parsed {
			if i != j && bytes.Equal(o.RawIssuer, c.RawSubject) {
				issuer = true
			}
		}
		if !issuer {
			leaves = append(leaves, i)
		}
	}
	if len(leaves) != 1 {
		return nil, false, fmt.Errorf("the pfx file %s holds %d certificates and no private key, so the one to import is not clear; give a .cer file instead", p, len(parsed))
	}
	return parsed[leaves[0]], false, nil
}

func run(r *task.Run, sys system) error {
	in, err := readInputs()
	if err != nil {
		return err
	}

	// Find which certificate the run is about, from the file or else the thumbprint.
	var cert *x509.Certificate
	var data []byte
	hasKey, others := false, 0
	thumb := in.thumb
	if in.path != "" {
		if data, err = readFile(in.path); err != nil {
			return err
		}
		if in.isPFX {
			certs, err := sys.ReadPFX(data, in.password)
			if err != nil {
				return err
			}
			if cert, hasKey, err = pickLeaf(in.path, certs); err != nil {
				return fmt.Errorf("the input path: %w", err)
			}
			others = len(certs) - 1
		} else if cert, err = parseCertFile(in.path, in.fileType, data); err != nil {
			return err
		}
		ft := thumbOf(cert.Raw)
		if thumb != nil && !bytes.Equal(thumb, ft) {
			return fmt.Errorf("the input thumbprint %s does not match the certificate in %s, whose thumbprint is %s", showThumb(thumb), in.path, showThumb(ft))
		}
		thumb = ft
	}
	label := "the certificate " + showThumb(thumb)
	if cert != nil {
		label = fmt.Sprintf("the certificate %q (%s)", cert.Subject.String(), showThumb(thumb))
		if in.present && time.Now().After(cert.NotAfter) {
			task.Warning(fmt.Sprintf("%s expired on %s", label, cert.NotAfter.UTC().Format("2006-01-02")))
		}
	}
	if err := apply(r, sys, in, thumb, label, cert, data, hasKey, others); err != nil {
		return err
	}
	task.SetOutput("thumbprint", showThumb(thumb))
	return nil
}

// apply brings the store to the wanted state for the certificate thumb.
func apply(r *task.Run, sys system, in inputs, thumb []byte, label string, cert *x509.Certificate, data []byte, hasKey bool, others int) error {
	where := in.location + `\` + in.name
	s, err := sys.Open(in.location, in.name, false)
	if err != nil {
		return err
	}
	found, storeKey, err := s.Find(thumb)
	s.Close()
	if err != nil {
		return err
	}
	// Each change opens the store for writing only then, so a run with nothing to change needs read rights only.
	// The open comes before the change counts, so a refused one reports no change.
	change := func(what string, do func(store) error) error {
		var w store
		ready := func() (err error) {
			w, err = sys.Open(in.location, in.name, true)
			return err
		}
		return precheck.Change(r, what, ready, func() error {
			defer w.Close()
			return do(w)
		})
	}

	if !in.present {
		if !found {
			task.Log("%s is not in %s", label, where)
			return nil
		}
		return change("remove "+label+" from "+where, func(w store) error { return w.Delete(thumb) })
	}
	if found {
		task.Log("%s is already in %s", label, where)
		if hasKey && !storeKey {
			task.Warning(fmt.Sprintf("%s is in %s without its private key; this task keeps it so: remove it first (state absent) to import the key", label, where))
		}
		return nil
	}
	if others > 0 {
		task.Warning(fmt.Sprintf("the pfx file holds %d more certificates, such as its chain; only %s is imported", others, label))
	}
	if hasKey {
		return change("import "+label+" with its private key into "+where, func(w store) error {
			return w.ImportPFX(data, in.password, thumb, in.exportable, in.machineKey)
		})
	}
	return change("import "+label+" into "+where, func(w store) error { return w.AddCert(cert.Raw) })
}
