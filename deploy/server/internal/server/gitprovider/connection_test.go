// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"bytes"
	"testing"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

func TestRemoteOf(t *testing.T) {
	s, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c := store.Connection{Project: "p", Name: "gh", Kind: GitHub, URL: "https://github.com",
		Auth: SealAuth(s, Auth{Token: "t1"})}
	r, err := RemoteOf(s, c, "acme/app")
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != "https://github.com/acme/app.git" || r.header != basic("x-access-token:t1") {
		t.Errorf("remote = %q %q", r.URL, r.header)
	}

	c.WebhookSecret = s.Seal(WebhookSecretPurpose, []byte(`{"token":"t1"}`))
	c.Auth = c.WebhookSecret
	if _, err := RemoteOf(s, c, "acme/app"); err == nil {
		t.Error("a webhook secret opened as auth")
	}
}
