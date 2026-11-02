// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func buildPublishStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "BuildArtifactPublish", "version": "1.0.0"}, "displayName", "publish")
}

func buildDownloadStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "BuildArtifactDownload", "version": "1.0.0"}, "displayName", "download")
}

func TestBuildArtifactPublish(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"app.dll": "v1"})
	runJob(t, f, fakeMessage(buildPublishStep(map[string]string{"PathtoPublish": src})))
	wantResults(t, f, protocol.Succeeded)
	if a, by, _ := f.committed(t, "drop"); by != 7 || a.Size == 0 {
		t.Fatalf("commit %+v by %d", a, by)
	}

	f = newArtifactReports(t)
	runJob(t, f, fakeMessage(buildPublishStep(map[string]string{"PathtoPublish": src, "ArtifactName": "big", "MaxArtifactSize": "10"})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "over the limit of 10")
	if calls := f.artifactCalls(); len(calls) != 0 {
		t.Fatalf("an artifact over the limit was sent: %q", calls)
	}
}

func TestBuildArtifactDownloadSingleAndSpecific(t *testing.T) {
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "v2"), file("cfg/a.json", "{}")))
	f.published("logs", tarGz(t, file("build.log", "ok")))
	work := t.TempDir()
	out := filepath.Join(work, "out")
	runInWork(t, f, work, fakeMessage(buildDownloadStep(map[string]string{"artifactName": "drop", "downloadPath": out, "itemPattern": "cfg/**"})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, out); !slices.Equal(got, []string{"drop/", "drop/cfg/", "drop/cfg/a.json"}) {
		t.Fatalf("single: tree %q", got)
	}
	if r := f.resolves[0]; r.Artifact != "drop" || r.BuildType != "current" {
		t.Fatalf("resolve %+v", r)
	}

	// specific: every artifact, with patterns that start with the artifact name; clean empties first.
	writeTree(t, out, map[string]string{"stale.txt": "x"})
	runInWork(t, f, work, fakeMessage(buildDownloadStep(map[string]string{"downloadType": "specific", "downloadPath": out,
		"itemPattern": "logs/**", "cleanDestinationFolder": "true"})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, out); !slices.Equal(got, []string{"drop/", "logs/", "logs/build.log"}) {
		t.Fatalf("specific: tree %q", got)
	}
}

func TestBuildArtifactDownloadExtractTars(t *testing.T) {
	var inner bytes.Buffer
	tw := tar.NewWriter(&inner)
	if err := tw.WriteHeader(&tar.Header{Name: "bin/tool", Mode: 0o755, Size: 2, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("hi"))
	tw.Close()
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("files.tar", inner.String())))
	work := t.TempDir()
	out := filepath.Join(work, "out")
	runInWork(t, f, work, fakeMessage(buildDownloadStep(map[string]string{"artifactName": "drop", "downloadPath": out, "extractTars": "true"})))
	wantResults(t, f, protocol.Succeeded)
	if got := tree(t, out); !slices.Equal(got, []string{"drop/", "drop/bin/", "drop/bin/tool", "drop/files.tar"}) {
		t.Fatalf("tree %q", got)
	}
}

func TestBuildArtifactDownloadMissingArtifact(t *testing.T) {
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app.dll", "v2")))
	runInWork(t, f, t.TempDir(), fakeMessage(buildDownloadStep(map[string]string{"artifactName": "nope", "downloadPath": "out"})))
	wantResults(t, f, protocol.Failed)
}
