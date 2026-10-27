// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func TestTokens(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	other := mustUser(t, pool, "ops.wong")
	tok, err := store.CreateToken(ctx, pool, u.ID, "deploy script", []byte("live"), 90)
	if err != nil || tok.UserID != u.ID || tok.LastUsedAt != nil {
		t.Fatalf("CreateToken = %+v, %v", tok, err)
	}
	if d := tok.ExpiresAt.Sub(tok.CreatedAt).Hours(); d != 90*24 {
		t.Fatalf("token lasts %vh, want 90 days", d)
	}
	expired, _ := store.CreateToken(ctx, pool, u.ID, "old", []byte("expired"), 1)
	pool.Exec(ctx, "UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE id = $1", expired.ID)

	got, id, err := store.TokenUser(ctx, pool, []byte("live"))
	if err != nil || got.ID != u.ID || id != tok.ID {
		t.Fatalf("TokenUser = %+v, %d, %v", got, id, err)
	}
	if _, _, err := store.TokenUser(ctx, pool, []byte("expired")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired token: err = %v", err)
	}

	ts, err := store.ListTokens(ctx, pool, u.ID)
	if err != nil || len(ts) != 2 || ts[0].ID != expired.ID || ts[1].LastUsedAt == nil {
		t.Fatalf("ListTokens = %+v, %v", ts, err)
	}

	if err := store.DeleteToken(ctx, pool, other.ID, tok.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoking another user's token: err = %v", err)
	}
	if err := store.DeleteToken(ctx, pool, u.ID, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.TokenUser(ctx, pool, []byte("live")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoked token: err = %v", err)
	}
}

func TestTokenOfDisabledUser(t *testing.T) {
	pool := storetest.New(t)
	u := mustUser(t, pool, "dev.tan")
	store.CreateToken(ctx, pool, u.ID, "ci", []byte("t"), 90)
	pool.Exec(ctx, "UPDATE users SET disabled = true")
	if _, _, err := store.TokenUser(ctx, pool, []byte("t")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProjects(t *testing.T) {
	pool := storetest.New(t)
	for _, n := range []string{"platform", "payments", "web"} {
		mustProject(t, pool, n)
	}
	if _, err := store.CreateProject(ctx, pool, "platform"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate: err = %v", err)
	}
	all, err := store.ListProjects(ctx, pool, nil, 0, 50)
	if err != nil || len(all) != 3 {
		t.Fatalf("all = %v, %v", all, err)
	}
	some, _ := store.ListProjects(ctx, pool, []string{"web", "payments"}, 0, 50)
	if len(some) != 2 || some[0].Name != "payments" {
		t.Fatalf("filtered = %v", some)
	}
	if none, _ := store.ListProjects(ctx, pool, []string{}, 0, 50); len(none) != 0 {
		t.Fatalf("empty filter = %v", none)
	}
	if page, _ := store.ListProjects(ctx, pool, nil, all[0].ID, 1); len(page) != 1 || page[0].Name != "payments" {
		t.Fatalf("cursor page = %v", page)
	}
}
