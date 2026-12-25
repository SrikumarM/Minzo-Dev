// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// Fake keys are lines "KEY <fingerprint> [<subkey fingerprint> ...]"; a key id is the last 16 digits.
const (
	fprA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA11111111"
	fprB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB22222222"
	subB = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC33333333"
)

func keyText(fprs ...string) string { return "KEY " + strings.Join(fprs, " ") + "\n" }

func armored(fprs ...string) string { return armorStart + "\n" + keyText(fprs...) }

// fake is keyTool on the fake key format; calls records every call.
type fake struct {
	calls   []string
	server  map[string]string // key server lookups: id -> key text
	keysErr error
}

func (f *fake) keys(data []byte) ([]key, error) {
	f.calls = append(f.calls, "keys")
	if f.keysErr != nil {
		return nil, f.keysErr
	}
	var ks []key
	for line := range strings.Lines(string(data)) {
		fs := strings.Fields(line)
		if len(fs) < 2 || fs[0] != "KEY" {
			continue
		}
		k := key{fpr: fs[1]}
		for _, fp := range fs[1:] {
			if len(fp) < 16 {
				return nil, errors.New("short fingerprint " + fp)
			}
			k.fprs = append(k.fprs, fp)
			k.ids = append(k.ids, fp[len(fp)-16:])
		}
		ks = append(ks, k)
	}
	if len(ks) == 0 {
		return nil, errors.New("no valid OpenPGP data found")
	}
	return ks, nil
}

func (f *fake) merge(parts [][]byte, keep []string, armor bool) ([]byte, error) {
	f.calls = append(f.calls, fmt.Sprintf("merge %s armor=%v", strings.Join(keep, ","), armor))
	all := map[string]key{}
	for _, p := range parts {
		ks, err := (&fake{}).keys(p)
		if err != nil {
			return nil, err
		}
		for _, k := range ks {
			all[k.fpr] = k
		}
	}
	var b strings.Builder
	if armor {
		b.WriteString(armorStart + "\n")
	}
	for _, fp := range keep {
		k, ok := all[fp]
		if !ok {
			return nil, errors.New("no key " + fp)
		}
		b.WriteString(keyText(k.fprs...))
	}
	return []byte(b.String()), nil
}

func (f *fake) recv(server, id string) ([]byte, error) {
	f.calls = append(f.calls, "recv "+server+" "+id)
	if t, ok := f.server[id]; ok {
		return []byte(t), nil
	}
	return nil, errors.New("gpg: keyserver receive failed: No data")
}

// changes are the calls that write a keyring.
func (f *fake) changes() []string {
	return slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return !strings.HasPrefix(c, "merge") })
}

// sandbox points the trusted keyrings into a new folder and returns it.
func sandbox(t *testing.T) string {
	dir := t.TempDir()
	oldF, oldD := trustedFile, trustedDir
	trustedFile, trustedDir = filepath.Join(dir, "trusted.gpg"), filepath.Join(dir, "trusted.gpg.d")
	t.Cleanup(func() { trustedFile, trustedDir = oldF, oldD })
	if err := os.MkdirAll(trustedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func setInputs(t *testing.T, in map[string]string) {
	for _, k := range []string{"ID", "URL", "DATA", "FILE", "KEYSERVER", "KEYRING", "STATE", "VALIDATECERTS"} {
		t.Setenv("INPUT_"+k, in[k])
	}
}

type env struct {
	f       *fake
	fetched []string
	urls    map[string]string
	root    bool
	out     bytes.Buffer
}

func (e *env) run(checkOnly bool) (bool, error) {
	task.Out = &e.out
	defer func() { task.Out = os.Stdout }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, system{
		gpg: e.f,
		fetch: func(u string, insecure bool) ([]byte, error) {
			e.fetched = append(e.fetched, fmt.Sprintf("%s insecure=%v", u, insecure))
			if t, ok := e.urls[u]; ok {
				return []byte(t), nil
			}
			return nil, errors.New("404 Not Found")
		},
		root: func() bool { return e.root },
	})
	return r.Changed, err
}

func newEnv() *env { return &env{f: &fake{}, root: true, urls: map[string]string{}} }

func write(t *testing.T, p, s string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func readS(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddData(t *testing.T) {
	dir := sandbox(t)
	setInputs(t, map[string]string{"DATA": armored(fprA)})
	e := newEnv()
	changed, err := e.run(false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	p := filepath.Join(dir, "trusted.gpg.d", fprA[24:]+".gpg")
	if got := readS(t, p); got != keyText(fprA) {
		t.Fatalf("keyring %q", got)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if !strings.Contains(e.out.String(), "variable=fingerprint;isOutput=true]"+fprA) || !strings.Contains(e.out.String(), "variable=keyring;isOutput=true]"+p) {
		t.Fatalf("outputs missing:\n%s", e.out.String())
	}
	e2 := newEnv()
	if changed, err := e2.run(false); err != nil || changed {
		t.Fatalf("second run: changed %v, err %v", changed, err)
	}
	if c := e2.f.changes(); len(c) != 0 {
		t.Fatalf("second run wrote %q", c)
	}
}

func TestAddCheckOnly(t *testing.T) {
	dir := sandbox(t)
	setInputs(t, map[string]string{"DATA": armored(fprA)})
	e := newEnv()
	e.root = false // check-only needs no root
	changed, err := e.run(true)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if c := e.f.changes(); len(c) != 0 {
		t.Fatalf("check-only wrote %q", c)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "trusted.gpg.d", "*")); len(m) != 0 {
		t.Fatalf("check-only made %q", m)
	}
	if !strings.Contains(e.out.String(), "Would add the key") {
		t.Fatalf("no Would line:\n%s", e.out.String())
	}
}

func TestAddNeedsRoot(t *testing.T) {
	sandbox(t)
	setInputs(t, map[string]string{"DATA": armored(fprA)})
	e := newEnv()
	e.root = false
	if _, err := e.run(false); !errors.Is(err, errNoRoot) {
		t.Fatalf("err %v", err)
	}
	if c := e.f.changes(); len(c) != 0 {
		t.Fatalf("wrote %q", c)
	}
}

// With the id already trusted in any keyring, nothing is downloaded.
func TestAddIDPresentNoFetch(t *testing.T) {
	dir := sandbox(t)
	write(t, filepath.Join(dir, "trusted.gpg.d", "vendor.asc"), keyText(fprB, subB), 0o644)
	for _, id := range []string{fprB[32:], "0x" + strings.ToLower(fprB[24:]), fprB, subB[32:]} {
		setInputs(t, map[string]string{"ID": id, "URL": "https://example.test/key.asc"})
		e := newEnv()
		if changed, err := e.run(false); err != nil || changed {
			t.Fatalf("id %s: changed %v, err %v", id, changed, err)
		}
		if len(e.fetched) != 0 || len(e.f.changes()) != 0 {
			t.Fatalf("id %s: fetched %q, wrote %q", id, e.fetched, e.f.changes())
		}
	}
}

func TestAddURL(t *testing.T) {
	dir := sandbox(t)
	ring := filepath.Join(dir, "ring.gpg")
	setInputs(t, map[string]string{"ID": fprB[24:], "URL": "https://example.test/key.asc", "KEYRING": ring, "VALIDATECERTS": "false"})
	e := newEnv()
	e.urls["https://example.test/key.asc"] = armored(fprA) + keyText(fprB)
	changed, err := e.run(false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if !slices.Equal(e.fetched, []string{"https://example.test/key.asc insecure=true"}) {
		t.Fatalf("fetched %q", e.fetched)
	}
	// Only the key with the id goes in.
	if got := readS(t, ring); got != keyText(fprB) {
		t.Fatalf("keyring %q", got)
	}
	e2 := newEnv()
	if changed, err := e2.run(false); err != nil || changed || len(e2.fetched) != 0 {
		t.Fatalf("second run: changed %v, err %v, fetched %q", changed, err, e2.fetched)
	}
}

func TestAddWrongID(t *testing.T) {
	dir := sandbox(t)
	setInputs(t, map[string]string{"ID": fprB[32:], "URL": "https://example.test/key.asc"})
	e := newEnv()
	e.urls["https://example.test/key.asc"] = armored(fprA)
	_, err := e.run(false)
	if err == nil || !strings.Contains(err.Error(), "does not hold the id "+fprB[32:]) {
		t.Fatalf("err %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "trusted.gpg.d", "*")); len(m) != 0 || len(e.f.changes()) != 0 {
		t.Fatalf("made %q, wrote %q", m, e.f.changes())
	}
}

// A new key joins the keys already in the keyring; an .asc keyring is written armored and keeps its mode.
func TestAddMergeArmored(t *testing.T) {
	dir := sandbox(t)
	ring := filepath.Join(dir, "ring.asc")
	write(t, ring, armored(fprA), 0o640)
	key := filepath.Join(dir, "b.gpg")
	write(t, key, keyText(fprB, subB), 0o600)
	setInputs(t, map[string]string{"FILE": key, "KEYRING": ring})
	e := newEnv()
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if got, want := readS(t, ring), armorStart+"\n"+keyText(fprA)+keyText(fprB, subB); got != want {
		t.Fatalf("keyring %q, want %q", got, want)
	}
	if fi, _ := os.Stat(ring); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if c := e.f.changes(); !slices.Equal(c, []string{"merge " + fprA + "," + fprB + " armor=true"}) {
		t.Fatalf("calls %q", c)
	}
}

func TestAddKeyserver(t *testing.T) {
	sandbox(t)
	setInputs(t, map[string]string{"ID": fprA[24:], "KEYSERVER": "hkps://keys.example.test"})
	e := newEnv()
	e.f.server = map[string]string{fprA[24:]: keyText(fprA)}
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if !slices.Contains(e.f.calls, "recv hkps://keys.example.test "+fprA[24:]) {
		t.Fatalf("calls %q", e.f.calls)
	}
	setInputs(t, map[string]string{"ID": fprB[24:], "KEYSERVER": "keys.example.test"})
	if _, err := newEnv().run(false); err == nil || !strings.Contains(err.Error(), "receive failed") {
		t.Fatalf("missing key: err %v", err)
	}
}

func TestAddErrors(t *testing.T) {
	dir := sandbox(t)
	notKey := filepath.Join(dir, "junk.gpg")
	write(t, notKey, "junk", 0o644)
	big := filepath.Join(dir, "big.gpg")
	write(t, big, strings.Repeat("x", maxKey+1), 0o644)
	badRing := filepath.Join(dir, "bad.gpg")
	write(t, badRing, "junk", 0o644)
	good := filepath.Join(dir, "good.gpg")
	write(t, good, keyText(fprA), 0o644)
	cases := []struct {
		name string
		in   map[string]string
		want string
	}{
		{"url fails", map[string]string{"URL": "https://example.test/none"}, "404"},
		{"file missing", map[string]string{"FILE": filepath.Join(dir, "none.gpg")}, "input file"},
		{"file is a folder", map[string]string{"FILE": dir}, "not a regular file"},
		{"file too big", map[string]string{"FILE": big}, "larger than"},
		{"file not a key", map[string]string{"FILE": notKey}, "no valid OpenPGP"},
		{"file without keys", map[string]string{"DATA": armorStart + "\nnothing"}, "no valid OpenPGP"},
		{"keyring not readable by gpg", map[string]string{"FILE": good, "KEYRING": badRing}, "the keyring " + badRing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setInputs(t, c.in)
			e := newEnv()
			if _, err := e.run(false); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if len(e.f.changes()) != 0 {
				t.Fatalf("wrote %q", e.f.changes())
			}
		})
	}
	if got := readS(t, badRing); got != "junk" {
		t.Fatalf("bad keyring changed to %q", got)
	}
}

// A trusted keyring that gpg cannot read is skipped with a warning when no keyring is given.
func TestSkipUnreadableTrusted(t *testing.T) {
	dir := sandbox(t)
	write(t, filepath.Join(dir, "trusted.gpg"), "junk", 0o644)
	setInputs(t, map[string]string{"DATA": armored(fprA)})
	e := newEnv()
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if !strings.Contains(e.out.String(), "type=warning]skipping the keyring") {
		t.Fatalf("no warning:\n%s", e.out.String())
	}
}

func TestGPGMissing(t *testing.T) {
	dir := sandbox(t)
	write(t, filepath.Join(dir, "trusted.gpg"), keyText(fprB), 0o644)
	for _, in := range []map[string]string{{"DATA": armored(fprA)}, {"ID": fprB[24:], "STATE": "absent"}} {
		setInputs(t, in)
		e := newEnv()
		e.f.keysErr = errNoGPG
		if _, err := e.run(false); !errors.Is(err, errNoGPG) {
			t.Fatalf("%v: err %v", in, err)
		}
		if len(e.f.changes()) != 0 {
			t.Fatalf("wrote %q", e.f.changes())
		}
	}
}

func TestRemove(t *testing.T) {
	dir := sandbox(t)
	only := filepath.Join(dir, "trusted.gpg.d", "b.gpg")
	write(t, only, keyText(fprB, subB), 0o644)
	both := filepath.Join(dir, "trusted.gpg")
	write(t, both, keyText(fprA)+keyText(fprB, subB), 0o600)
	other := filepath.Join(dir, "trusted.gpg.d", "a.asc")
	write(t, other, armored(fprA), 0o644)
	setInputs(t, map[string]string{"ID": subB[24:], "STATE": "absent"}) // a subkey id removes its whole key

	e := newEnv()
	e.root = false
	if changed, err := e.run(true); err != nil || !changed || len(e.f.changes()) != 0 {
		t.Fatalf("check-only: changed %v, err %v, wrote %q", changed, err, e.f.changes())
	}
	if _, err := e.run(false); !errors.Is(err, errNoRoot) {
		t.Fatalf("no root: err %v", err)
	}

	e = newEnv()
	if changed, err := e.run(false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if _, err := os.Stat(only); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still there: %v", only, err)
	}
	if got := readS(t, both); got != keyText(fprA) {
		t.Fatalf("trusted.gpg %q", got)
	}
	if fi, _ := os.Stat(both); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if got := readS(t, other); got != armored(fprA) {
		t.Fatalf("other keyring changed: %q", got)
	}
	if !strings.Contains(e.out.String(), "variable=fingerprint;isOutput=true]"+fprB) {
		t.Fatalf("outputs:\n%s", e.out.String())
	}
	e = newEnv()
	if changed, err := e.run(false); err != nil || changed {
		t.Fatalf("second run: changed %v, err %v", changed, err)
	}
}

// With the keyring input only that file is looked at.
func TestRemoveKeyringOnly(t *testing.T) {
	dir := sandbox(t)
	trusted := filepath.Join(dir, "trusted.gpg")
	write(t, trusted, keyText(fprA), 0o644)
	ring := filepath.Join(dir, "ring.gpg")
	setInputs(t, map[string]string{"ID": fprA, "STATE": "absent", "KEYRING": ring})
	if changed, err := newEnv().run(false); err != nil || changed {
		t.Fatalf("missing keyring: changed %v, err %v", changed, err)
	}
	if got := readS(t, trusted); got != keyText(fprA) {
		t.Fatalf("trusted.gpg changed: %q", got)
	}
}

func TestParseColons(t *testing.T) {
	out := `pub:-:4096:1:73A4F27B8DD47936:1673000000:1925000000::-:::scSC::::::23::0:
fpr:::::::::4D64FEC119C2029067D6E791F8D2585B8783D481:
fpr:::::::::A7236886F3CCCAAD148A27F80E98404D386FA1D9:
uid:-::::1673000000::ABC::Debian Archive Automatic Signing Key (12/bookworm) <ftpmaster@debian.org>::::::::::0:
sub:-:4096:1:05DD07A68A6F22CF:1673000000:1925000000:::::s::::::23:
fpr:::::::::0E24E1C48C9DCC9BCAC4A7F305DD07A68A6F22CF:
pub:-:255:22:1111222233334444:1673000000:::-:::scSC::::::23::0:
fpr:::::::::AAAABBBBCCCCDDDDEEEEFFFF1111222233334444:
`
	ks := parseColons(out)
	if len(ks) != 2 || ks[0].fpr != "4D64FEC119C2029067D6E791F8D2585B8783D481" || ks[1].fpr != "AAAABBBBCCCCDDDDEEEEFFFF1111222233334444" {
		t.Fatalf("keys %+v", ks)
	}
	if !slices.Equal(ks[0].ids, []string{"73A4F27B8DD47936", "05DD07A68A6F22CF"}) || len(ks[0].fprs) != 3 {
		t.Fatalf("key 0 %+v", ks[0])
	}
	if !matches(ks[0], "8A6F22CF") || !matches(ks[0], "0E24E1C48C9DCC9BCAC4A7F305DD07A68A6F22CF") || matches(ks[1], "8A6F22CF") {
		t.Fatal("matches")
	}
	if len(parseColons("garbage\n:\npub\nfpr:x\n")) != 0 {
		t.Fatal("garbage gave keys")
	}
}
