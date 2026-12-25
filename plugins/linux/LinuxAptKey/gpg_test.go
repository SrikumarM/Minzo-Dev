// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// realKeys gives two public keyrings of the machine to try the real gpg on, or skips.
func realKeys(t *testing.T) (a, b []byte) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg is not on PATH")
	}
	var err error
	if a, err = os.ReadFile("/usr/share/keyrings/debian-archive-bookworm-stable.gpg"); err != nil {
		t.Skip("no Debian archive keyring:", err)
	}
	if b, err = os.ReadFile("/usr/share/keyrings/debian-archive-trixie-stable.gpg"); err != nil {
		t.Skip("no Debian archive keyring:", err)
	}
	return a, b
}

func TestRealGPG(t *testing.T) {
	a, b := realKeys(t)
	g := gnupg{}
	ka, err := g.keys(a)
	if err != nil || len(ka) != 1 || len(ka[0].fpr) != 40 || len(ka[0].ids[0]) != 16 {
		t.Fatalf("keys %+v, err %v", ka, err)
	}
	kb, err := g.keys(b)
	if err != nil || len(kb) != 1 || kb[0].fpr == ka[0].fpr {
		t.Fatalf("keys %+v, err %v", kb, err)
	}
	both, err := g.merge([][]byte{a, b}, []string{ka[0].fpr, kb[0].fpr}, false)
	if err != nil {
		t.Fatal(err)
	}
	if ks, err := g.keys(both); err != nil || len(ks) != 2 {
		t.Fatalf("merged keys %+v, err %v", ks, err)
	}
	asc, err := g.merge([][]byte{both}, []string{kb[0].fpr}, true)
	if err != nil || !bytes.HasPrefix(asc, []byte(armorStart)) {
		t.Fatalf("armored %.60q, err %v", asc, err)
	}
	if ks, err := g.keys(asc); err != nil || len(ks) != 1 || ks[0].fpr != kb[0].fpr {
		t.Fatalf("armored keys %+v, err %v", ks, err)
	}
	if _, err := g.merge([][]byte{a}, []string{kb[0].fpr}, false); err == nil {
		t.Fatal("merge of a key that is not there did not fail")
	}
	if _, err := g.keys([]byte("junk")); err == nil {
		t.Fatal("junk gave no error")
	}
}

// The whole task on the real gpg: add from a file, again with no change, then remove.
func TestRealRun(t *testing.T) {
	a, _ := realKeys(t)
	dir := sandbox(t)
	src := filepath.Join(dir, "src.gpg")
	write(t, src, string(a), 0o644)
	ks, err := gnupg{}.keys(a)
	if err != nil {
		t.Fatal(err)
	}
	try := func(in map[string]string, want bool) {
		t.Helper()
		setInputs(t, in)
		task.Out = io.Discard
		r := &task.Run{}
		err := run(r, system{gpg: gnupg{}, root: func() bool { return true }})
		changed := r.Changed
		if err != nil || changed != want {
			t.Fatalf("%v: changed %v, err %v", in, changed, err)
		}
	}
	try(map[string]string{"FILE": src, "ID": ks[0].ids[0]}, true)
	p := filepath.Join(dir, "trusted.gpg.d", ks[0].ids[0]+".gpg")
	if got, err := (gnupg{}).keys([]byte(readS(t, p))); err != nil || len(got) != 1 || got[0].fpr != ks[0].fpr {
		t.Fatalf("written keyring %+v, err %v", got, err)
	}
	try(map[string]string{"FILE": src, "ID": ks[0].ids[0]}, false)
	try(map[string]string{"FILE": src}, false)
	try(map[string]string{"ID": ks[0].fpr, "STATE": "absent"}, true)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("%s still there: %v", p, err)
	}
	try(map[string]string{"ID": ks[0].fpr, "STATE": "absent"}, false)
}
