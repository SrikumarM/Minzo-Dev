// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestLibraryNames covers R3 and R15: a group or file name is unique in its project in any case,
// and the same name may exist in another project.
func TestLibraryNames(t *testing.T) {
	pool := storetest.New(t)
	for _, p := range []string{"platform", "payments"} {
		store.CreateProject(ctx, pool, p)
	}
	group := func(project, name string) error {
		_, err := store.CreateVariableGroup(ctx, pool, store.VariableGroup{Project: project, Name: name,
			Variables: map[string]store.GroupVariable{}})
		return err
	}
	file := func(project, name string) error {
		u, _ := store.CreateUser(ctx, pool, "u-"+project+name, "", "", "h", false)
		_, err := store.CreateSecureFile(ctx, pool, store.SecureFile{Project: project, Name: name, Content: []byte{1}}, u.ID)
		return err
	}
	for _, create := range []func(string, string) error{group, file} {
		if err := create("platform", "Docker"); err != nil {
			t.Fatal(err)
		}
		if err := create("platform", "docker"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("same name in another case: %v", err)
		}
		if err := create("payments", "docker"); err != nil {
			t.Fatalf("same name in another project: %v", err)
		}
		if err := create("missing", "x"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing project: %v", err)
		}
	}
}
