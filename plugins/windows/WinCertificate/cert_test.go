// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fakeSys holds stores by location\name, each a map of upper-case thumbprint to whether its key is linked.
// pfx maps a pfx file's content to the certificates it holds; pfxPassword is the one that opens them all.
type fakeSys struct {
	stores      map[string]map[string]bool
	pfx         map[string][]pfxCert
	pfxPassword string
	opens       []string
	calls       []string // the changing calls only
	failOpen    error
	violation   bool // a change on a store opened read-only
}

func newFake() *fakeSys {
	return &fakeSys{stores: map[string]map[string]bool{}, pfx: map[string][]pfxCert{}}
}

func (f *fakeSys) ReadPFX(data []byte, password string) ([]pfxCert, error) {
	certs, ok := f.pfx[string(data)]
	if !ok {
		return nil, errors.New("the input path does not hold a pfx file Windows can read")
	}
	if password != f.pfxPassword {
		return nil, errors.New("the input password does not open the pfx file given in path")
	}
	return certs, nil
}

func (f *fakeSys) Open(location, name string, write bool) (store, error) {
	f.opens = append(f.opens, location+`\`+name+map[bool]string{true: " write", false: " read"}[write])
	if f.failOpen != nil && write {
		return nil, f.failOpen
	}
	key := location + `\` + name
	if f.stores[key] == nil {
		f.stores[key] = map[string]bool{}
	}
	return &fakeStore{f: f, certs: f.stores[key], write: write, machine: location != "CurrentUser"}, nil
}

type fakeStore struct {
	f       *fakeSys
	certs   map[string]bool
	write   bool
	machine bool // the store's default key store is the machine's
}

func (s *fakeStore) Find(thumb []byte) (bool, bool, error) {
	k, ok := s.certs[showThumb(thumb)]
	return ok, k, nil
}
func (s *fakeStore) record(c string) error {
	if !s.write {
		s.f.violation = true
		return errors.New("changed a store opened read-only")
	}
	s.f.calls = append(s.f.calls, c)
	return nil
}
func (s *fakeStore) AddCert(der []byte) error {
	s.certs[showThumb(thumbOf(der))] = false
	return s.record("add " + showThumb(thumbOf(der)))
}
func (s *fakeStore) ImportPFX(data []byte, password string, thumb []byte, exportable, machineKey bool) error {
	s.certs[showThumb(thumb)] = true
	keys := ""
	if machineKey != s.machine {
		keys = map[bool]string{true: " machine-key", false: " user-key"}[machineKey]
	}
	return s.record("import " + showThumb(thumb) + map[bool]string{true: " exportable", false: ""}[exportable] + keys)
}
func (s *fakeStore) Delete(thumb []byte) error {
	delete(s.certs, showThumb(thumb))
	return s.record("delete " + showThumb(thumb))
}
func (s *fakeStore) Close() {}

// fixtureThumb is the SHA-1 fingerprint `openssl x509 -fingerprint -sha1` gives for testdata/test.pem,
// a throwaway self-signed certificate (its key was not kept).
const fixtureThumb = "4880D27F982B6951B60A10653E730B586EB76F79"

func fixturePEM(t testing.TB) string {
	p, err := filepath.Abs(filepath.Join("testdata", "test.pem"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// fixtureCer writes the fixture as DER to a .cer file in a temporary folder.
func fixtureCer(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(fixturePEM(t))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := pem.Decode(data)
	if b == nil {
		t.Fatal("testdata/test.pem holds no PEM block")
	}
	return write(t, t.TempDir(), "test.cer", b.Bytes)
}

// makeCert makes a certificate signed by parent (self-signed when parent is nil) and returns it with its key.
func makeCert(t testing.TB, cn string, ca bool, notAfter time.Time, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: notAfter, IsCA: ca, BasicConstraintsValid: true}
	if parent == nil {
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c, key
}

func write(t testing.TB, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"path", "password", "thumbprint", "storeLocation", "storeName", "keyExportable", "state",
		"storeType", "serviceName", "keyStorage", "fileType"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

// runTwice runs the task, then again on the state the first run left, which must change nothing.
func runTwice(t *testing.T, f *fakeSys, in map[string]string, checkOnly bool) (log string, changed bool, err error) {
	t.Helper()
	setInputs(t, in)
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	if err = run(r, f); err != nil {
		return out.String(), false, err
	}
	if checkOnly {
		if len(f.calls) > 0 {
			t.Errorf("checkOnly made changes: %q", f.calls)
		}
		return out.String(), r.Changed, nil
	}
	if f.violation {
		t.Error("a store opened read-only was changed")
	}
	before := len(f.calls)
	r2 := &task.Run{}
	if err := run(r2, f); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if r2.Changed || len(f.calls) != before {
		t.Errorf("second run changed %v, calls %q", r2.Changed, f.calls[before:])
	}
	return out.String(), r.Changed, nil
}

func TestFixtureThumbprint(t *testing.T) {
	for _, p := range []string{fixtureCer(t), fixturePEM(t)} {
		name := filepath.Base(p)
		data, err := readFile(p)
		if err != nil {
			t.Fatal(err)
		}
		c, err := parseCertFile(p, "auto", data)
		if err != nil {
			t.Fatal(err)
		}
		if got := showThumb(thumbOf(c.Raw)); got != fixtureThumb {
			t.Errorf("%s: thumbprint %s, openssl says %s", name, got, fixtureThumb)
		}
	}
}

func TestImportCer(t *testing.T) {
	cer := fixtureCer(t)
	for _, checkOnly := range []bool{false, true} {
		f := newFake()
		log, changed, err := runTwice(t, f, map[string]string{"path": cer, "storeLocation": "CurrentUser", "storeName": "Root"}, checkOnly)
		if err != nil || !changed {
			t.Fatalf("checkOnly %v: changed %v err %v", checkOnly, changed, err)
		}
		if checkOnly {
			if !strings.Contains(log, `Would import the certificate "CN=Minzo test certificate" (`+fixtureThumb+`) into CurrentUser\Root`) {
				t.Errorf("log: %s", log)
			}
			if len(f.stores[`CurrentUser\Root`]) != 0 || strings.Contains(strings.Join(f.opens, ","), "write") {
				t.Errorf("checkOnly opened for write or changed: %q", f.opens)
			}
			continue
		}
		if strings.Join(f.calls, "|") != "add "+fixtureThumb {
			t.Errorf("calls %q", f.calls)
		}
		if !strings.Contains(log, "##mz[task.setvariable variable=thumbprint;isOutput=true]"+fixtureThumb) {
			t.Errorf("no thumbprint output: %s", log)
		}
	}
}

func TestAlreadyPresent(t *testing.T) {
	pemPath := fixturePEM(t)
	f := newFake()
	f.stores[`LocalMachine\My`] = map[string]bool{fixtureThumb: false}
	log, changed, err := runTwice(t, f, map[string]string{"path": pemPath, "thumbprint": strings.ToLower(fixtureThumb)}, false)
	if err != nil || changed || len(f.calls) > 0 {
		t.Fatalf("changed %v err %v calls %q", changed, err, f.calls)
	}
	if !strings.Contains(log, `is already in LocalMachine\My`) {
		t.Errorf("log: %s", log)
	}
	// Nothing to change: the store was never opened for writing, so no administrator rights were needed.
	if strings.Contains(strings.Join(f.opens, ","), "write") {
		t.Errorf("opens %q", f.opens)
	}
}

func pfxFixture(t *testing.T, f *fakeSys, password string, certs ...pfxCert) string {
	t.Helper()
	data := []byte("pfx-" + t.Name())
	f.pfx[string(data)] = certs
	f.pfxPassword = password
	return write(t, t.TempDir(), "site.pfx", data)
}

func TestImportPFX(t *testing.T) {
	ca, caKey := makeCert(t, "Minzo CA", true, time.Now().Add(time.Hour), nil, nil)
	leaf, _ := makeCert(t, "minzo.test", false, time.Now().Add(time.Hour), ca, caKey)
	lt := showThumb(thumbOf(leaf.Raw))
	for _, exportable := range []string{"false", "true"} {
		f := newFake()
		p := pfxFixture(t, f, "p;a$s`s", pfxCert{ca.Raw, false}, pfxCert{leaf.Raw, true})
		log, changed, err := runTwice(t, f, map[string]string{"path": p, "password": "p;a$s`s", "storeLocation": "CurrentUser", "keyExportable": exportable}, false)
		if err != nil || !changed {
			t.Fatalf("changed %v err %v", changed, err)
		}
		want := "import " + lt + map[string]string{"true": " exportable", "false": ""}[exportable]
		if strings.Join(f.calls, "|") != want {
			t.Errorf("calls %q, want %q", f.calls, want)
		}
		// Both runs mask it first; it shows nowhere else.
		if !strings.HasPrefix(log, "##mz[task.setsecret]p%3Ba$s`s\n") || strings.Count(log, "a$s`s") != strings.Count(log, "##mz[task.setsecret]p%3Ba$s`s\n") {
			t.Errorf("the password is not masked first or shows again: %s", log)
		}
		if !strings.Contains(log, "1 more certificates") {
			t.Errorf("no warning about the chain: %s", log)
		}
	}
}

func TestPFXWithoutKeyAddsTheCert(t *testing.T) {
	c, _ := makeCert(t, "only", false, time.Now().Add(time.Hour), nil, nil)
	f := newFake()
	p := pfxFixture(t, f, "", pfxCert{c.Raw, false})
	if _, changed, err := runTwice(t, f, map[string]string{"path": p}, false); err != nil || !changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if strings.Join(f.calls, "|") != "add "+showThumb(thumbOf(c.Raw)) {
		t.Errorf("calls %q", f.calls)
	}
}

func TestPresentWithoutKeyWarns(t *testing.T) {
	c, _ := makeCert(t, "keyless", false, time.Now().Add(time.Hour), nil, nil)
	f := newFake()
	f.stores[`LocalMachine\My`] = map[string]bool{showThumb(thumbOf(c.Raw)): false}
	p := pfxFixture(t, f, "pw", pfxCert{c.Raw, true})
	log, changed, err := runTwice(t, f, map[string]string{"path": p, "password": "pw"}, false)
	if err != nil || changed || len(f.calls) > 0 || !strings.Contains(log, "without its private key") {
		t.Fatalf("changed %v err %v calls %q log %s", changed, err, f.calls, log)
	}
}

func TestRemove(t *testing.T) {
	cer := fixtureCer(t)
	byThumb := map[string]string{"state": "absent", "thumbprint": "\u200e48 80 d2 7f 98 2b 69 51 b6 0a 10 65 3e 73 0b 58 6e b7 6f 79", "storeName": "TrustedPeople"}
	byFile := map[string]string{"state": "absent", "path": cer, "storeName": "TrustedPeople"}
	for name, in := range map[string]map[string]string{"by thumbprint": byThumb, "by file": byFile} {
		for _, checkOnly := range []bool{false, true} {
			f := newFake()
			f.stores[`LocalMachine\TrustedPeople`] = map[string]bool{fixtureThumb: false, "OTHER": false}
			log, changed, err := runTwice(t, f, in, checkOnly)
			if err != nil || !changed {
				t.Fatalf("%s checkOnly %v: changed %v err %v", name, checkOnly, changed, err)
			}
			if checkOnly {
				if !strings.Contains(log, "Would remove the certificate") || len(f.stores[`LocalMachine\TrustedPeople`]) != 2 {
					t.Errorf("%s: %s", name, log)
				}
			} else if strings.Join(f.calls, "|") != "delete "+fixtureThumb || len(f.stores[`LocalMachine\TrustedPeople`]) != 1 {
				t.Errorf("%s: calls %q", name, f.calls)
			}
		}
	}
}

func TestRemoveAbsent(t *testing.T) {
	f := newFake()
	log, changed, err := runTwice(t, f, map[string]string{"state": "absent", "thumbprint": fixtureThumb}, false)
	if err != nil || changed || len(f.calls) > 0 || !strings.Contains(log, `is not in LocalMachine\My`) {
		t.Fatalf("changed %v err %v log %s", changed, err, log)
	}
}

func TestExpiredWarns(t *testing.T) {
	c, _ := makeCert(t, "old", false, time.Now().Add(-time.Hour), nil, nil)
	p := write(t, t.TempDir(), "old.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
	f := newFake()
	log, changed, err := runTwice(t, f, map[string]string{"path": p}, false)
	if err != nil || !changed || !strings.Contains(log, "type=warning") || !strings.Contains(log, "expired on") {
		t.Fatalf("changed %v err %v log %s", changed, err, log)
	}
}

func TestPEMWithKeyWarns(t *testing.T) {
	c, key := makeCert(t, "with key", false, time.Now().Add(time.Hour), nil, nil)
	kd, _ := x509.MarshalPKCS8PrivateKey(key)
	data := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	p := write(t, t.TempDir(), "both.pem", data)
	f := newFake()
	log, changed, err := runTwice(t, f, map[string]string{"path": p}, false)
	if err != nil || !changed || !strings.Contains(log, "is not imported") {
		t.Fatalf("changed %v err %v log %s", changed, err, log)
	}
	if strings.Contains(log, hex.EncodeToString(kd[:16])) {
		t.Error("key bytes in the log")
	}
}

func TestOpenForWriteFails(t *testing.T) {
	cer := fixtureCer(t)
	f := newFake()
	f.failOpen = errors.New("changing the store LocalMachine\\My needs an agent running as administrator")
	setInputs(t, map[string]string{"path": cer})
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	r := &task.Run{}
	err := run(r, f)
	if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || r.Changed || len(f.calls) > 0 {
		t.Fatalf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	if strings.Contains(out.String(), "setvariable") {
		t.Errorf("a failed run set an output: %s", out.String())
	}
	// checkOnly opens read-only only, so it works without administrator rights.
	if err := run(&task.Run{CheckOnly: true}, f); err != nil {
		t.Errorf("checkOnly: %v", err)
	}
}

func TestPickLeaf(t *testing.T) {
	root, rootKey := makeCert(t, "root", true, time.Now().Add(time.Hour), nil, nil)
	mid, midKey := makeCert(t, "mid", true, time.Now().Add(time.Hour), root, rootKey)
	leaf, _ := makeCert(t, "leaf", false, time.Now().Add(time.Hour), mid, midKey)
	other, _ := makeCert(t, "other", false, time.Now().Add(time.Hour), nil, nil)
	c, key, err := pickLeaf("x.pfx", []pfxCert{{root.Raw, false}, {leaf.Raw, false}, {mid.Raw, false}})
	if err != nil || key || !bytes.Equal(c.Raw, leaf.Raw) {
		t.Errorf("chain without key: %v %v", c, err)
	}
	if _, _, err := pickLeaf("x.pfx", []pfxCert{{leaf.Raw, false}, {other.Raw, false}}); err == nil {
		t.Error("two unrelated certificates without a key: no error")
	}
	if _, _, err := pickLeaf("x.pfx", []pfxCert{{leaf.Raw, true}, {other.Raw, true}}); err == nil || !strings.Contains(err.Error(), "2 certificates with private keys") {
		t.Errorf("two keys: %v", err)
	}
	if _, _, err := pickLeaf("x.pfx", nil); err == nil {
		t.Error("empty pfx: no error")
	}
	if _, _, err := pickLeaf("x.pfx", []pfxCert{{[]byte("junk"), true}}); err == nil {
		t.Error("junk DER: no error")
	}
}

func TestParseThumbprint(t *testing.T) {
	want := strings.ToLower(fixtureThumb)
	for _, s := range []string{fixtureThumb, want, "48:80:D2:7F:98:2B:69:51:B6:0A:10:65:3E:73:0B:58:6E:B7:6F:79", "\u200e" + fixtureThumb, "\ufeff48 80 d2 7f 98 2b 69 51 b6 0a 10 65 3e 73 0b 58 6e b7 6f 79"} {
		b, err := parseThumbprint(s)
		if err != nil || hex.EncodeToString(b) != want {
			t.Errorf("%q: %x %v", s, b, err)
		}
	}
}

// An environment variable cannot hold a NUL, so the agent cannot pass one; checkPassword guards the call.
func TestNULPassword(t *testing.T) {
	if err := checkPassword("a\x00b"); err == nil || !strings.Contains(err.Error(), "the input password") || strings.Contains(err.Error(), "a\x00b") {
		t.Errorf("checkPassword: %v", err)
	}
	if err := checkPassword("p;a$s`s"); err != nil {
		t.Errorf("a plain password: %v", err)
	}
}

func TestKeyStorage(t *testing.T) {
	ca, caKey := makeCert(t, "Minzo CA", true, time.Now().Add(time.Hour), nil, nil)
	leaf, _ := makeCert(t, "minzo.test", false, time.Now().Add(time.Hour), ca, caKey)
	lt := showThumb(thumbOf(leaf.Raw))
	for _, c := range []struct{ location, keyStorage, want string }{
		{"LocalMachine", "", "import " + lt},
		{"LocalMachine", "default", "import " + lt},
		{"LocalMachine", "user", "import " + lt + " user-key"},
		{"CurrentUser", "machine", "import " + lt + " machine-key"},
		{"CurrentUser", "user", "import " + lt},
	} {
		f := newFake()
		p := pfxFixture(t, f, "pw", pfxCert{leaf.Raw, true})
		if _, changed, err := runTwice(t, f, map[string]string{"path": p, "password": "pw", "storeLocation": c.location, "keyStorage": c.keyStorage}, false); err != nil || !changed {
			t.Fatalf("%+v: changed %v err %v", c, changed, err)
		}
		if got := strings.Join(f.calls, "|"); got != c.want {
			t.Errorf("%+v: calls %q", c, got)
		}
	}
}

func TestServiceStore(t *testing.T) {
	f := newFake()
	_, changed, err := runTwice(t, f, map[string]string{"path": fixtureCer(t), "storeType": "service", "serviceName": "W3SVC", "storeLocation": "LocalMachine"}, false)
	if err != nil || !changed || strings.Join(f.calls, "|") != "add "+fixtureThumb {
		t.Fatalf("changed %v err %v calls %q", changed, err, f.calls)
	}
	if !f.stores[`Service\W3SVC\My`][fixtureThumb] && f.stores[`Service\W3SVC\My`] == nil {
		t.Errorf("not in the service store: %v", f.opens)
	}
	if _, ok := f.stores[`Service\W3SVC\My`][fixtureThumb]; !ok {
		t.Errorf("stores %v", f.stores)
	}
}

func TestFileType(t *testing.T) {
	data, _ := os.ReadFile(fixturePEM(t))
	b, _ := pem.Decode(data)
	dir := t.TempDir()
	noExtDER, noExtPEM := write(t, dir, "secure-file-1", b.Bytes), write(t, dir, "secure-file-2", data)
	for _, c := range []struct{ path, fileType, wantErr string }{
		{noExtDER, "der", ""}, {noExtPEM, "pem", ""}, {noExtDER, "", "set the input fileType"},
		{noExtDER, "pem", "not a PEM file"}, {noExtPEM, "der", "not a DER file"},
	} {
		f := newFake()
		_, _, err := runTwice(t, f, map[string]string{"path": c.path, "fileType": c.fileType}, false)
		if c.wantErr == "" && (err != nil || strings.Join(f.calls, "|") != "add "+fixtureThumb) || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%+v: err %v calls %q", c, err, f.calls)
		}
	}
	// pkcs12 reads a pfx under any name.
	leaf, _ := makeCert(t, "minzo.test", false, time.Now().Add(time.Hour), nil, nil)
	f := newFake()
	p := pfxFixture(t, f, "pw", pfxCert{leaf.Raw, true})
	other := filepath.Join(filepath.Dir(p), "secure-file-3")
	if err := os.Rename(p, other); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := runTwice(t, f, map[string]string{"path": other, "password": "pw", "fileType": "pkcs12"}, false); err != nil || !changed {
		t.Errorf("pkcs12 without an extension: changed %v err %v", changed, err)
	}
}
