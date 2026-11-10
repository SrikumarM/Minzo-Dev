// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// Target is where a destination's backups are kept: an S3 bucket (*objects.S3) or a Local folder.
type Target interface {
	Upload(ctx context.Context, key string, r io.Reader) (int64, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Put(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error
}

var localPath = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// CheckLocalPath refuses a local destination's folder unless it is 1 to 200 characters of
// relative path segments of letters, digits, '.', '_' and '-', none of them "." or "..".
func CheckLocalPath(p string) error {
	if len(p) > 200 || !localPath.MatchString(p) {
		return errors.New("path must be a folder under CI_BACKUP_DIR: 1 to 200 characters of letters, digits, '.', '_', '-' and '/', not starting with '/'")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return errors.New("path must not have a '.' or '..' segment")
		}
	}
	return nil
}

// Local is the folder Sub under Base (CI_BACKUP_DIR). Every operation opens Base as an os.Root,
// which refuses a path or symlink that leads out of it; folders are 0700 and files 0600, for the
// server user only.
// shortcut: the folder is on the leader replica's host, so another replica cannot test, list or restore
// its backups, and it does not survive losing that host; use an S3 destination with several replicas or
// add a shared volume check when local destinations need them (TD-284)
type Local struct{ Base, Sub string }

// open opens the folder; create makes it first, for a write.
func (l Local) open(create bool) (*os.Root, error) {
	if err := CheckLocalPath(l.Sub); err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(l.Base)
	if err != nil {
		return nil, fmt.Errorf("the backup folder CI_BACKUP_DIR: %w", err)
	}
	defer base.Close()
	if create {
		if err := base.MkdirAll(l.Sub, 0o700); err != nil {
			return nil, err
		}
	}
	return base.OpenRoot(l.Sub)
}

// Upload writes r to key through a temporary file that is synced and renamed, so key exists only
// complete; any error removes the temporary file.
func (l Local) Upload(_ context.Context, key string, r io.Reader) (n int64, err error) {
	root, err := l.open(true)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	dir := path.Dir(key)
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	tmp := key + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	n, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, key)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return 0, err
	}
	// Sync the folder too, so the rename survives a crash of the host. The file is complete either
	// way, so a failed sync does not fail the backup, whose key would then be lost to pruning.
	if d, err := root.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return n, nil
}

// Put writes data to key.
func (l Local) Put(ctx context.Context, key string, data []byte) error {
	_, err := l.Upload(ctx, key, bytes.NewReader(data))
	return err
}

// Get opens key.
func (l Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
	root, err := l.open(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(key)
}

// Delete removes key; a file already gone is not an error, so pruning goes on after a hand delete.
func (l Local) Delete(_ context.Context, key string) error {
	root, err := l.open(false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := root.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
