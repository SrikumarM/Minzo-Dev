// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

// TestFolders covers the store side of R22-R24: the spelling of a segment is the first one a
// record, then a pipeline folder, gives for that path; a path counts as in use by a pipeline or a
// child record, compared as text and without case.
func TestFolders(t *testing.T) {
	pool := storetest.New(t)
	if _, err := store.CreateProject(ctx, pool, "shop"); err != nil {
		t.Fatal(err)
	}
	create := func(path string) store.Folder {
		t.Helper()
		var f store.Folder
		err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
			f, err = store.CreateFolder(ctx, tx, "shop", path, 0)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	spell := func(in string) string {
		t.Helper()
		got, err := store.CanonicalFolder(ctx, pool, "shop", in)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	create("Web/Frontend")
	if got := create("web/frontend/Api").Path; got != "Web/Frontend/Api" {
		t.Errorf("child stored as %q", got)
	}
	for in, want := range map[string]string{"": "", "WEB": "Web", "web/other": "Web/other", "x/Web": "x/Web", "WEB/FRONTEND/api/v2": "Web/Frontend/Api/v2"} {
		if got := spell(in); got != want {
			t.Errorf("CanonicalFolder(%q) = %q, want %q", in, got, want)
		}
	}
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := store.CreateFolder(ctx, tx, "shop", "WEB/frontend", 0)
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Errorf("duplicate in another case: %v", err)
	}

	for path, want := range map[string]bool{"Web": true, "web/FRONTEND": true, "Web/Frontend/Api": false, "Web/Fronte": false, "Web/Front_nd": false, "": false} {
		if got, err := store.FolderInUse(ctx, pool, "shop", path); err != nil || got != want {
			t.Errorf("FolderInUse(%q) = %v, %v; want %v", path, got, err, want)
		}
	}
	f, err := store.FolderByPath(ctx, pool, "shop", "WEB/frontend/api")
	if err != nil || f.Path != "Web/Frontend/Api" {
		t.Fatalf("FolderByPath %+v, %v", f, err)
	}
	if err := store.DeleteFolder(ctx, pool, f.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteFolder(ctx, pool, f.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}
