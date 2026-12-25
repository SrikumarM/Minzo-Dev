// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"minzo.dev/plugins/internal/task"
)

// fake is a credential store in memory. A domain entry's secret is not given back, as on Windows.
type fake struct {
	creds    map[string]cred
	readErr  error
	writeErr error
	calls    []string
}

func key(target string, typ uint32) string {
	return strings.ToLower(target) + "|" + string(rune('0'+typ))
}

func (f *fake) Read(target string, typ uint32) (*cred, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	c, ok := f.creds[key(target, typ)]
	if !ok {
		return nil, nil
	}
	if isDomain(typ) {
		c.Blob, c.BlobKnown = nil, false
	}
	return &c, nil
}
func (f *fake) Write(c cred, keepBlob bool) error {
	f.calls = append(f.calls, map[bool]string{true: "write keep", false: "write"}[keepBlob])
	if f.writeErr != nil {
		return f.writeErr
	}
	k := key(c.Target, c.Type)
	if keepBlob {
		c.Blob = f.creds[k].Blob
	}
	c.BlobKnown = true
	f.creds[k] = c
	return nil
}
func (f *fake) Delete(target string, typ uint32) error {
	f.calls = append(f.calls, "delete")
	delete(f.creds, key(target, typ))
	return nil
}
func (f *fake) open() (store, error) { return f, nil }

const testSecret = "Tok3n-Value!"

func newFake() *fake {
	return &fake{creds: map[string]cred{
		key("MinzoTestCred", typeGeneric): {Type: typeGeneric, Target: "MinzoTestCred", User: "builder", Blob: utf16le(testSecret), BlobKnown: true, Persist: persistLocal,
			Comment: "note", Attrs: []attr{{"region", []byte("eu")}}},
		key("files01", typeDomainPassword): {Type: typeDomainPassword, Target: "files01", User: `CONTOSO\svc`, Blob: utf16le(testSecret), BlobKnown: true, Persist: persistLocal},
	}}
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	g := map[string]string{"name": "MinzoTestCred", "type": "generic_password"}
	with := func(base map[string]string, kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
		again     bool // a second run changes nothing
	}{
		{"exists, nothing asked", g, false, "", false, true},
		{"same everything", with(g, "username", "builder", "secret", testSecret, "comment", "note", "attributes", "region=eu", "persistence", "local"), false, "", false, true},
		{"create", map[string]string{"name": "MinzoTestNew", "type": "generic_password", "username": "u", "secret": testSecret}, false, "write", true, true},
		{"create with no secret", map[string]string{"name": "MinzoTestNew", "type": "generic_password"}, false, "write", true, true},
		{"new secret", with(g, "secret", "other"), false, "write", true, true},
		{"base64 secret", with(g, "secret", "AAEC", "secretFormat", "base64"), false, "write", true, true},
		{"same secret as base64", with(g, "secret", "VABvAGsAMwBuAC0AVgBhAGwAdQBlACEA", "secretFormat", "base64"), false, "", false, true},
		{"on_create keeps the secret", with(g, "secret", "other", "updateSecret", "on_create"), false, "", false, true},
		{"metadata only keeps the secret", with(g, "comment", "new note"), false, "write keep", true, true},
		{"alias", with(g, "alias", "MZTEST"), false, "write keep", true, true},
		{"user", with(g, "username", "other"), false, "write keep", true, true},
		{"persistence", with(g, "persistence", "enterprise"), false, "write keep", true, true},
		{"attributes differ", with(g, "attributes", "region=us"), false, "write keep", true, true},
		{"an attribute added", with(g, "attributes", "a=1\nregion=eu"), false, "write keep", true, true},
		{"attribute as base64", with(g, "attributes", "region:base64=ZXU="), false, "", false, true},
		{"metadata and secret", with(g, "comment", "x", "secret", "other"), false, "write", true, true},
		{"delete", with(g, "state", "absent"), false, "delete", true, true},
		{"delete missing", map[string]string{"name": "MinzoTestNone", "type": "generic_password", "state": "absent"}, false, "", false, true},
		{"delete keeps the other type", map[string]string{"name": "MinzoTestCred", "type": "domain_password", "state": "absent"}, false, "", false, true},
		{"name without case", map[string]string{"name": "minzotestcred", "type": "generic_password", "comment": "note"}, false, "", false, true},
		{"domain secret is written every run", map[string]string{"name": "files01", "type": "domain_password", "secret": testSecret}, false, "write", true, false},
		{"domain secret on_create", map[string]string{"name": "files01", "type": "domain_password", "secret": testSecret, "updateSecret": "on_create"}, false, "", false, true},
		{"domain create", map[string]string{"name": "files02", "type": "domain_password", "username": `CONTOSO\svc`, "secret": testSecret}, false, "write", true, false},
		{"certificate create", map[string]string{"name": "MinzoTestCert", "type": "generic_certificate", "username": strings.Repeat("ab", 20)}, false, "write", true, true},
		{"checkOnly create", map[string]string{"name": "MinzoTestNew", "type": "generic_password", "secret": testSecret}, true, "", true, false},
		{"checkOnly change", with(g, "secret", "other"), true, "", true, false},
		{"checkOnly delete", with(g, "state", "absent"), true, "", true, false},
		{"checkOnly same", with(g, "secret", testSecret), true, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := newFake()
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			for _, line := range strings.Split(out.String(), "\n") {
				for _, s := range []string{testSecret, "other"} {
					if s == tt.inputs["secret"] && strings.Contains(line, s) && !strings.HasPrefix(line, "##mz[task.setsecret]") {
						t.Errorf("the secret reached the log: %q", line)
					}
				}
			}
			r2, before := &task.Run{}, len(f.calls)
			if err := run(r2, f.open); err != nil {
				t.Fatal(err)
			}
			if !tt.checkOnly && tt.again && (r2.Changed || len(f.calls) != before) {
				t.Errorf("second run: changed %v, calls %q", r2.Changed, f.calls)
			}
		})
	}
}

func TestWrittenValues(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "MinzoTestNew", "type": "generic_certificate", "username": "ab cd" + strings.Repeat("ef", 18),
		"secret": "1234", "alias": "A", "comment": "C", "attributes": "k=v\nb:base64=AAE="})
	f := newFake()
	if err := run(&task.Run{}, f.open); err != nil {
		t.Fatal(err)
	}
	c := f.creds[key("MinzoTestNew", typeGenericCert)]
	if c.User != "ABCD"+strings.Repeat("EF", 18) || string(c.Blob) != "1\x002\x003\x004\x00" || c.Persist != persistLocal || c.Alias != "A" || c.Comment != "C" ||
		len(c.Attrs) != 2 || string(c.Attrs[1].Value) != "\x00\x01" {
		t.Errorf("wrote %+v", c)
	}
}

func TestDomainCreateNeedsUser(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "files02", "type": "domain_password", "secret": testSecret})
	for _, checkOnly := range []bool{false, true} {
		f := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "needs the input username") || len(f.calls) > 0 || r.Changed {
			t.Errorf("checkOnly %v: err %v", checkOnly, err)
		}
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "MinzoTestCred", "type": "generic_password", "secret": "other"})
	boom := errors.New("boom")
	f := newFake()
	f.readErr = boom
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("read error: %v", err)
	}
	f = newFake()
	f.writeErr = boom
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, boom) || !r.Changed || strings.Contains(err.Error(), "other") {
		t.Errorf("write error: %v", err)
	}
	if err := run(&task.Run{}, func() (store, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("open error: %v", err)
	}
}

// TestStructLayout: CREDENTIALW must match Windows byte for byte; a wrong layout corrupts memory silently.
func TestStructLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skipf("layout checked for 64-bit only, this is %s", runtime.GOARCH)
	}
	var c credentialW
	for name, got := range map[string][2]uintptr{
		"size":               {unsafe.Sizeof(c), 80},
		"TargetName":         {unsafe.Offsetof(c.TargetName), 8},
		"Comment":            {unsafe.Offsetof(c.Comment), 16},
		"LastWritten":        {unsafe.Offsetof(c.LastWritten), 24},
		"CredentialBlobSize": {unsafe.Offsetof(c.CredentialBlobSize), 32},
		"CredentialBlob":     {unsafe.Offsetof(c.CredentialBlob), 40},
		"Persist":            {unsafe.Offsetof(c.Persist), 48},
		"AttributeCount":     {unsafe.Offsetof(c.AttributeCount), 52},
		"Attributes":         {unsafe.Offsetof(c.Attributes), 56},
		"TargetAlias":        {unsafe.Offsetof(c.TargetAlias), 64},
		"UserName":           {unsafe.Offsetof(c.UserName), 72},
		"attr size":          {unsafe.Sizeof(credAttrW{}), 24},
		"attr ValueSize":     {unsafe.Offsetof(credAttrW{}.ValueSize), 12},
		"attr Value":         {unsafe.Offsetof(credAttrW{}.Value), 16},
		"cert info size":     {unsafe.Sizeof(certCredentialInfo{}), 24},
	} {
		if got[0] != got[1] {
			t.Errorf("%s is %d, want %d", name, got[0], got[1])
		}
	}
}

func TestUTF16LE(t *testing.T) {
	if got := utf16le("a€😀"); !bytes.Equal(got, []byte{'a', 0, 0xac, 0x20, 0x3d, 0xd8, 0x00, 0xde}) {
		t.Errorf("%x", got)
	}
}
