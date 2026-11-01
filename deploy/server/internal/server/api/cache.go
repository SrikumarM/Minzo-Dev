// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/store"
)

var (
	errCacheSize = &apiError{status: http.StatusBadRequest, code: "size_mismatch",
		msg: "the stored object's size differs from the reported size"}
	errCacheExpired = &apiError{status: http.StatusGone, code: "expired", msg: "the upload expired before commit"}
)

// cacheObjectKey is the object key of a cache archive: cache/<pipelineId>/<sha256(scope|key)>/<dispatchId>.tar.gz
// (KTD6). The hash keeps any key one path segment; the dispatch keeps two saves of a key apart.
// shortcut: no route purges a pipeline's cache, entries leave only 7 days after their save; add a
// purge by pipeline, scope and key prefix when a bad entry must go sooner (TD-73).
func cacheObjectKey(pipeline int64, scope, key string, dispatch int64) string {
	return fmt.Sprintf("cache/%d/%x/%d.tar.gz", pipeline, sha256.Sum256([]byte(scope+"|"+key)), dispatch)
}

func checkCacheKey(key string) error {
	if key == "" || len(key) > protocol.MaxCacheKey || !utf8.ValidString(key) || strings.ContainsRune(key, 0) {
		return badRequest("a cache key or restore key must be 1 to %d bytes of UTF-8 text", protocol.MaxCacheKey)
	}
	return nil
}

// cacheScopes gates dispatch id and returns its job key, its run and the scopes the run reads: its
// own branch ref, where it also saves, then its pipeline's default branch (KTD6). A pull request
// run's branch is refs/pull/<n>/head. A fork run is refused, so it neither reads what trusted
// runs cached nor plants an entry they restore (R14a).
func (s *Server) cacheScopes(c *agentCall, id int64) (store.JobKey, store.Run, []string, error) {
	k, err := tokenKey(c, id)
	if err != nil {
		return k, store.Run{}, nil, err
	}
	ctx := c.r.Context()
	run, err := store.JobRun(ctx, s.pool, k)
	if err != nil {
		return k, run, nil, jobError(err)
	}
	if run.IsFork() {
		return k, run, nil, forbidden("fork", "a pull request run from a fork has no cache")
	}
	p, err := store.PipelineByID(ctx, s.pool, run.PipelineID)
	if err != nil {
		return k, run, nil, err
	}
	def := p.DefaultBranch
	if !strings.HasPrefix(def, "refs/") {
		def = "refs/heads/" + def
	}
	if run.SourceBranch == "" || run.SourceBranch == def {
		return k, run, []string{def}, nil
	}
	return k, run, []string{run.SourceBranch, def}, nil
}

// restoreCache finds the entry a PipelineCache@1 step restores (R12): key in each scope, then each
// restore key prefix in each scope, the newest entry per prefix. A miss answers an empty body.
func (s *Server) restoreCache(c *agentCall) error {
	var req protocol.CacheRestoreRequest
	if err := readJSON(c.w, c.r, &req); err != nil {
		return err
	}
	for _, key := range append([]string{req.Key}, req.RestoreKeys...) {
		if err := checkCacheKey(key); err != nil {
			return err
		}
	}
	_, run, scopes, err := s.cacheScopes(c, req.DispatchID)
	if err != nil {
		return err
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	find := func(key string, prefix bool) (store.CacheEntry, error) {
		for _, scope := range scopes {
			e, err := store.FindCache(ctx, s.pool, run.PipelineID, scope, key, prefix)
			if !errors.Is(err, store.ErrNotFound) {
				return e, err
			}
		}
		return store.CacheEntry{}, store.ErrNotFound
	}
	e, err := find(req.Key, false)
	exact := err == nil
	for _, p := range req.RestoreKeys {
		if !errors.Is(err, store.ErrNotFound) {
			break
		}
		e, err = find(p, true)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(c.w, http.StatusOK, protocol.CacheRestoreResponse{})
		return nil
	} else if err != nil {
		return err
	}
	_ = store.TouchCache(ctx, s.pool, e.ID) // best effort: it only orders the size cap's eviction
	u, err := st.PresignGet(ctx, e.ObjectKey, protocol.ArtifactURLTTL)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, protocol.CacheRestoreResponse{URL: u, Key: e.Key, Size: e.Size, Exact: exact})
	return nil
}

// cacheEntry checks a save or commit body and returns its job key and the entry it would add.
func (s *Server) cacheEntry(c *agentCall, req *protocol.CacheSaveRequest) (store.JobKey, store.NewCacheEntry, error) {
	if err := readJSON(c.w, c.r, req); err != nil {
		return store.JobKey{}, store.NewCacheEntry{}, err
	}
	if err := checkCacheKey(req.Key); err != nil {
		return store.JobKey{}, store.NewCacheEntry{}, err
	}
	if req.Size < 0 || req.Size > protocol.MaxArtifactSize {
		return store.JobKey{}, store.NewCacheEntry{}, badRequest("a cache archive must be at most %d bytes", int64(protocol.MaxArtifactSize))
	}
	k, run, scopes, err := s.cacheScopes(c, req.DispatchID)
	if err != nil {
		return k, store.NewCacheEntry{}, err
	}
	return k, store.NewCacheEntry{PipelineID: run.PipelineID, Scope: scopes[0], Key: req.Key,
		ObjectKey: cacheObjectKey(run.PipelineID, scopes[0], req.Key, k.Dispatch), Size: req.Size}, nil
}

// saveCache hands out the upload URL of a cache entry in the run's own scope, or an empty body
// when the scope holds the key already: the first save wins (R13).
func (s *Server) saveCache(c *agentCall) error {
	var req protocol.CacheSaveRequest
	k, e, err := s.cacheEntry(c, &req)
	if err != nil {
		return err
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	held, err := store.MarkCacheSave(ctx, s.pool, k, e)
	if err != nil {
		return jobError(err)
	}
	if held {
		writeJSON(c.w, http.StatusOK, protocol.CacheSaveResponse{})
		return nil
	}
	u, err := st.PresignPut(ctx, e.ObjectKey, e.Size, protocol.ArtifactURLTTL)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, protocol.CacheSaveResponse{URL: u})
	return nil
}

// commitCache records an uploaded cache entry once the stored object has the reported size:
// 201 when it was added, 200 when this upload was committed already or another save won.
func (s *Server) commitCache(c *agentCall) error {
	var req protocol.CacheSaveRequest
	k, e, err := s.cacheEntry(c, &req)
	if err != nil {
		return err
	}
	st, err := s.objectStore()
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	switch size, err := st.Size(ctx, e.ObjectKey); {
	case errors.Is(err, objects.ErrNotFound):
		return errCacheExpired
	case err != nil:
		return err
	case size != e.Size:
		return errCacheSize
	}
	created, err := store.CommitCache(ctx, s.pool, k, e)
	switch {
	case errors.Is(err, store.ErrExpired):
		return errCacheExpired
	case err != nil:
		return jobError(err)
	case created:
		writeJSON(c.w, http.StatusCreated, struct{}{})
	default:
		writeJSON(c.w, http.StatusOK, struct{}{})
	}
	return nil
}
