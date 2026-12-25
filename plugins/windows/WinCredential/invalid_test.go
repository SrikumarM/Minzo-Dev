// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func invalidCases() []checktest.Case {
	g := func(kv ...string) map[string]string {
		m := map[string]string{"name": "MinzoTestCred", "type": "generic_password"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	manyAttrs := ""
	for i := 0; i < 65; i++ {
		manyAttrs += fmt.Sprintf("k%d=v\n", i)
	}
	return []checktest.Case{
		{"name missing", map[string]string{"type": "generic_password"}, "the input name is required"},
		{"name empty", g("name", ""), "the input name is required"},
		{"name spaces", g("name", "  "), "the input name is required"},
		{"name newline only", g("name", "\n"), "the input name is required"},
		{"name inner newline", g("name", "a\nb"), "the input name"},
		{"name tab", g("name", "a\tb"), "the input name"},
		{"name too long", g("name", strings.Repeat("a", 32768)), "the input name has 32768"},
		{"domain name too long", map[string]string{"name": strings.Repeat("a", 338), "type": "domain_password"}, "the input name has 338"},
		{"type missing", map[string]string{"name": "x"}, "the input type is required"},
		{"type unknown", g("type", "password"), "the input type"},
		{"type injection", g("type", "generic_password;x"), "the input type"},
		{"state unknown", g("state", "gone"), "the input state"},
		{"state bool", g("state", "true"), "the input state"},
		{"secretFormat unknown", g("secretFormat", "hex"), "the input secretFormat"},
		{"updateSecret unknown", g("updateSecret", "never"), "the input updateSecret"},
		{"persistence unknown", g("persistence", "session"), "the input persistence"},
		{"persistence number", g("persistence", "2"), "the input persistence"},
		{"username newline", g("username", "a\nb"), "the input username"},
		{"username too long", g("username", strings.Repeat("u", 514)), "the input username has 514"},
		{"certificate user not hex", map[string]string{"name": "x", "type": "generic_certificate", "username": "builder"}, "SHA-1 thumbprint"},
		{"certificate user short", map[string]string{"name": "x", "type": "domain_certificate", "username": "abcd"}, "SHA-1 thumbprint"},
		{"certificate user injection", map[string]string{"name": "x", "type": "domain_certificate", "username": "x;echo INJECTED"}, "SHA-1 thumbprint"},
		{"alias too long", g("alias", strings.Repeat("a", 257)), "the input alias has 257"},
		{"alias newline", g("alias", "a\nb"), "the input alias"},
		{"comment too long", g("comment", strings.Repeat("c", 257)), "the input comment has 257"},
		{"comment CR", g("comment", "a\rb"), "the input comment"},
		{"secret bad base64", g("secret", "not base64!", "secretFormat", "base64"), "the input secret is not valid base64"},
		{"secret too big", g("secret", strings.Repeat("s", 1281)), "the input secret is 2562 bytes"},
		{"secret too big base64", g("secret", strings.Repeat("AAAA", 861), "secretFormat", "base64"), "the input secret is 2583 bytes"},
		{"attributes no equals", g("attributes", "region"), "the input attributes"},
		{"attributes empty keyword", g("attributes", "=eu"), "the input attributes"},
		{"attributes empty base64 keyword", g("attributes", ":base64=AA=="), "the input attributes"},
		{"attributes bad base64", g("attributes", "k:base64=%%%"), "not valid base64"},
		{"attributes twice", g("attributes", "k=1\nK=2"), "twice"},
		{"attributes long keyword", g("attributes", strings.Repeat("k", 257)+"=v"), "keyword longer"},
		{"attributes big value", g("attributes", "k="+strings.Repeat("v", 257)), "257 bytes"},
		{"attributes too many", g("attributes", manyAttrs), "65 attributes"},
		{"attributes tab in keyword", g("attributes", "a\tb=v"), "the input attributes"},
		{"bad input with absent", g("state", "absent", "comment", "a\nb"), "the input comment"},
	}
}

// TestInvalidInputs: a bad input fails before the store is opened, so the fake records no call at all.
func TestInvalidInputs(t *testing.T) {
	checktest.Run(t, invalidCases(), func(r *task.Run) ([]string, error) {
		f := newFake()
		opened := false
		err := run(r, func() (store, error) { opened = true; return f, nil })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

// TestSecretNeverShown: an invalid secret is named, never shown, and only the mask line carries it.
func TestSecretNeverShown(t *testing.T) {
	for _, c := range []map[string]string{
		{"secret": "TopSecret1-not-base64!", "secretFormat": "base64"},
		{"secret": "TopSecret1" + strings.Repeat("x", 2000)},
		{"secret": "TopSecret1", "type": "bogus"},
	} {
		var out bytes.Buffer
		task.Out = &out
		setInputs(t, map[string]string{"name": "MinzoTestCred", "type": "generic_password", "secretFormat": "", "attributes": ""})
		setInputs(t, c)
		err := run(&task.Run{}, newFake().open)
		if err == nil || strings.Contains(err.Error(), "TopSecret1") {
			t.Errorf("err %v", err)
		}
		if !strings.HasPrefix(out.String(), "##mz[task.setsecret]TopSecret1") || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("log %q", out.String())
		}
	}
}

// TestInjectionIsText: names and texts are handed to Windows as data, so markers are stored as written.
func TestInjectionIsText(t *testing.T) {
	task.Out = io.Discard
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "--force", `..\..\x`, `C:\`) {
		setInputs(t, map[string]string{"name": "MinzoTest" + p, "type": "generic_password", "comment": p, "username": p})
		f := newFake()
		if err := run(&task.Run{}, f.open); err != nil {
			t.Errorf("%q: %v", p, err)
		}
		if c := f.creds[key("MinzoTest"+p, typeGeneric)]; c.Comment != p || c.User != p {
			t.Errorf("%q: stored %+v", p, c)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, c := range invalidCases() {
		in := c.Inputs
		f.Add(in["name"], in["type"], in["state"], in["username"], in["secret"], in["secretFormat"], in["attributes"], false)
	}
	f.Add("MinzoTestCred", "generic_password", "present", "builder", testSecret, "text", "region=eu", false)
	f.Add("files01", "domain_password", "", "", testSecret, "", "", true)
	f.Add("MinzoTestCred", "generic_password", "absent", "", "", "", "", true)
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, name, typ, state, user, secret, format, attrs string, checkOnly bool) {
		for _, s := range []string{name, typ, state, user, secret, format, attrs} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		setInputs(t, map[string]string{"name": name, "type": typ, "state": state, "username": user, "secret": secret, "secretFormat": format, "attributes": attrs})
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		if msg, ok := strings.CutPrefix(fmt.Sprint(err), "the input secret"); ok && len(secret) > 8 && strings.Contains(msg, secret) {
			t.Fatalf("the error shows the secret: %v", err)
		}
	})
}
