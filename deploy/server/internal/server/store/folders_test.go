// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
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

// TestRenameFolder covers the cascade: the folder's own record, descendant records and the folders
// of the pipelines at and below the path all move, a sibling that only shares a prefix does not, and
// a clash or a missing path is reported.
func TestRenameFolder(t *testing.T) {
	pool := storetest.New(t)
	if _, err := store.CreateProject(ctx, pool, "shop"); err != nil {
		t.Fatal(err)
	}
	c := mustConnection(t, pool, "shop", "repos", "github", "https://git.example", "webhook")
	r := mustRepository(t, pool, c.ID, "shop/app")
	mkfolder := func(path string) {
		t.Helper()
		if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := store.CreateFolder(ctx, tx, "shop", path, 0)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	mkpipe := func(name, folder string) {
		t.Helper()
		mustPipeline(t, pool, store.NewPipeline{Project: "shop", Name: name, RepositoryID: r.ID, Folder: folder})
	}
	rename := func(path, name string) (string, error) {
		var out string
		err := store.InTx(ctx, pool, func(tx pgx.Tx) (e error) {
			out, e = store.RenameFolder(ctx, tx, "shop", path, name)
			return e
		})
		return out, err
	}
	folderOf := func(name string) string {
		t.Helper()
		p, err := store.PipelineByName(ctx, pool, "shop", name)
		if err != nil {
			t.Fatal(err)
		}
		return p.Folder
	}

	mkfolder("Web")
	mkfolder("Web/Frontend")
	mkfolder("Webapp") // a sibling that shares the prefix "Web" but is not under it
	mkpipe("pweb", "Web")
	mkpipe("pfe", "Web/Frontend")
	mkpipe("papp", "Webapp")

	if out, err := rename("Web", "Site"); err != nil || out != "Site" {
		t.Fatalf("rename Web->Site = %q, %v", out, err)
	}
	for path, want := range map[string]string{"site": "Site", "site/frontend": "Site/Frontend"} {
		if f, err := store.FolderByPath(ctx, pool, "shop", path); err != nil || f.Path != want {
			t.Errorf("record %q = %+v, %v; want path %q", path, f, err, want)
		}
	}
	if _, err := store.FolderByPath(ctx, pool, "shop", "Web"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("old record still present: %v", err)
	}
	for name, want := range map[string]string{"pweb": "Site", "pfe": "Site/Frontend", "papp": "Webapp"} {
		if got := folderOf(name); got != want {
			t.Errorf("pipeline %s folder = %q, want %q", name, got, want)
		}
	}
	// The sibling with the shared prefix is untouched: the '/' guard kept it out of the cascade.
	if f, err := store.FolderByPath(ctx, pool, "shop", "Webapp"); err != nil || f.Path != "Webapp" {
		t.Errorf("sibling Webapp = %+v, %v", f, err)
	}

	// A rename onto a path that already holds a folder clashes.
	if _, err := rename("Site", "Webapp"); !errors.Is(err, store.ErrConflict) {
		t.Errorf("rename onto an existing folder: %v", err)
	}
	// A case-only rename respells the whole subtree and is not a clash with itself.
	if out, err := rename("Site", "site"); err != nil || out != "site" {
		t.Fatalf("case-only rename = %q, %v", out, err)
	}
	if got := folderOf("pfe"); got != "site/Frontend" {
		t.Errorf("after respell, pfe folder = %q, want site/Frontend", got)
	}
	// A path that no record, pipeline or descendant uses is not found.
	if _, err := rename("Nope", "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("rename of a missing folder: %v", err)
	}
}
