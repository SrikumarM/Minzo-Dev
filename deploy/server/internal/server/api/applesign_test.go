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

// TestAppleSecureFiles: an InstallSigningCertificate step's certSecureFile and an
// InstallProvisioningProfile step's provProfileSecureFile open the secure-file gate, in any case;
// the same names under other inputs or tasks do not.
func TestAppleSecureFiles(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	f.s.opts.Sealer = sealer
	pl := f.pipeline("platform", "app")
	user := f.user("uploader")
	for _, name := range []string{"dist.p12", "app.mobileprovision", "other.p12", "other.mobileprovision"} {
		if _, err := store.CreateSecureFile(ctx, f.pool, store.SecureFile{Project: "platform", Name: name,
			Content: sealer.Seal(secrets.SecureFilePurpose, []byte("bytes of "+name))}, user.ID); err != nil {
			t.Fatal(err)
		}
	}
	j := f.job(f.run(pl, "", store.NewRun{}))
	msg, _ := json.Marshal(map[string]any{"steps": []any{
		map[string]any{"task": map[string]string{"name": "InstallSigningCertificate"}, "inputs": map[string]string{"certSecureFile": "Dist.P12"}},
		map[string]any{"task": map[string]string{"name": "InstallProvisioningProfile"}, "inputs": map[string]string{"provProfileSecureFile": "app.mobileprovision"}},
		map[string]any{"task": map[string]string{"name": "InstallSigningCertificate"}, "inputs": map[string]string{"provProfileSecureFile": "other.p12"}},
		map[string]any{"task": map[string]string{"name": "XcodeBuild"}, "inputs": map[string]string{"certSecureFile": "other.mobileprovision"}},
	}})
	f.pool.Exec(ctx, "UPDATE dispatches SET message = $2 WHERE id = $1", j.id, msg)
	get := func(ref string) resp {
		return f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/secure-file", agentAPI, j.id), bearer: j.secret,
			body: protocol.SecureFileRequest{SecureFile: ref}, headers: map[string]string{protocol.JobTokenHeader: j.token}})
	}
	for _, name := range []string{"dist.p12", "app.mobileprovision"} {
		var got protocol.SecureFileResponse
		decodeBody(t, get(name).want(http.StatusOK), &got)
		if got.Name != name || string(got.Content) != "bytes of "+name {
			t.Errorf("%s: got %q %q", name, got.Name, got.Content)
		}
	}
	get("other.p12").want(http.StatusNotFound)
	get("other.mobileprovision").want(http.StatusNotFound)
}
