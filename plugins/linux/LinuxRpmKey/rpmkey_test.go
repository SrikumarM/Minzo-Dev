// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// Fake key files are lines "KEY <fingerprint> [<subkey fingerprint> ...]"; a key id is the last 16 digits.
const (
	fprA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA11111111"
	fprB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB22222222"
	subB = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC33333333"
)

func keyText(fprs ...string) string { return "KEY " + strings.Join(fprs, " ") + "\n" }

// entry is how rpm lists a key: its short id and creation time, in lower case.
func entry(fpr string) string { return strings.ToLower(fpr[32:]) + "-5f000000" }

// fake is the rpm database and gpg on the fake key format; calls records every call.
type fake struct {
	have    []string
	calls   []string
	noRpm   bool
	keysErr error
}

func (f *fake) rpm(args ...string) (string, error) {
	f.calls = append(f.calls, "rpm "+strings.Join(args, " "))
	if f.noRpm {
		return "", errors.New("rpm is not on PATH: LinuxRpmKey needs a machine that uses rpm")
	}
	switch args[0] {
	case "-q":
		if len(f.have) == 0 {
			return "package gpg-pubkey is not installed\n", errors.New("exit code 1")
		}
		return strings.Join(f.have, "\n") + "\n", nil
	case "--import":
		ks, err := (&fake{}).keys(args[2])
		if err != nil {
			return "", err
		}
		for _, k := range ks {
			f.have = append(f.have, entry(k.fpr))
		}
	case "-e":
		name := strings.TrimPrefix(args[3], "gpg-pubkey-")
		if !slices.Contains(f.have, name) {
			return "", errors.New("package " + args[3] + " is not installed")
		}
		f.have = slices.DeleteFunc(f.have, func(h string) bool { return h == name })
	}
	return "", nil
}

func (f *fake) keys(path string) ([]key, error) {
	f.calls = append(f.calls, "keys")
	if f.keysErr != nil {
		return nil, f.keysErr
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ks []key
	for line := range strings.Lines(string(data)) {
		fs := strings.Fields(line)
		if len(fs) >= 2 && fs[0] == "KEY" && len(fs[1]) >= 24 {
			ks = append(ks, key{fpr: fs[1], id: fs[1][24:], fprs: fs[1:]})
		}
	}
	if len(ks) == 0 && !strings.HasPrefix(string(data), "NOKEYS") {
		return nil, errors.New("gpg: no valid OpenPGP data found")
	}
	return ks, nil
}

// changes are the calls that change the rpm database.
func (f *fake) changes() []string {
	return slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool {
		return !strings.HasPrefix(c, "rpm --import") && !strings.HasPrefix(c, "rpm -e")
	})
}

type env struct {
	f       *fake
	fetched []string
	urls    map[string]string
	root    bool
	out     bytes.Buffer
}

func newEnv(have ...string) *env {
	return &env{f: &fake{have: have}, root: true, urls: map[string]string{}}
}

func (e *env) run(checkOnly bool) (bool, error) {
	task.Out = &e.out
	defer func() { task.Out = os.Stdout }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, system{
		rpm:  e.f.rpm,
		keys: e.f.keys,
		fetch: func(u string, insecure bool) ([]byte, error) {
			e.fetched = append(e.fetched, u)
			if insecure {
				e.fetched = append(e.fetched, "insecure")
			}
			if t, ok := e.urls[u]; ok {
				return []byte(t), nil
			}
			return nil, errors.New("404 Not Found")
		},
		root: func() bool { return e.root },
	})
	return r.Changed, err
}

var allInputs = []string{"KEY", "STATE", "VALIDATECERTS", "FINGERPRINT"}

func setInputs(t *testing.T, kv ...string) {
	for _, k := range allInputs {
		t.Setenv("INPUT_"+k, "")
	}
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
}

func keyFile(t *testing.T, text string) string {
	p := filepath.Join(t.TempDir(), "RPM-GPG-KEY-test")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImportFile(t *testing.T) {
	p := keyFile(t, keyText(fprA))
	setInputs(t, "KEY", p)
	e := newEnv(entry(fprB))
	changed, err := e.run(false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if c := e.f.changes(); !slices.Equal(c, []string{"rpm --import -- " + p}) {
		t.Fatalf("calls %q", c)
	}
	if !strings.Contains(e.out.String(), "variable=fingerprint;isOutput=true]"+fprA) {
		t.Fatalf("outputs:\n%s", e.out.String())
	}
	e2 := &env{f: &fake{have: e.f.have}, root: true}
	if changed, err := e2.run(false); err != nil || changed || len(e2.f.changes()) != 0 {
		t.Fatalf("second run: changed %v, err %v, calls %q", changed, err, e2.f.changes())
	}
}

func TestImportCheckOnlyAndRoot(t *testing.T) {
	setInputs(t, "KEY", keyFile(t, keyText(fprA)))
	e := newEnv()
	e.root = false
	if changed, err := e.run(true); err != nil || !changed || len(e.f.changes()) != 0 {
		t.Fatalf("check-only: changed %v, err %v, calls %q", changed, err, e.f.changes())
	}
	if !strings.Contains(e.out.String(), "Would import the key "+fprA) {
		t.Fatalf("no Would line:\n%s", e.out.String())
	}
	if _, err := e.run(false); !errors.Is(err, errNoRoot) || len(e.f.changes()) != 0 {
		t.Fatalf("no root: err %v, calls %q", err, e.f.changes())
	}
}

func TestImportURL(t *testing.T) {
	setInputs(t, "KEY", "https://example.test/RPM-GPG-KEY", "VALIDATECERTS", "false", "FINGERPRINT", spaced(subB)+"\n"+fprB)
	e := newEnv()
	e.urls["https://example.test/RPM-GPG-KEY"] = keyText(fprB, subB)
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if !slices.Equal(e.fetched, []string{"https://example.test/RPM-GPG-KEY", "insecure"}) {
		t.Fatalf("fetched %q", e.fetched)
	}
	if len(e.f.changes()) != 1 || !strings.HasPrefix(e.f.changes()[0], "rpm --import -- ") {
		t.Fatalf("calls %q", e.f.calls)
	}
	// The download is a temporary file, gone after the run.
	tmp := strings.TrimPrefix(e.f.changes()[0], "rpm --import -- ")
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("%s left behind: %v", tmp, err)
	}
	if !slices.Equal(e.f.have, []string{entry(fprB)}) {
		t.Fatalf("have %q", e.f.have)
	}
}

// spaced writes a fingerprint in groups of four, as gpg shows it.
func spaced(f string) string {
	var parts []string
	for i := 0; i < len(f); i += 4 {
		parts = append(parts, f[i:i+4])
	}
	return strings.Join(parts, " ")
}

func TestFingerprintMismatch(t *testing.T) {
	setInputs(t, "KEY", keyFile(t, keyText(fprA)), "FINGERPRINT", fprB)
	e := newEnv()
	_, err := e.run(false)
	if err == nil || !strings.Contains(err.Error(), "not "+fprB) || len(e.f.changes()) != 0 {
		t.Fatalf("err %v, calls %q", err, e.f.changes())
	}
}

func TestRemoveByID(t *testing.T) {
	for _, id := range []string{fprA[32:], "0x" + strings.ToLower(fprA[24:]), fprA} {
		setInputs(t, "KEY", id, "STATE", "absent")
		e := newEnv(entry(fprB), entry(fprA))
		e.root = false
		if changed, err := e.run(true); err != nil || !changed || len(e.f.changes()) != 0 {
			t.Fatalf("%s check-only: changed %v, err %v, calls %q", id, changed, err, e.f.changes())
		}
		if _, err := e.run(false); !errors.Is(err, errNoRoot) {
			t.Fatalf("%s no root: err %v", id, err)
		}
		e.root = true
		if changed, err := e.run(false); err != nil || !changed {
			t.Fatalf("%s: changed %v, err %v", id, changed, err)
		}
		if c := e.f.changes(); !slices.Equal(c, []string{"rpm -e --allmatches -- gpg-pubkey-" + entry(fprA)}) {
			t.Fatalf("%s: calls %q", id, c)
		}
		if changed, err := e.run(false); err != nil || changed {
			t.Fatalf("%s second run: changed %v, err %v", id, changed, err)
		}
	}
}

func TestRemoveByFile(t *testing.T) {
	setInputs(t, "KEY", keyFile(t, keyText(fprA)+keyText(fprB)), "STATE", "absent")
	e := newEnv(entry(fprA), entry(subB), entry(fprB))
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if !slices.Equal(e.f.have, []string{entry(subB)}) {
		t.Fatalf("have %q", e.f.have)
	}
	if changed, err := e.run(false); err != nil || changed {
		t.Fatalf("second run: changed %v, err %v", changed, err)
	}
}

func TestPresentByID(t *testing.T) {
	setInputs(t, "KEY", fprA[24:])
	if changed, err := newEnv(entry(fprA)).run(false); err != nil || changed {
		t.Fatalf("installed: changed %v, err %v", changed, err)
	}
	e := newEnv(entry(fprB))
	if _, err := e.run(false); err == nil || !strings.Contains(err.Error(), "has no key "+fprA[24:]) || len(e.f.changes()) != 0 {
		t.Fatalf("missing: err %v, calls %q", err, e.f.changes())
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big")
	os.WriteFile(big, bytes.Repeat([]byte("x"), maxKey+1), 0o644)
	cases := []struct {
		name string
		kv   []string
		e    func(e *env)
		want string
	}{
		{"rpm missing", []string{"KEY", keyFile(t, keyText(fprA))}, func(e *env) { e.f.noRpm = true }, "rpm is not on PATH"},
		{"gpg missing", []string{"KEY", keyFile(t, keyText(fprA))}, func(e *env) { e.f.keysErr = errors.New("gpg is not on PATH") }, "gpg is not on PATH"},
		{"download fails", []string{"KEY", "https://example.test/none"}, nil, "404"},
		{"file missing", []string{"KEY", filepath.Join(dir, "none")}, nil, "input key"},
		{"file is a folder", []string{"KEY", dir}, nil, "not a regular file"},
		{"file too big", []string{"KEY", big}, nil, "larger than"},
		{"not a key", []string{"KEY", keyFile(t, "junk")}, nil, "no valid OpenPGP"},
		{"no keys", []string{"KEY", keyFile(t, "NOKEYS")}, nil, "holds no public key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setInputs(t, c.kv...)
			e := newEnv()
			if c.e != nil {
				c.e(e)
			}
			if _, err := e.run(false); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if len(e.f.changes()) != 0 {
				t.Fatalf("calls %q", e.f.changes())
			}
		})
	}
}

func TestInstalledParse(t *testing.T) {
	f := &fake{have: []string{"FD431D51-4AE0493B", "junk line", "", "6a2faea2352c64e5-5c4ff11c", "0123456789abcdef0123456789abcdef01234567-6600aa00"}}
	have, err := installed(system{rpm: f.rpm})
	if err != nil || !slices.Equal(have, []string{"fd431d51-4ae0493b", "6a2faea2352c64e5-5c4ff11c", "0123456789abcdef0123456789abcdef01234567-6600aa00"}) {
		t.Fatalf("have %q, err %v", have, err)
	}
	k := key{fpr: "AAAAAAAAAAAAAAAAAAAAAAAA6A2FAEA2352C64E5", id: "6A2FAEA2352C64E5"}
	if !holds(k, "352c64e5-1") || !holds(k, "6a2faea2352c64e5-1") || !holds(k, strings.ToLower(k.fpr)+"-1") || holds(k, "352c64e6-1") {
		t.Fatal("holds")
	}
	// Another rpm failure is an error, not an empty database.
	_, err = installed(system{rpm: func(...string) (string, error) { return "", errors.New("error: rpmdb open failed") }})
	if err == nil {
		t.Fatal("no error")
	}
}

func TestParseColons(t *testing.T) {
	out := "pub:-:4096:1:73A4F27B8DD47936:1673000000:::-:::scSC::::::23::0:\n" +
		"fpr:::::::::4D64FEC119C2029067D6E791F8D2585B8783D481:\n" +
		"uid:-::::1673000000::ABC::Test <t@example.test>::::::::::0:\n" +
		"sub:-:4096:1:05DD07A68A6F22CF:1673000000::::::s::::::23:\n" +
		"fpr:::::::::0E24E1C48C9DCC9BCAC4A7F305DD07A68A6F22CF:\n" +
		"pub:x\nfpr:x\n"
	ks := parseColons(out)
	if len(ks) != 1 || ks[0].id != "73A4F27B8DD47936" || ks[0].fpr != "4D64FEC119C2029067D6E791F8D2585B8783D481" || len(ks[0].fprs) != 2 {
		t.Fatalf("keys %+v", ks)
	}
}
