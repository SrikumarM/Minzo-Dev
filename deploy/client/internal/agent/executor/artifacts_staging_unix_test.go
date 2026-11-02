// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// A dev pipeline writes dev-build.zip under the staging folder in one step and publishes it by the
// macro path in the next: the macro expands to the staging folder, which stat finds to be a file,
// so the zip is stored as it is and not as a tar.gz.
func TestPublishStagingMacroFileIsStoredAsIs(t *testing.T) {
	f := newArtifactReports(t)
	runJob(t, f, fakeMessage(
		taskStep("CommandLine", map[string]string{"script": "mkdir -p \"$(Build.ArtifactStagingDirectory)/uploadArtifact\"\nprintf PK-zip > \"$(Build.ArtifactStagingDirectory)/uploadArtifact/dev-build.zip\""}),
		publishStep(map[string]string{"targetPath": "$(Build.ArtifactStagingDirectory)/uploadArtifact/dev-build.zip", "artifact": "dev-build"}),
		publishStep(map[string]string{"targetPath": "$(Build.ArtifactStagingDirectory)/uploadArtifact", "artifact": "folder"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if b, ok := f.store.Get(fileKey("dev-build", 7, "dev-build.zip")); !ok || string(b) != "PK-zip" {
		t.Fatalf("stored file %q (%v)", b, ok)
	}
	if _, ok := f.store.Get(artifactKey("dev-build", 7)); ok {
		t.Fatal("the single file was packed into a tar.gz")
	}
	if a, _, _ := f.committed(t, "dev-build"); a.File != "dev-build.zip" {
		t.Fatalf("committed %+v", a)
	}
	// The folder around it is still a tar.gz.
	if a, _, _ := f.committed(t, "folder"); a.File != "" {
		t.Fatalf("a folder committed with the file %q", a.File)
	}
}
