// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/linux/internal/negtest"
)

// fakeSpace makes dest's file system report free of total bytes free.
func fakeSpace(t *testing.T, free, total uint64) {
	t.Helper()
	freeSpace = func(string) (uint64, uint64, error) { return free, total, nil }
	t.Cleanup(func() { freeSpace = statFree })
}

func TestStatFree(t *testing.T) {
	if free, total, err := statFree(t.TempDir()); err != nil || free == 0 || free > total {
		t.Fatalf("free %d total %d error %v", free, total, err)
	}
}

func TestSpaceUpFront(t *testing.T) {
	big := strings.Repeat("x", 1000)
	for _, kind := range []string{"tar", "zip"} {
		for _, checkOnly := range []bool{false, true} {
			dir := t.TempDir()
			dest := filepath.Join(dir, "out")
			os.Mkdir(dest, 0o755)
			mkArchive(t, filepath.Join(dir, "a"), kind, []ent{{"a", 'f', big, 0o644}, {"b", 'f', big, 0o644}})
			setInputs(t, "SRC", filepath.Join(dir, "a"), "DEST", dest)
			fakeSpace(t, 2000, 10000) // 500 must stay free, so 1500 may be written
			before := negtest.Snapshot(t, dir)
			changed, _, err := try(t, checkOnly)
			if err == nil || !strings.Contains(err.Error(), "up to b, declare more than the 1500 bytes") || changed {
				t.Fatalf("%s checkOnly %v: error %v changed %v", kind, checkOnly, err, changed)
			}
			if negtest.Snapshot(t, dir) != before {
				t.Fatalf("%s checkOnly %v: something was written", kind, checkOnly)
			}
		}
	}
}

// Files already in place need no room, so a full disk does not stop a run with nothing to write.
func TestSpaceNothingToWrite(t *testing.T) {
	_, dest := setup(t, sample)
	fakeSpace(t, 1<<20, 1<<20)
	if changed, _ := mustRun(t, false); !changed || read(t, filepath.Join(dest, "app/a.txt")) != "alpha\n" {
		t.Fatal("not extracted with room to spare")
	}
	fakeSpace(t, 0, 1<<30)
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
}

// The counter stops a file whose header declares 1 byte but whose content is 1 MiB, and removes what it wrote.
func TestSpaceCounter(t *testing.T) {
	dest := t.TempDir()
	root, err := os.OpenRoot(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	p := &plan{root: root, buf: make([]byte, 4096), mask: 0o022, free: 200 << 10, budget: 100 << 10}
	body := io.LimitReader(strings.NewReader(strings.Repeat("x", 1<<20)), 1<<20) // no WriteTo: written in pieces
	err = p.put(entry{raw: "./big", name: "big", typ: 'f', size: 1, mode: 0o644, mtime: old}, body)
	if err == nil || !strings.Contains(err.Error(), "entry ./big would take the bytes written past 102400: 102400 were written, dest's file system had 204800 bytes free") {
		t.Fatalf("error %v", err)
	}
	if p.written != 100<<10 {
		t.Errorf("written %d", p.written)
	}
	if left, _ := os.ReadDir(dest); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// A zip whose central directory says 10 bytes for 1 MiB passes the up-front check but is not written whole.
func TestSpaceLyingZip(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	os.Mkdir(dest, 0o755)
	content := bytes.Repeat([]byte{0}, 1<<20)
	var packed bytes.Buffer
	fw, _ := flate.NewWriter(&packed, flate.BestCompression)
	fw.Write(content)
	fw.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "bomb", Method: zip.Deflate, Modified: old, CRC32: crc32.ChecksumIEEE(content),
		CompressedSize64: uint64(packed.Len()), UncompressedSize64: 10}
	h.SetMode(0o644)
	w, err := zw.CreateRaw(h)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(packed.Bytes())
	zw.Close()
	src := filepath.Join(dir, "a.zip")
	os.WriteFile(src, buf.Bytes(), 0o644)
	setInputs(t, "SRC", src, "DEST", dest)
	fakeSpace(t, 200<<10, 1<<20) // 100 KiB may be written
	_, _, err = try(t, false)
	if err == nil {
		t.Fatal("the lying zip was extracted")
	}
	t.Logf("stopped by: %v", err)
	if left, _ := os.ReadDir(dest); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
