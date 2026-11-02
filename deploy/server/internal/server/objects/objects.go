// SPDX-License-Identifier: Apache-2.0

// Package objects reaches the S3-compatible object store that holds artifacts (ADR 0003, ADR 0017).
// The server presigns URLs for agents, checks sizes and deletes objects; it moves the bytes of
// plugin task bundles only (Bytes).
package objects

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrNotFound is returned by Size when the object does not exist.
var ErrNotFound = errors.New("object not found")

// Store is the object store as the server uses it.
type Store interface {
	// PresignPut returns a URL that uploads exactly size bytes to key until ttl passes.
	PresignPut(ctx context.Context, key string, size int64, ttl time.Duration) (string, error)
	// PresignGet returns a URL that downloads key until ttl passes.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Size returns the stored object's size, or ErrNotFound.
	Size(ctx context.Context, key string) (int64, error)
	// Delete removes key; a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// Bytes is a Store whose bytes the server moves itself. Only plugin task bundles need it: the
// server checks a bundle before it stores it, and serves it to agents (ADR 0029). The S3 store is
// one.
type Bytes interface {
	// Put writes data under key.
	Put(ctx context.Context, key string, data []byte) error
	// Get opens the object at key.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
}

// Key is the object key of an artifact archive: <project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz.
// Each name is path-escaped, so a name cannot add or remove a segment.
func Key(project, pipeline string, runID int64, artifact string, dispatchID int64) string {
	return url.PathEscape(project) + "/" + url.PathEscape(pipeline) + "/" + strconv.FormatInt(runID, 10) + "/" +
		url.PathEscape(artifact) + "/" + strconv.FormatInt(dispatchID, 10) + ".tar.gz"
}

// FileKey is the object key of an artifact that is one file, stored as it is under its own name:
// <project>/<pipeline>/<runId>/<artifact>/<dispatchId>/<file>. It has one more segment than Key, which
// is how FileName tells the two shapes apart; every name is path-escaped, so none adds a segment.
func FileKey(project, pipeline string, runID int64, artifact string, dispatchID int64, file string) string {
	return url.PathEscape(project) + "/" + url.PathEscape(pipeline) + "/" + strconv.FormatInt(runID, 10) + "/" +
		url.PathEscape(artifact) + "/" + strconv.FormatInt(dispatchID, 10) + "/" + url.PathEscape(file)
}

// FileName returns the original file name of an artifact stored by FileKey, and false for an
// archive key, which is how every artifact was stored before single files were.
func FileName(key string) (string, bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 6 {
		return "", false
	}
	name, err := url.PathUnescape(parts[5])
	return name, err == nil
}

// CheckFileName refuses a name that cannot be one file name on any platform the agent runs on.
func CheckFileName(name string) error {
	switch {
	case name == "" || name == "." || name == "..":
		return fmt.Errorf("the file name %q is not usable", name)
	case len(name) > 255 || !utf8.ValidString(name):
		return errors.New("the file name must be valid UTF-8 and at most 255 bytes")
	case strings.ContainsAny(name, `/\:*?"<>|`) || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return errors.New("the file name may not hold a path separator, a control character or any of : * ? \" < > |")
	}
	return nil
}

// NamedStore is a Store that can set the content type of an upload and the file name a download
// saves as. The artifact routes use it when the store has it and fall back to the plain URLs when
// it has not.
type NamedStore interface {
	// PresignPutAs is PresignPut for an object of the given content type, which the uploader must send.
	PresignPutAs(ctx context.Context, key string, size int64, contentType string, ttl time.Duration) (string, error)
	// PresignGetAs is PresignGet with a Content-Disposition that saves the object as filename.
	PresignGetAs(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
}
