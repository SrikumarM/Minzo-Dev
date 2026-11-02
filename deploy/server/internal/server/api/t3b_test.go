// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestSshKeySetupSecureFile: an SshKeySetup step's sshKeySecureFile opens the gate as a
// SecureFileDownload step's secureFile does; the same name under another input does not.
func TestSshKeySetupSecureFile(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	f.s.opts.Sealer = sealer
	pl := f.pipeline("platform", "app")
	user := f.user("uploader")
	for _, name := range []string{"deploy-key", "other-key"} {
		if _, err := store.CreateSecureFile(ctx, f.pool, store.SecureFile{Project: "platform", Name: name,
			Content: sealer.Seal(secrets.SecureFilePurpose, []byte("bytes of "+name))}, user.ID); err != nil {
			t.Fatal(err)
		}
	}
	j := f.job(f.run(pl, "", store.NewRun{}))
	msg, _ := json.Marshal(map[string]any{"steps": []any{
		map[string]any{"task": map[string]string{"name": "SshKeySetup"}, "inputs": map[string]string{"sshKeySecureFile": "Deploy-Key"}},
		map[string]any{"task": map[string]string{"name": "SshKeySetup"}, "inputs": map[string]string{"secureFile": "other-key"}},
	}})
	f.pool.Exec(ctx, "UPDATE dispatches SET message = $2 WHERE id = $1", j.id, msg)
	get := func(ref string) resp {
		return f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/secure-file", agentAPI, j.id), bearer: j.secret,
			body: protocol.SecureFileRequest{SecureFile: ref}, headers: map[string]string{protocol.JobTokenHeader: j.token}})
	}
	var got protocol.SecureFileResponse
	decodeBody(t, get("deploy-key").want(http.StatusOK), &got)
	if got.Name != "deploy-key" || string(got.Content) != "bytes of deploy-key" {
		t.Fatalf("got %q %q", got.Name, got.Content)
	}
	get("other-key").want(http.StatusNotFound)
}
