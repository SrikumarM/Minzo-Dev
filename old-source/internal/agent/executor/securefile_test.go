// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func secureFileStep(ref string, kv ...any) map[string]any {
	return fakeStep(map[string]string{"secureFile": ref}, append([]any{"task", map[string]string{"name": "SecureFileDownload", "version": "1.0.0"},
		"displayName", "secure file"}, kv...)...)
}

// TestSecureFileDownload covers F2 and R17: the file lands in the temp folder with mode 0600, a
// later step reads it through $(<step>.secureFilePath), and it is gone when the job ends.
func TestSecureFileDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check step uses find")
	}
	newFakeTask(t)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"release.keystore": []byte("keystore-bytes")}
	work := t.TempDir()
	req := runInWork(t, f, work, fakeMessage(secureFileStep("release.keystore", "name", "fetch"),
		fakeStep(map[string]string{"sh": "find '$(fetch.secureFilePath)' -perm 600 | grep -q . && grep -q keystore-bytes '$(fetch.secureFilePath)'"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	var out map[string]string
	if err := json.Unmarshal(req.Outputs, &out); err != nil || out["fetch.secureFilePath"] != filepath.Join(work, "_temp", "release.keystore") {
		t.Fatalf("outputs %s: %v", req.Outputs, err)
	}
	if _, err := os.Stat(out["fetch.secureFilePath"]); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the file outlived the job: %v", err)
	}
}

// TestSecureFileRefused covers R18 on the agent: a file the server will not give fails the step,
// naming it, without a retry.
func TestSecureFileRefused(t *testing.T) {
	f := newArtifactReports(t)
	runJob(t, f, fakeMessage(secureFileStep("b.keystore")))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "b.keystore")
	if got := f.artifactCalls(); !slices.Equal(got, []string{"secure-file b.keystore"}) {
		t.Fatalf("calls %q", got)
	}
}
