// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func shareStep(inputs map[string]string, kv ...any) map[string]any {
	return installStep("ShareArtifactDownload", inputs, kv...)
}

// TestShareArtifactDownload: the files of <share>/<artifact> that itemPattern keeps land in
// <downloadPath>/<artifact> with their relative paths; a link inside the artifact is copied as
// its file and a folder link is not walked; the default downloadPath is
// System.ArtifactsDirectory. A missing artifact, a relative share path, a bad artifact name and
// a bad parallelizationLimit fail the step.
func TestShareArtifactDownload(t *testing.T) {
	newFakeTask(t)
	share := t.TempDir()
	writeTree(t, share, map[string]string{"drop/a.zip": "A", "drop/sub/b.zip": "B", "drop/sub/c.txt": "C", "drop/.hidden/d.zip": "D",
		"other/x.zip": "X"})
	links := os.Symlink(filepath.Join("sub", "b.zip"), filepath.Join(share, "drop", "link.zip")) == nil &&
		os.Symlink("sub", filepath.Join(share, "drop", "dirlink")) == nil
	f := newArtifactReports(t)
	work := t.TempDir()
	runInWork(t, f, work, fakeMessage(
		fakeStep(map[string]string{"env": "SYSTEM_DEFAULTWORKINGDIRECTORY SYSTEM_ARTIFACTSDIRECTORY"}),
		shareStep(map[string]string{"filesharePath": share, "artifactName": "drop", "itemPattern": "**/*.zip\n!sub/**", "downloadPath": "out"}),
		shareStep(map[string]string{"filesharePath": share, "artifactName": "drop"}),
		shareStep(map[string]string{"filesharePath": share, "artifactName": "nope"}, "condition", "always()"),
		shareStep(map[string]string{"filesharePath": "rel/share", "artifactName": "drop"}, "condition", "always()"),
		shareStep(map[string]string{"filesharePath": share, "artifactName": "../other"}, "condition", "always()"),
		shareStep(map[string]string{"filesharePath": share, "artifactName": "drop", "parallelizationLimit": "0"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed)
	wd, arts := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY"), envLine(t, f, 1, "SYSTEM_ARTIFACTSDIRECTORY")

	// A ! line keeps what its pattern does not match, so sub/b.zip is kept by the first line.
	want := []string{".hidden/", ".hidden/d.zip", "a.zip", "sub/", "sub/b.zip"}
	all := []string{".hidden/", ".hidden/d.zip", "a.zip", "sub/", "sub/b.zip", "sub/c.txt"}
	if links {
		want = []string{".hidden/", ".hidden/d.zip", "a.zip", "link.zip", "sub/", "sub/b.zip"}
		all = []string{".hidden/", ".hidden/d.zip", "a.zip", "link.zip", "sub/", "sub/b.zip", "sub/c.txt"}
	}
	if got := tree(t, filepath.Join(wd, "out", "drop")); !slices.Equal(got, want) {
		t.Errorf("out/drop %q, want %q", got, want)
	}
	if got := tree(t, filepath.Join(arts, "drop")); !slices.Equal(got, all) {
		t.Errorf("artifacts/drop %q, want %q", got, all)
	}
	if links {
		if b, _ := os.ReadFile(filepath.Join(arts, "drop", "link.zip")); string(b) != "B" {
			t.Errorf("link.zip holds %q, want the file it links to", b)
		}
	}
	if !hasLine(t, f, 2, fmt.Sprintf("Copied %d files from %s to %s", len(want)-2, filepath.Join(share, "drop"), filepath.Join(wd, "out", "drop"))) {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	for seq, text := range map[int]string{4: "read the artifact folder", 5: "is not a UNC path or an absolute folder",
		6: "has a character that is not allowed", 7: "parallelizationLimit must be a whole number, 1 or more"} {
		if !issueWith(f, seq, text) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, text)
		}
	}
}

// TestShareArtifactDownloadEscapingLink: a link that points outside the artifact folder fails
// the step before any file is copied.
func TestShareArtifactDownloadEscapingLink(t *testing.T) {
	newFakeTask(t)
	share, outside := t.TempDir(), t.TempDir()
	writeTree(t, share, map[string]string{"drop/a.txt": "A"})
	writeTree(t, outside, map[string]string{"secret.txt": "S"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(share, "drop", "z.txt")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	f := newArtifactReports(t)
	out := filepath.Join(t.TempDir(), "out")
	runInWork(t, f, t.TempDir(), fakeMessage(
		shareStep(map[string]string{"filesharePath": share, "artifactName": "drop", "downloadPath": out}),
	))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "outside the artifact folder") {
		t.Errorf("issues %v", f.record(1).Issues)
	}
	if got := tree(t, out); got != nil {
		t.Errorf("copied %q before the link check", got)
	}
}

// TestShareArtifactDownloadEscapingFolderLink: a folder link that points outside the artifact
// folder fails the step too; on Windows the same check catches a junction, which is no symlink.
func TestShareArtifactDownloadEscapingFolderLink(t *testing.T) {
	newFakeTask(t)
	share, outside := t.TempDir(), t.TempDir()
	writeTree(t, share, map[string]string{"drop/a.txt": "A"})
	writeTree(t, outside, map[string]string{"secret.txt": "S"})
	if err := os.Symlink(outside, filepath.Join(share, "drop", "sub")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	f := newArtifactReports(t)
	out := filepath.Join(t.TempDir(), "out")
	runInWork(t, f, t.TempDir(), fakeMessage(
		shareStep(map[string]string{"filesharePath": share, "artifactName": "drop", "downloadPath": out}),
	))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "outside the artifact folder") {
		t.Errorf("issues %v", f.record(1).Issues)
	}
	if got := tree(t, out); got != nil {
		t.Errorf("copied %q before the link check", got)
	}
}
