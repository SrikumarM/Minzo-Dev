// SPDX-License-Identifier: Apache-2.0

// Package plugins imports plugin task bundles (ADR 0029): Agenthall-server task import and
// POST /api/tasks/import share Import.
package plugins

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrExists is returned for a version of a task id that is imported already: a bundle never
	// changes once imported.
	ErrExists = errors.New("exists")
	// ErrNoStore is returned when the object store cannot hold bundles.
	ErrNoStore = errors.New("the object store cannot hold task bundles")
)

// Invalid is a bundle that breaks a rule; its text says which.
type Invalid struct{ Err error }

func (e *Invalid) Error() string { return e.Err.Error() }

// Import checks the bundle zip data, stores it under tasks/ in objs and records it with an audit
// row by actor (0 for the CLI). A refused bundle returns *Invalid; ErrExists, store.ErrPluginName
// and ErrNoStore as documented.
//
// shortcut: an imported version is never removed or hidden, add a remove command and route when admins ask (TD-218)
func Import(ctx context.Context, pool *pgxpool.Pool, objs objects.Store, cat *tasks.Catalog, data []byte, actor int64) (*tasks.Plugin, error) {
	p, err := cat.ReadBundle(data)
	if err != nil {
		return nil, &Invalid{err}
	}
	major, minor, patch, _ := tasks.SemVer(p.Version)
	exists := fmt.Errorf("%w: version %s of task %s is imported already; a bundle never changes, so raise its version", ErrExists, p.Version, p.Name)
	if ok, err := store.PluginTaskExists(ctx, pool, p.ID, p.Version); err != nil || ok {
		return nil, cmp.Or(err, exists)
	}
	bytes, ok := objs.(objects.Bytes)
	if !ok {
		return nil, ErrNoStore
	}
	manifest, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	// A random part keeps a refused or racing import from overwriting the stored bundle.
	key := fmt.Sprintf("tasks/%s/%s-%s.zip", p.ID, p.Version, rand.Text())
	row := store.PluginTask{ID: p.ID, Name: p.Name, Version: p.Version, Major: major, Manifest: manifest,
		ObjectKey: key, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
	if actor != 0 {
		row.ImportedBy = &actor
	}
	if err := bytes.Put(ctx, key, data); err != nil {
		return nil, err
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := store.InsertPluginTask(ctx, tx, row, minor, patch); err != nil {
			return err
		}
		return store.Audit(ctx, tx, store.Event{ActorID: actor, Action: "task.import", TargetType: "task", TargetID: p.ID,
			Data: map[string]any{"name": p.Name, "version": p.Version, "sha256": row.SHA256, "size": row.Size}})
	})
	if err != nil {
		if derr := objs.Delete(context.WithoutCancel(ctx), key); derr != nil {
			err = errors.Join(err, derr)
		}
		switch {
		case errors.Is(err, store.ErrConflict):
			err = exists
		case errors.Is(err, store.ErrPluginName):
			err = fmt.Errorf("%w: another task id is called %s, or task %s is imported under another name", store.ErrPluginName, p.Name, p.ID)
		}
		return nil, err
	}
	return p, nil
}

// Read returns the bundle zip at path: a zip file as it is, or a folder zipped by
// tasks.ZipFolder.
func Read(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		b, err := tasks.ZipFolder(path)
		if err != nil {
			return nil, &Invalid{err}
		}
		return b, nil
	}
	// shortcut: the bundle is read whole into memory, check it from the file if imports run short of memory (TD-217)
	if fi.Size() > tasks.MaxBundleZip {
		return nil, &Invalid{fmt.Errorf("the bundle is over %d MiB", tasks.MaxBundleZip>>20)}
	}
	return os.ReadFile(path)
}

// Latest returns the highest imported major.x.y of the plugin task called name, in any case, as a
// catalogue entry; nil, nil when none is imported.
func Latest(ctx context.Context, db store.DB, name string, major int) (*tasks.Task, error) {
	row, err := store.LatestPluginTask(ctx, db, name, major)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Task(row)
}

// Task is the stored plugin task row as a catalogue entry.
func Task(row store.PluginTask) (*tasks.Task, error) {
	p, err := tasks.DecodePlugin(row.Manifest)
	if err != nil {
		return nil, err
	}
	return p.Task(row.SHA256), nil
}
