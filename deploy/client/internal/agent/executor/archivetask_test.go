// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// zipOf builds a zip of name, body pairs as given, so tests can hold names a packer never writes.
func zipOf(t *testing.T, kv ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for i := 0; i+1 < len(kv); i += 2 {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: kv[i], Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(kv[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeBytes(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestArchiveRoundTrip covers R5 and R6: each format packs and unpacks, with and without the
// root folder, and FileExtract tells the format from the header.
func TestArchiveRoundTrip(t *testing.T) {
	for _, c := range []struct{ typ, comp, file string }{
		{"zip", "", "out.zip"}, {"tar", "none", "out.tar"}, {"tar", "gz", "out.tar.gz"}, {"tar", "", "out.tgz"},
	} {
		for _, root := range []string{"true", "false"} {
			work := t.TempDir()
			site, out := filepath.Join(work, "site"), filepath.Join(work, "x")
			writeTree(t, site, map[string]string{"index.html": "hi", "css/a.css": "a", "empty/.keep": ""})
			f := &fakeReports{}
			runInWork(t, f, work, fakeMessage(
				fileStep("FileArchive", map[string]string{"rootFolderOrFile": site, "includeRootFolder": root, "archiveType": c.typ,
					"tarCompression": c.comp, "archiveFile": filepath.Join(work, c.file), "verbose": "true"}),
				fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "out*"), "destinationFolder": out}),
			))
			wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
			want := []string{"css/", "css/a.css", "empty/", "empty/.keep", "index.html"}
			if root == "true" {
				want = []string{"site/", "site/css/", "site/css/a.css", "site/empty/", "site/empty/.keep", "site/index.html"}
			}
			if got := tree(t, out); !slices.Equal(got, want) {
				t.Fatalf("%s %s root %s: %q", c.typ, c.comp, root, got)
			}
			if !slices.ContainsFunc(f.stepOutput(t, 1), func(l string) bool { return strings.Contains(l, "css/a.css") }) {
				t.Fatalf("verbose lines %q", f.stepOutput(t, 1))
			}
		}
	}
}

// TestArchiveAppend covers R5: replaceExistingArchive false adds to a zip and to a plain tar,
// and refuses a gzip-compressed tar.
func TestArchiveAppend(t *testing.T) {
	for _, c := range []struct{ comp, file, want string }{
		{"", "a.zip", protocol.Succeeded}, {"none", "a.tar", protocol.Succeeded}, {"gz", "a.tar.gz", protocol.Failed},
	} {
		typ := "tar"
		if c.comp == "" {
			typ = "zip"
		}
		work := t.TempDir()
		writeTree(t, work, map[string]string{"one/a.txt": "a", "two/b.txt": "b", "two/a.txt": "new a"})
		archive, out := filepath.Join(work, c.file), filepath.Join(work, "x")
		step := func(dir, replace string) map[string]any {
			return fileStep("FileArchive", map[string]string{"rootFolderOrFile": filepath.Join(work, dir), "includeRootFolder": "false",
				"archiveType": typ, "tarCompression": c.comp, "archiveFile": archive, "replaceExistingArchive": replace})
		}
		f := &fakeReports{}
		runInWork(t, f, work, fakeMessage(step("one", "true"), step("two", "false"),
			fileStep("FileExtract", map[string]string{"archiveFilePatterns": archive, "destinationFolder": out})))
		wantResults(t, f, protocol.Succeeded, c.want, protocol.Succeeded)
		if c.want == protocol.Failed {
			wantIssue(t, f, 2, "compressed")
			continue
		}
		if got := tree(t, out); !slices.Equal(got, []string{"a.txt", "b.txt"}) {
			t.Fatalf("%s: %q", c.file, got)
		}
		if got := readFile(t, filepath.Join(out, "a.txt")); got != "new a" {
			t.Fatalf("%s: a.txt %q", c.file, got)
		}
	}
}

// TestExtractRefuses covers AE2 and R6: an entry that leaves the destination fails naming it
// and writes nothing outside, an archive past the cap fails, and no matching archive fails.
func TestExtractRefuses(t *testing.T) {
	work := t.TempDir()
	dest := filepath.Join(work, "deep", "er", "dest")
	writeBytes(t, filepath.Join(work, "evil.zip"), zipOf(t, "ok.txt", "ok", "../../escaped", "x"))
	writeBytes(t, filepath.Join(work, "big.zip"), zipOf(t, "big.txt", strings.Repeat("x", 100)))
	saved := archiveCaps
	archiveCaps.bytes = 50
	t.Cleanup(func() { archiveCaps = saved })
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "evil.zip"), "destinationFolder": dest}),
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "big.zip"), "destinationFolder": dest}),
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": "**/*.none", "destinationFolder": dest}),
	))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Failed)
	wantIssue(t, f, 1, "../../escaped")
	wantIssue(t, f, 2, "expands to more than 50 bytes")
	wantIssue(t, f, 3, "no archive")
	if _, err := os.Stat(filepath.Join(work, "deep", "escaped")); !os.IsNotExist(err) {
		t.Fatalf("an entry escaped: %v", err)
	}
}

// TestExtractRefusesForwardLinkChain covers F12: a link whose target resolves through another
// link defined LATER in the same archive must be refused by the whole-archive scan, not written
// for a later step to follow out of the destination.
func TestExtractRefusesForwardLinkChain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows agent refuses every link")
	}
	work := t.TempDir()
	dest := filepath.Join(work, "dest")
	writeBytes(t, filepath.Join(work, "chain.tgz"), tarGz(t,
		tarEntry{name: "payload", typ: tar.TypeSymlink, body: "link/../secret"},
		tarEntry{name: "link", typ: tar.TypeSymlink, body: "."}))
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "chain.tgz"), "destinationFolder": dest})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "through another link of the archive")
	if _, err := os.Lstat(filepath.Join(dest, "payload")); !os.IsNotExist(err) {
		t.Fatalf("the escaping link was written: %v", err)
	}

	// An entry under an already-seen link is refused as well, not resolved through it.
	writeBytes(t, filepath.Join(work, "under.tgz"), tarGz(t,
		tarEntry{name: "l", typ: tar.TypeSymlink, body: "."},
		file("l/x", "x")))
	f2 := &fakeReports{}
	runInWork(t, f2, work, fakeMessage(
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "under.tgz"), "destinationFolder": dest})))
	wantResults(t, f2, protocol.Failed)
	wantIssue(t, f2, 1, `lies under the link "l"`)
}

// TestExtractFormats covers KTD3: a zip with \ names extracts into folders, and a .zip that
// is really a tar.gz extracts by its header.
func TestExtractFormats(t *testing.T) {
	work := t.TempDir()
	out := filepath.Join(work, "x")
	writeBytes(t, filepath.Join(sourcesOf(work), "win.zip"), zipOf(t, `dir\sub\f.txt`, "f"))
	writeBytes(t, filepath.Join(sourcesOf(work), "fake.zip"), tarGz(t, file("t/g.txt", "g")))
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("FileExtract", map[string]string{"destinationFolder": out})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, out); !slices.Equal(got, []string{"dir/", "dir/sub/", "dir/sub/f.txt", "t/", "t/g.txt"}) {
		t.Fatalf("%q", got)
	}
}

// TestExtractOverwrite covers R6 and KTD3: overwriteExistingFiles false keeps an existing file
// and logs it, true replaces it, and cleanDestinationFolder refuses the sources folder.
func TestExtractOverwrite(t *testing.T) {
	work := t.TempDir()
	out := filepath.Join(work, "x")
	writeBytes(t, filepath.Join(work, "a.zip"), zipOf(t, "f.txt", "new", "g.txt", "g"))
	writeTree(t, out, map[string]string{"f.txt": "old"})
	in := map[string]string{"archiveFilePatterns": filepath.Join(work, "a.zip"), "destinationFolder": out, "cleanDestinationFolder": "false"}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("FileExtract", in)))
	wantResults(t, f, protocol.Succeeded)
	if got := readFile(t, filepath.Join(out, "f.txt")); got != "old" {
		t.Fatalf("f.txt %q", got)
	}
	if !slices.ContainsFunc(f.stepOutput(t, 1), func(l string) bool { return strings.Contains(l, "Skipped") && strings.Contains(l, "f.txt") }) {
		t.Fatalf("lines %q", f.stepOutput(t, 1))
	}
	f = &fakeReports{}
	in["overwriteExistingFiles"] = "true"
	if err := os.Chmod(filepath.Join(out, "f.txt"), 0o444); err != nil { // replaced all the same
		t.Fatal(err)
	}
	runInWork(t, f, work, fakeMessage(fileStep("FileExtract", in),
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "a.zip"), "destinationFolder": "$(Build.SourcesDirectory)"})))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if got := readFile(t, filepath.Join(out, "f.txt")); got != "new" {
		t.Fatalf("f.txt %q", got)
	}
	wantIssue(t, f, 2, "will not empty")
}
