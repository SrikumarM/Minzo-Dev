// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/objectstest"
	"github.com/batikair/pipelines/internal/protocol"
)

// fakeArtifacts is the artifact side of fakeReports: one run, fakeRunID, whose committed
// artifacts live in a fake object store under the keys the server would use.
type fakeArtifacts struct {
	amu         sync.Mutex
	store       *objectstest.Fake
	artifacts   map[string]protocol.ResolvedArtifact // by lower-cased name
	committedBy map[string]int64
	props       map[string]string
	resolves    []protocol.ResolveRequest
	acalls      []string
	// hook runs first in each artifact call (presign, commit, resolve) and can fail it.
	hook func(ctx context.Context, kind string) error
	// mangle rewrites each presigned URL, to send the agent elsewhere.
	mangle func(string) string
	// secureFiles are the files SecureFile serves, by the reference it is asked for.
	secureFiles map[string][]byte
}

const fakeRunID = 500

func newArtifactReports(t *testing.T) *fakeReports {
	f := &fakeReports{}
	f.store = objectstest.New(t)
	f.artifacts, f.committedBy, f.props = map[string]protocol.ResolvedArtifact{}, map[string]int64{}, map[string]string{}
	return f
}

func artifactKey(name string, dispatch int64) string {
	return fmt.Sprintf("p/1/%d/%s/%d.tar.gz", fakeRunID, name, dispatch)
}

// fileKey is the key of an artifact that is one file stored as it is.
func fileKey(name string, dispatch int64, file string) string {
	return fmt.Sprintf("p/1/%d/%s/%d/%s", fakeRunID, name, dispatch, file)
}

// keyOf is the key an artifact is stored under: its file's key, or its archive's.
func keyOf(name string, dispatch int64, file string) string {
	if file != "" {
		return fileKey(name, dispatch, file)
	}
	return artifactKey(name, dispatch)
}

// conflictErr is the 409 answer of a put presign for a name dispatch by holds with archive sha.
type conflictErr struct {
	by  int64
	sha string
}

func (c conflictErr) Error() string {
	return "server answered 409 conflict: the run already has this artifact"
}
func (c conflictErr) StatusCode() int         { return http.StatusConflict }
func (c conflictErr) CommittedBy() int64      { return c.by }
func (c conflictErr) CommittedSHA256() string { return c.sha }

func (f *fakeReports) artifactCall(ctx context.Context, kind string) error {
	f.amu.Lock()
	f.acalls = append(f.acalls, kind)
	hook := f.hook
	f.amu.Unlock()
	if hook != nil {
		return hook(ctx, kind)
	}
	return nil
}

func (f *fakeReports) Presign(ctx context.Context, _ string, r protocol.PresignRequest) (protocol.PresignResponse, error) {
	var out protocol.PresignResponse
	if err := f.artifactCall(ctx, "presign "+r.Op); err != nil {
		return out, err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	k := strings.ToLower(r.Artifact)
	var err error
	switch r.Op {
	case protocol.ArtifactPut:
		if by, ok := f.committedBy[k]; ok {
			return out, conflictErr{by, f.artifacts[k].SHA256}
		}
		out.URL, err = f.store.PresignPut(ctx, keyOf(r.Artifact, r.DispatchID, r.File), r.Size, protocol.ArtifactURLTTL)
		if r.File != "" {
			out.ContentType = "application/test-type" // the fake store records it, to prove the agent sends it
		}
	case protocol.ArtifactGet:
		a, ok := f.artifacts[k]
		if !ok || r.RunID != fakeRunID {
			return out, statusErr(http.StatusNotFound)
		}
		out.SHA256, out.Size = a.SHA256, a.Size
		out.URL, err = f.store.PresignGet(ctx, keyOf(a.Name, f.committedBy[k], a.File), protocol.ArtifactURLTTL)
	}
	if f.mangle != nil {
		out.URL = f.mangle(out.URL)
	}
	return out, err
}

func (f *fakeReports) Commit(ctx context.Context, _ string, r protocol.CommitRequest) error {
	if err := f.artifactCall(ctx, "commit"); err != nil {
		return err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	k := strings.ToLower(r.Artifact)
	if a, ok := f.artifacts[k]; ok {
		if f.committedBy[k] == r.DispatchID && a.SHA256 == r.SHA256 && a.Size == r.Size {
			return nil
		}
		return statusErr(http.StatusConflict)
	}
	if b, ok := f.store.Get(keyOf(r.Artifact, r.DispatchID, r.File)); !ok || int64(len(b)) != r.Size {
		return statusErr(http.StatusBadRequest)
	}
	f.addLocked(r.Artifact, r.DispatchID, r.SHA256, r.Size)
	f.artifacts[k] = protocol.ResolvedArtifact{Name: r.Artifact, SHA256: r.SHA256, Size: r.Size, File: r.File}
	f.props[k] = string(r.Properties)
	return nil
}

func (f *fakeReports) Resolve(ctx context.Context, _ string, r protocol.ResolveRequest) (protocol.ResolveResponse, error) {
	out := protocol.ResolveResponse{RunID: fakeRunID, BuildNumber: "20261022.1", Artifacts: []protocol.ResolvedArtifact{}}
	if err := f.artifactCall(ctx, "resolve"); err != nil {
		return out, err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	f.resolves = append(f.resolves, r)
	for _, k := range slices.Sorted(maps.Keys(f.artifacts)) {
		if a := f.artifacts[k]; r.Artifact == "" || strings.EqualFold(r.Artifact, a.Name) {
			out.Artifacts = append(out.Artifacts, a)
		}
	}
	if r.Artifact != "" && len(out.Artifacts) == 0 {
		return out, statusErr(http.StatusNotFound)
	}
	return out, nil
}

func (f *fakeReports) SecureFile(ctx context.Context, _ int64, _, ref string) (protocol.SecureFileResponse, error) {
	if err := f.artifactCall(ctx, "secure-file "+ref); err != nil {
		return protocol.SecureFileResponse{}, err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	b, ok := f.secureFiles[ref]
	if !ok {
		return protocol.SecureFileResponse{}, statusErr(http.StatusNotFound)
	}
	return protocol.SecureFileResponse{Name: ref, Content: b}, nil
}

func (f *fakeReports) addLocked(name string, by int64, sha string, size int64) {
	k := strings.ToLower(name)
	f.artifacts[k] = protocol.ResolvedArtifact{Name: name, SHA256: sha, Size: size}
	f.committedBy[k] = by
}

// published stores archive b as the artifact name, committed by dispatch 3 of the run.
func (f *fakeReports) published(name string, b []byte) {
	f.store.Put(artifactKey(name, 3), b)
	sum := sha256.Sum256(b)
	f.amu.Lock()
	defer f.amu.Unlock()
	f.addLocked(name, 3, hex.EncodeToString(sum[:]), int64(len(b)))
}

// publishedFile stores b as the artifact name that is the one file file, committed by dispatch 3.
func (f *fakeReports) publishedFile(name, file string, b []byte) {
	f.store.Put(fileKey(name, 3, file), b)
	sum := sha256.Sum256(b)
	f.amu.Lock()
	defer f.amu.Unlock()
	f.addLocked(name, 3, hex.EncodeToString(sum[:]), int64(len(b)))
	f.artifacts[strings.ToLower(name)] = protocol.ResolvedArtifact{Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b)), File: file}
}

// committed returns the record of artifact name and the dispatch that committed it.
func (f *fakeReports) committed(t *testing.T, name string) (protocol.ResolvedArtifact, int64, string) {
	t.Helper()
	f.amu.Lock()
	defer f.amu.Unlock()
	k := strings.ToLower(name)
	a, ok := f.artifacts[k]
	if !ok {
		t.Fatalf("the artifact %s was not committed; artifacts %v", name, slices.Collect(maps.Keys(f.artifacts)))
	}
	return a, f.committedBy[k], f.props[k]
}

func (f *fakeReports) artifactCalls() []string {
	f.amu.Lock()
	defer f.amu.Unlock()
	return slices.Clone(f.acalls)
}

// tarEntry is an archive entry for tarGz: body is a file's content or a link's target.
type tarEntry struct {
	name string
	typ  byte
	mode int64
	body string
}

func file(name, body string) tarEntry { return tarEntry{name: name, typ: tar.TypeReg, body: body} }

// tarGz builds an archive of entries as given, so tests can hold what a publish never writes.
func tarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Format: tar.FormatPAX}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		switch e.typ {
		case tar.TypeReg:
			h.Size = int64(len(e.body))
		case tar.TypeSymlink, tar.TypeLink:
			h.Linkname = e.body
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// archiveEntries lists an archive as "name type mode body", the mode "-" on Windows.
func archiveEntries(t *testing.T, b []byte) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := []string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		if h.Typeflag == tar.TypeSymlink {
			body = []byte(h.Linkname)
		}
		mode := fmt.Sprintf("%o", h.Mode)
		if runtime.GOOS == "windows" {
			mode = "-"
		}
		out = append(out, fmt.Sprintf("%s %c %s %s", h.Name, h.Typeflag, mode, body))
	}
}

// writeTree writes files (path: content) under dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tree lists dir as sorted slash paths: "f" for a file, "d/" for a folder, "l -> target" for a
// link; nil when dir does not exist.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			rel += " -> " + target
		case d.IsDir():
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func publishStep(inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": "ArtifactPublish", "version": "1.0.0"}, "displayName", "publish"}, kv...)...)
}

func downloadStep(inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": "ArtifactDownload", "version": "1.0.0"}, "displayName", "download"}, kv...)...)
}

// stepText is every log line and issue of step seq, and the job's issues, to search for leaks.
func stepText(t *testing.T, f *fakeReports, seq int, req protocol.CompleteRequest) string {
	t.Helper()
	return strings.Join(f.stepLines(t, seq), "\n") + "\n" + strings.Join(issueTexts(f.record(seq).Issues), "\n") + "\n" +
		strings.Join(issueTexts(req.Issues), "\n")
}

func wantIssue(t *testing.T, f *fakeReports, seq int, substr string) {
	t.Helper()
	got := issueTexts(f.record(seq).Issues)
	if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, substr) }) {
		t.Fatalf("step %d issues %q, want one with %q", seq, got, substr)
	}
}

func TestPublishFolder(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"bin/app": "#!/bin/sh", "bin/lib/x.txt": "x", "readme.md": "hi"})
	if err := os.Mkdir(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "bin", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop",
		"properties": `{ "user-commit": "abc" }`})))
	wantResults(t, f, protocol.Succeeded)
	a, by, props := f.committed(t, "drop")
	b, _ := f.store.Get(artifactKey("drop", 7))
	sum := sha256.Sum256(b)
	if by != 7 || a.SHA256 != hex.EncodeToString(sum[:]) || a.Size != int64(len(b)) || props != `{"user-commit":"abc"}` {
		t.Fatalf("commit %+v by %d with %s; stored %d bytes", a, by, props, len(b))
	}
	want := []string{"bin/ 5 755 ", "bin/app 0 755 #!/bin/sh", "bin/lib/ 5 755 ", "bin/lib/x.txt 0 644 x", "empty/ 5 755 ", "readme.md 0 644 hi"}
	if runtime.GOOS == "windows" {
		want = []string{"bin/ 5 - ", "bin/app 0 - #!/bin/sh", "bin/lib/ 5 - ", "bin/lib/x.txt 0 - x", "empty/ 5 - ", "readme.md 0 - hi"}
	}
	if got := archiveEntries(t, b); !slices.Equal(got, want) {
		t.Fatalf("entries %q", got)
	}
	for _, r := range f.store.Requests() {
		if r.Method != http.MethodPut || r.ContentLength != a.Size || r.Header.Get("Authorization") != "" || r.Header.Get(protocol.JobTokenHeader) != "" {
			t.Fatalf("request %+v", r)
		}
	}
}

func TestPublishFileAndEmptyFolder(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"pkg/image.txt": "ref", "pkg/dev-build.zip": "PK-bytes"})
	empty := filepath.Join(src, "none")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": filepath.Join(src, "pkg", "image.txt"), "artifact": "image-ref"}),
		publishStep(map[string]string{"targetPath": filepath.Join(src, "pkg", "dev-build.zip"), "artifact": "build"}),
		publishStep(map[string]string{"targetPath": empty, "artifact": "none"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	// A single file is stored as it is, under its own name, and recorded as a file.
	if b, ok := f.store.Get(fileKey("image-ref", 7, "image.txt")); !ok || string(b) != "ref" {
		t.Fatalf("stored file %q (%v)", b, ok)
	}
	b, ok := f.store.Get(fileKey("build", 7, "dev-build.zip"))
	sum := sha256.Sum256(b)
	a, _, _ := f.committed(t, "build")
	if !ok || string(b) != "PK-bytes" || a.File != "dev-build.zip" || a.Size != 8 || a.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored %q (%v), committed %+v", b, ok, a)
	}
	if _, ok := f.store.Get(artifactKey("build", 7)); ok {
		t.Fatal("a single file was also packed into a tar.gz")
	}
	var sent bool
	for _, r := range f.store.Requests() {
		sent = sent || r.Header.Get("Content-Type") == "application/test-type"
	}
	if !sent {
		t.Fatal("the agent did not send the Content-Type the server named")
	}
	// A folder, even an empty one, keeps the tar.gz format.
	b, _ = f.store.Get(artifactKey("none", 7))
	if got := archiveEntries(t, b); len(got) != 0 {
		t.Fatalf("entries %q", got)
	}
	if a, _, _ := f.committed(t, "none"); a.File != "" {
		t.Fatalf("a folder committed with the file %q", a.File)
	}
}

func TestPublishFileOverLimit(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"big.bin": "0123456789"})
	runJob(t, f, fakeMessage(fakeStep(map[string]string{"PathtoPublish": filepath.Join(src, "big.bin"), "ArtifactName": "big", "MaxArtifactSize": "5"},
		"task", map[string]string{"name": "BuildArtifactPublish", "version": "1.0.0"}, "displayName", "publish")))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "over the limit of 5")
}

// A file published as one file downloads as that file, with no extraction; an archive published
// before single files existed still extracts.
func TestDownloadSingleFileAndOldArchive(t *testing.T) {
	f := newArtifactReports(t)
	f.publishedFile("build", "dev-build.zip", []byte("PK-bytes"))
	f.published("old", tarGz(t, file("a.txt", "from an archive")))
	dest := t.TempDir()
	runJob(t, f, fakeMessage(downloadStep(map[string]string{"artifactName": "build", "targetPath": filepath.Join(dest, "one")}),
		downloadStep(map[string]string{"artifactName": "old", "targetPath": filepath.Join(dest, "two")}),
		downloadStep(map[string]string{"targetPath": filepath.Join(dest, "all")})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	for p, want := range map[string]string{"one/dev-build.zip": "PK-bytes", "two/a.txt": "from an archive",
		"all/build/dev-build.zip": "PK-bytes", "all/old/a.txt": "from an archive"} {
		if b, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(p))); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v; want %q", p, b, err, want)
		}
	}
}

func TestDownloadSingleFileShaMismatchWritesNothing(t *testing.T) {
	f := newArtifactReports(t)
	f.publishedFile("build", "dev-build.zip", []byte("PK-bytes"))
	f.amu.Lock()
	a := f.artifacts["build"]
	a.SHA256 = strings.Repeat("0", 64)
	f.artifacts["build"] = a
	f.amu.Unlock()
	dest := t.TempDir()
	runJob(t, f, fakeMessage(downloadStep(map[string]string{"artifactName": "build", "targetPath": dest})))
	wantResults(t, f, protocol.Failed)
	if got := tree(t, dest); len(got) != 0 {
		t.Fatalf("written %q", got)
	}
}

func TestDownloadSingleFileItemPattern(t *testing.T) {
	f := newArtifactReports(t)
	f.publishedFile("build", "dev-build.zip", []byte("PK-bytes"))
	dest := t.TempDir()
	runJob(t, f, fakeMessage(downloadStep(map[string]string{"artifactName": "build", "targetPath": dest, "itemPattern": "*.txt"})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, dest); len(got) != 0 {
		t.Fatalf("itemPattern kept %q", got)
	}
}

func TestPublishRefusals(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	for _, tc := range []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"missing path", map[string]string{"targetPath": filepath.Join(src, "nope"), "artifact": "drop"}, filepath.Join(src, "nope")},
		{"dot dot", map[string]string{"targetPath": src, "artifact": ".."}, `".."`},
		{"colon", map[string]string{"targetPath": src, "artifact": "a:b"}, `"a:b"`},
		{"properties not an object", map[string]string{"targetPath": src, "artifact": "drop", "properties": `["x"]`}, "properties"},
		{"properties key", map[string]string{"targetPath": src, "artifact": "drop", "properties": `{"commit": "x"}`}, `"commit"`},
		{"properties too large", map[string]string{"targetPath": src, "artifact": "drop",
			"properties": `{"user-x": "` + strings.Repeat("x", protocol.MaxArtifactProperties) + `"}`}, "16384"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newArtifactReports(t)
			runJob(t, f, fakeMessage(publishStep(tc.inputs)))
			wantResults(t, f, protocol.Failed)
			wantIssue(t, f, 1, tc.want)
			if calls := f.artifactCalls(); len(calls) != 0 || len(f.store.Requests()) != 0 {
				t.Fatalf("calls %q, store requests %d", calls, len(f.store.Requests()))
			}
		})
	}
}

func TestPublishLinks(t *testing.T) { // R45
	if runtime.GOOS == "windows" {
		t.Skip("creating links needs a privilege on Windows")
	}
	outside := t.TempDir()
	for _, tc := range []struct{ target, fail string }{
		{"/etc/passwd", "bad"}, {"../x", "bad"}, {filepath.Join(outside, "x"), "bad"}, {"sub/../a.txt", ""}, {"a.txt", ""},
	} {
		t.Run(tc.target, func(t *testing.T) {
			f := newArtifactReports(t)
			src := t.TempDir()
			writeTree(t, src, map[string]string{"a.txt": "a", "sub/b.txt": "b"})
			if err := os.Symlink(tc.target, filepath.Join(src, "bad")); err != nil {
				t.Fatal(err)
			}
			runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
			if tc.fail != "" {
				wantResults(t, f, protocol.Failed)
				wantIssue(t, f, 1, filepath.Join(src, "bad"))
				if len(f.store.Requests()) != 0 {
					t.Fatal("the archive was uploaded")
				}
				return
			}
			wantResults(t, f, protocol.Succeeded)
			b, _ := f.store.Get(artifactKey("drop", 7))
			if got := archiveEntries(t, b); !slices.Contains(got, "bad 2 777 "+tc.target) {
				t.Fatalf("entries %q", got)
			}
		})
	}
}

func TestPublishSetuidKeepsPermissionBits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no setuid bit on Windows")
	}
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"tool": "x"})
	if err := os.Chmod(filepath.Join(src, "tool"), 0o4755); err != nil {
		t.Fatal(err)
	}
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
	wantResults(t, f, protocol.Succeeded)
	b, _ := f.store.Get(artifactKey("drop", 7))
	if got := archiveEntries(t, b); !slices.Equal(got, []string{"tool 0 755 x"}) {
		t.Fatalf("entries %q", got)
	}
}

func TestPublishAlreadyPublished(t *testing.T) { // AE17
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	h := sha256.New()
	if _, err := packArchive(context.Background(), src, h); err != nil {
		t.Fatal(err)
	}
	same := hex.EncodeToString(h.Sum(nil))
	for _, tc := range []struct {
		name string
		by   int64
		sha  string
	}{{"this job, same bytes", 7, same}, {"this job, other bytes", 7, "ab"}, {"another job", 3, same}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newArtifactReports(t)
			f.amu.Lock()
			f.addLocked("drop", tc.by, tc.sha, 1)
			f.amu.Unlock()
			runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
			if len(f.store.Requests()) != 0 {
				t.Fatal("the archive was uploaded")
			}
			if tc.by != 7 || tc.sha != same {
				wantResults(t, f, protocol.Failed)
				wantIssue(t, f, 1, "409")
				return
			}
			wantResults(t, f, protocol.Succeeded)
			if got := f.stepOutput(t, 1); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "already published by this job") }) {
				t.Fatalf("lines %q", got)
			}
		})
	}
}

func TestPublishRetriesPutWithFreshURL(t *testing.T) { // R48
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	f.store.FailNext(http.StatusServiceUnavailable)
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
	wantResults(t, f, protocol.Succeeded)
	a, _, _ := f.committed(t, "drop")
	reqs := f.store.Requests()
	if len(reqs) != 2 || reqs[0].ContentLength != a.Size || reqs[1].ContentLength != a.Size {
		t.Fatalf("requests %+v, size %d", reqs, a.Size)
	}
	if got := f.artifactCalls(); !slices.Equal(got, []string{"presign put", "presign put", "commit"}) {
		t.Fatalf("calls %q", got)
	}
}

func TestPublishEmptyNameIsUnique(t *testing.T) { // R7
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src}), publishStep(map[string]string{"targetPath": src})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	f.committed(t, "Build_7_1")
	f.committed(t, "Build_7_2")
}

func TestPublishFailureLeaksNoSignature(t *testing.T) { // KTD11
	for _, tc := range []struct {
		name  string
		setup func(f *fakeReports)
	}{
		{"store refuses", func(f *fakeReports) { f.store.FailNext(http.StatusForbidden) }},
		{"network error", func(f *fakeReports) {
			dead := httptest.NewServer(http.NotFoundHandler())
			dead.Close()
			f.mangle = func(u string) string { return dead.URL + u[strings.Index(u, "/bucket/"):] }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newArtifactReports(t)
			tc.setup(f)
			src := t.TempDir()
			writeTree(t, src, map[string]string{"a.txt": "a"})
			req := runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
			wantResults(t, f, protocol.Failed)
			text := stepText(t, f, 1, req)
			if strings.Contains(text, "X-Amz-") || !strings.Contains(text, "upload") {
				t.Fatalf("text:\n%s", text)
			}
		})
	}
}

func TestObjectStoreFollowsNoRedirect(t *testing.T) { // KTD11
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	for _, step := range []map[string]any{
		publishStep(map[string]string{"targetPath": src, "artifact": "drop"}),
		// A GET has no body to send again, so a client that followed redirects would follow this one.
		downloadStep(map[string]string{"artifactName": "drop"}),
	} {
		t.Run(step["displayName"].(string), func(t *testing.T) {
			f := newArtifactReports(t)
			if step["displayName"] == "download" {
				f.published("drop", tarGz(t, file("a.txt", "a")))
			}
			var mu sync.Mutex
			var seen []http.Header
			var storeURL string
			redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen = append(seen, r.Header.Clone())
				mu.Unlock()
				http.Redirect(w, r, storeURL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			}))
			t.Cleanup(redirect.Close)
			f.mangle = func(u string) string {
				i := strings.Index(u, "/bucket/")
				storeURL = u[:i]
				return redirect.URL + u[i:]
			}
			runJob(t, f, fakeMessage(step))
			wantResults(t, f, protocol.Failed)
			wantIssue(t, f, 1, "307")
			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 1 || seen[0].Get("Authorization") != "" || seen[0].Get(protocol.JobTokenHeader) != "" || len(f.store.Requests()) != 0 {
				t.Fatalf("redirect saw %v; store saw %d requests", seen, len(f.store.Requests()))
			}
		})
	}
}

func TestPublishCanceledLeavesNoTempFile(t *testing.T) { // R46
	if runtime.GOOS == "windows" {
		t.Skip("runs sh")
	}
	newFakeTask(t)
	f := newArtifactReports(t)
	started := make(chan struct{}, 1)
	f.hook = func(ctx context.Context, kind string) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"}),
		fakeStep(map[string]string{"sh": "test -z \"`ls -A '$(Agent.TempDirectory)'`\""}, "condition", "always()")))
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the publish did not reach presign")
	}
	ctl.Cancel()
	run.wait(t)
	wantResults(t, f, protocol.Canceled, protocol.Succeeded)
}

func TestArtifactJobTokenRefused(t *testing.T) { // 401: the job is gone
	f := newArtifactReports(t)
	f.hook = func(context.Context, string) error { return statusErr(http.StatusUnauthorized) }
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	run := startJob(t, f, NewControl(time.Hour, 5*time.Minute), fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
	select {
	case <-run.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not end")
	}
	if run.ok || len(f.artifactCalls()) != 1 {
		t.Fatalf("ok %v, calls %q", run.ok, f.artifactCalls())
	}
}

func TestPublishCommitRefusedIsNotRetried(t *testing.T) { // R48
	f := newArtifactReports(t)
	f.hook = func(_ context.Context, kind string) error {
		if kind == "commit" {
			return statusErr(http.StatusGone)
		}
		return nil
	}
	src := t.TempDir()
	writeTree(t, src, map[string]string{"a.txt": "a"})
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "410")
	if got := f.artifactCalls(); !slices.Equal(got, []string{"presign put", "commit"}) {
		t.Fatalf("calls %q", got)
	}
}

// downloadJob is a job of dispatch 7 whose only step is a download with inputs and kv.
func downloadJob(inputs map[string]string, kv ...any) map[string]any {
	return fakeMessage(downloadStep(inputs, kv...))
}

func TestDownloadDefaultFolderHoldsExactlyTheArtifact(t *testing.T) { // AE15, R41
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "v2"), tarEntry{name: "sub/", typ: tar.TypeDir, mode: 0o755}, file("sub/x.txt", "x")))
	work := t.TempDir()
	writeTree(t, work, map[string]string{"12/drop/new.dll": "old"})
	runInWork(t, f, work, downloadJob(map[string]string{"artifactName": "drop"}))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"app.dll", "sub/", "sub/x.txt"}) {
		t.Fatalf("tree %q", got)
	}
	if r := f.resolves[0]; r.BuildType != "current" || r.BuildVersionToDownload != "latest" || r.BranchName != "refs/heads/master" || r.Artifact != "drop" || r.DispatchID != 7 {
		t.Fatalf("resolve %+v", r)
	}
}

func TestDownloadShaMismatchWritesNothing(t *testing.T) { // AE2, R9
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "v2")))
	f.store.Put(artifactKey("drop", 3), tarGz(t, file("app.dll", "evil")))
	work := t.TempDir()
	writeTree(t, work, map[string]string{"12/drop/old.txt": "old"})
	runInWork(t, f, work, downloadJob(map[string]string{"artifactName": "drop"}))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "sha256")
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"old.txt"}) {
		t.Fatalf("tree %q", got)
	}
}

func TestDownloadRefusesEscapes(t *testing.T) { // AE3, R10
	for _, bad := range []tarEntry{
		file("../../etc/x", "x"),
		file("/etc/x", "x"),
		{name: "root", typ: tar.TypeSymlink, body: "/"},
		{name: "up", typ: tar.TypeSymlink, body: "../../etc"},
	} {
		t.Run(bad.name, func(t *testing.T) {
			f := newArtifactReports(t)
			f.published("drop", tarGz(t, file("a.txt", "a"), bad))
			work := t.TempDir()
			runInWork(t, f, work, downloadJob(map[string]string{"artifactName": "drop"}))
			wantResults(t, f, protocol.Failed)
			wantIssue(t, f, 1, bad.name)
			if got := tree(t, filepath.Join(work, "12", "drop")); len(got) != 0 {
				t.Fatalf("tree %q", got)
			}
			if _, err := os.Stat(filepath.Join(work, "etc")); err == nil {
				t.Fatal("a file was written outside the workspace")
			}
		})
	}
}

func TestDownloadRefusesWorkspaceFolders(t *testing.T) { // AE18, R40
	for _, name := range []string{"s", "TestResults", "API"} {
		t.Run(name, func(t *testing.T) {
			f := newArtifactReports(t)
			f.published(name, tarGz(t, file("a.txt", "a")))
			work := t.TempDir()
			writeTree(t, work, map[string]string{"12/s/keep.txt": "k", "12/api/keep.txt": "k"})
			msg := downloadJob(map[string]string{})
			msg["pipelineResources"] = []string{"api"}
			runInWork(t, f, work, msg)
			wantResults(t, f, protocol.Failed)
			wantIssue(t, f, 1, name)
			for _, d := range []string{"s", "api"} {
				if got := tree(t, filepath.Join(work, "12", d)); !slices.Equal(got, []string{"keep.txt"}) {
					t.Fatalf("%s: tree %q", d, got)
				}
			}
			if len(f.store.Requests()) != 0 {
				t.Fatal("the artifact was fetched")
			}
		})
	}
}

func TestDownloadTargetPath(t *testing.T) { // R12, R41
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "a")))
	f.published("logs", tarGz(t, file("l.txt", "l")))
	out := filepath.Join(t.TempDir(), "out")
	writeTree(t, out, map[string]string{"old.txt": "o", "drop/old2.txt": "o"})
	runJob(t, f, fakeMessage(downloadStep(map[string]string{"artifactName": "drop", "targetPath": filepath.Join(out, "one")}),
		downloadStep(map[string]string{"targetPath": out})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	want := []string{"drop/", "drop/app.dll", "drop/old2.txt", "logs/", "logs/l.txt", "old.txt", "one/", "one/app.dll"}
	if got := tree(t, out); !slices.Equal(got, want) {
		t.Fatalf("tree %q", got)
	}
}

func TestDownloadFromPipelineResource(t *testing.T) { // R12
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "a")))
	work := t.TempDir()
	msg := downloadJob(map[string]string{"buildType": "api", "artifactName": "drop"})
	msg["pipelineResources"] = []string{"api"}
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, filepath.Join(work, "12", "api")); !slices.Equal(got, []string{"drop/", "drop/app.dll"}) {
		t.Fatalf("tree %q", got)
	}
	if f.resolves[0].BuildType != "api" {
		t.Fatalf("resolve %+v", f.resolves[0])
	}
}

func TestDownloadItemPattern(t *testing.T) { // R12, step 5 of docs/tasks/ArtifactDownload.md
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a/x.dll", "x"), file("test/y.dll", "y"), file("a/readme.txt", "r"), file("test/z.txt", "z")))
	work := t.TempDir()
	runInWork(t, f, work, fakeMessage(
		downloadStep(map[string]string{"artifactName": "drop", "itemPattern": "**/*.dll\n!**/test/**"}),
		downloadStep(map[string]string{"artifactName": "drop", "itemPattern": "**/*.exe", "targetPath": filepath.Join(work, "none")})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	// A ! line does not remove a file another line matched: test/y.dll stays.
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"a/", "a/readme.txt", "a/x.dll", "test/", "test/y.dll"}) {
		t.Fatalf("tree %q", got)
	}
	if got := tree(t, filepath.Join(work, "none")); len(got) != 0 {
		t.Fatalf("tree %q", got)
	}
	wantIssue(t, f, 2, "warning: ")
}

func TestDownloadWithoutArtifacts(t *testing.T) { // AE4, R13, R14
	f := newArtifactReports(t)
	runJob(t, f, fakeMessage(
		downloadStep(map[string]string{"buildType": "current"}, "autoDownload", true, "displayName", "Download artifacts"),
		downloadStep(map[string]string{}, "condition", "always()"),
		downloadStep(map[string]string{"artifactName": "drop"}, "condition", "always()")))
	wantResults(t, f, protocol.Succeeded, protocol.Failed, protocol.Failed)
	wantIssue(t, f, 2, "no artifacts")
	wantIssue(t, f, 3, "404")
}

func TestDownloadSetsOutputs(t *testing.T) { // R12
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a.txt", "a")))
	req := runJob(t, f, downloadJob(map[string]string{}, "name", "fetch"))
	wantResults(t, f, protocol.Succeeded)
	var out map[string]string
	if err := json.Unmarshal(req.Outputs, &out); err != nil || out["fetch.BuildNumber"] != "500" || out["fetch.runId"] != "500" {
		t.Fatalf("outputs %s: %v", req.Outputs, err)
	}
}

func TestDownloadRetriesGetWithFreshURL(t *testing.T) { // R48
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a.txt", "a")))
	f.store.FailNext(http.StatusInternalServerError)
	work := t.TempDir()
	runInWork(t, f, work, downloadJob(map[string]string{}))
	wantResults(t, f, protocol.Succeeded)
	if got := f.store.Presigned(); len(got) != 2 {
		t.Fatalf("presigned %q", got)
	}
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("tree %q", got)
	}
}

func TestDownloadRefusesLinkedArtifactFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating links needs a privilege on Windows")
	}
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a.txt", "a")))
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"keep.txt": "k"})
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "12"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "12", "drop")); err != nil {
		t.Fatal(err)
	}
	runInWork(t, f, work, downloadJob(map[string]string{}))
	wantResults(t, f, protocol.Failed)
	if got := tree(t, outside); !slices.Equal(got, []string{"keep.txt"}) {
		t.Fatalf("outside %q", got)
	}
}

func TestDownloadRefusesLinkOnDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating links needs a privilege on Windows")
	}
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("x/passwd", "evil")))
	outside := t.TempDir()
	out := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(out, "x")); err != nil {
		t.Fatal(err)
	}
	runJob(t, f, downloadJob(map[string]string{"artifactName": "drop", "targetPath": out}))
	wantResults(t, f, protocol.Failed)
	if got := tree(t, outside); len(got) != 0 {
		t.Fatalf("outside %q", got)
	}
}

func TestDownloadCaps(t *testing.T) { // R50
	saved := archiveCaps
	t.Cleanup(func() { archiveCaps = saved })
	archiveCaps.entries, archiveCaps.bytes = 2, 5
	for _, tc := range []struct {
		name    string
		entries []tarEntry
		want    string
	}{
		{"entries", []tarEntry{file("a", "1"), file("b", "2"), file("c", "3")}, "2 entries"},
		{"bytes", []tarEntry{file("a", "123456")}, "5 bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newArtifactReports(t)
			f.published("drop", tarGz(t, tc.entries...))
			work := t.TempDir()
			runInWork(t, f, work, downloadJob(map[string]string{}))
			wantResults(t, f, protocol.Failed)
			wantIssue(t, f, 1, tc.want)
			if got := tree(t, filepath.Join(work, "12", "drop")); len(got) != 0 {
				t.Fatalf("tree %q", got)
			}
		})
	}
}

func TestDownloadPermissionBits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no permission bits on Windows")
	}
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, tarEntry{name: "tool", typ: tar.TypeReg, mode: 0o4755, body: "x"}, file("plain", "p")))
	work := t.TempDir()
	runInWork(t, f, work, downloadJob(map[string]string{}))
	wantResults(t, f, protocol.Succeeded)
	fi, err := os.Stat(filepath.Join(work, "12", "drop", "tool"))
	if err != nil || fi.Mode() != 0o755 {
		t.Fatalf("mode %v: %v", fi.Mode(), err)
	}
}

func TestDownloadLinkEntry(t *testing.T) { // R45: a Windows agent fails a link entry
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a.txt", "a"), tarEntry{name: "l", typ: tar.TypeSymlink, body: "a.txt"}))
	work := t.TempDir()
	runInWork(t, f, work, downloadJob(map[string]string{}))
	if runtime.GOOS == "windows" {
		wantResults(t, f, protocol.Failed)
		wantIssue(t, f, 1, `"l"`)
		return
	}
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"a.txt", "l -> a.txt"}) {
		t.Fatalf("tree %q", got)
	}
}

func TestPublishThenDownload(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"bin/app.dll": "a", "readme.md": "r"})
	work := t.TempDir()
	runInWork(t, f, work, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"}),
		downloadStep(map[string]string{"artifactName": "drop"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if got := tree(t, filepath.Join(work, "12", "drop")); !slices.Equal(got, []string{"bin/", "bin/app.dll", "readme.md"}) {
		t.Fatalf("tree %q", got)
	}
}

// TestDownloadIntoWorkspaceFolderByTargetPath: the folders of R40 are refused only for the
// default targetPath; a targetPath may name one, and what is there stays.
func TestDownloadIntoWorkspaceFolderByTargetPath(t *testing.T) {
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "a")))
	work := t.TempDir()
	writeTree(t, work, map[string]string{"12/api/keep.txt": "k"})
	msg := downloadJob(map[string]string{"artifactName": "drop", "targetPath": filepath.Join(work, "12", "api")})
	msg["pipelineResources"] = []string{"api"}
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, filepath.Join(work, "12", "api")); !slices.Equal(got, []string{"app.dll", "keep.txt"}) {
		t.Fatalf("tree %q", got)
	}
}
