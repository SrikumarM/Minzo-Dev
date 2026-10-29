// SPDX-License-Identifier: Apache-2.0

// Package objects reaches the S3-compatible object store that holds artifacts (ADR 0003, ADR 0017).
// The server presigns URLs for agents, checks sizes and deletes objects; it moves the bytes of
// plugin task bundles only (Bytes).
package objects

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strconv"
	"time"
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
