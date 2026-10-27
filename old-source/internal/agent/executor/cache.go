// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// PipelineCache@1 (docs/tasks/PipelineCache.md) restores a folder by key through presigned URLs
// and, from the post-job step the scheduler adds, saves it when there was no exact hit (R12 to
// R14a, KTD6, KTD7). The cache is a speed-up only: no failure of the server or the object store
// fails the job.

// cacheState is what a restore leaves for its post-job step: the key as resolved before the job's
// other steps ran, the folder, and why nothing is to be saved ("" to save).
type cacheState struct {
	key, path, skip string
}

// cacheFloor is the least time one cache download or upload attempt gets; tests shorten it, as
// they do reportTimes.
var cacheFloor = 2 * time.Minute

// cacheStalled is a cache transfer attempt that outran its own deadline. try stops on it: a
// stalled transfer would stall again, and the cache must not hold the job up (KTD11).
type cacheStalled struct{ d time.Duration }

func (e *cacheStalled) Error() string {
	return fmt.Sprintf("the transfer did not finish within %s", e.d)
}

// cacheTransfer runs one download or upload attempt of size bytes under the deadline
// cacheFloor + size at 1 MiB/s, and turns that deadline's expiry into a cacheStalled.
func cacheTransfer(ctx context.Context, size int64, do func(context.Context) error) error {
	d := cacheFloor + time.Duration(size>>20)*time.Second
	actx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	err := do(actx)
	if err != nil && ctx.Err() == nil && errors.Is(actx.Err(), context.DeadlineExceeded) {
		return &cacheStalled{d}
	}
	return err
}

func runPipelineCache(ctx context.Context, s *stepRun) (string, error) {
	if s.step.PostCache > 0 {
		saveCache(ctx, s)
		return protocol.Succeeded, nil
	}
	return restoreCache(ctx, s)
}

// cacheKeys resolves the key and each line of restoreKeys, stopping at the first that fails.
func cacheKeys(workDir, key, restoreKeys string) (string, []string, error) {
	k, err := cacheKey(workDir, key)
	if err != nil {
		return "", nil, err
	}
	var restore []string
	for _, l := range lines(restoreKeys) {
		p, err := cacheKey(workDir, l)
		if err != nil {
			return "", nil, err
		}
		restore = append(restore, p)
	}
	return k, restore, nil
}

// cacheKey resolves a key or a restore key by the key rules of the task page: segments split at
// |; a quoted segment is literal; a segment whose comma-separated globs match files under workDir
// becomes the sha256 of the sha256 of each file in path order; any other segment is literal.
func cacheKey(workDir, text string) (string, error) {
	segs := strings.Split(text, "|")
	for i, seg := range segs {
		seg = strings.TrimSpace(seg)
		segs[i] = seg
		if len(seg) >= 2 && seg[0] == '"' && seg[len(seg)-1] == '"' {
			segs[i] = seg[1 : len(seg)-1]
			continue
		}
		if seg == "" {
			continue
		}
		files, err := globFind(workDir, strings.ReplaceAll(seg, ",", "\n"), false, false)
		if err != nil {
			return "", fmt.Errorf("the key segment %s: %w", seg, err)
		}
		if len(files) == 0 {
			continue
		}
		h := sha256.New()
		for _, p := range files {
			sum, err := fileSHA256(p)
			if err != nil {
				return "", fmt.Errorf("the key segment %s: %w", seg, err)
			}
			fmt.Fprintf(h, "%s\n", sum)
		}
		segs[i] = hex.EncodeToString(h.Sum(nil))
	}
	return strings.Join(segs, "|"), nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// restoreCache resolves the key, looks it up and extracts a hit into path over what is there; it
// sets cacheHitVar to true, inexact or false. A run from a fork makes no cache request (R14a).
func restoreCache(ctx context.Context, s *stepRun) (string, error) {
	path, err := inputPath(s, "path")
	if err != nil {
		return "", err
	}
	hit := func(v string) {
		if name := s.inputs["cacheHitVar"]; name != "" {
			s.setVariable(name, v)
		}
	}
	// System.PullRequest.IsFork is a predefined variable a step cannot set; the server refuses a
	// fork's cache requests anyway.
	if fork, _ := s.j.vars.get("System.PullRequest.IsFork"); strings.EqualFold(fork, "true") {
		s.log("A run from a fork neither restores nor saves a cache")
		s.j.caches.Store(s.step.Seq, &cacheState{skip: "A run from a fork saves no cache"})
		hit("false")
		return protocol.Succeeded, nil
	}
	key, restore, err := cacheKeys(s.workDir, s.inputs["key"], s.inputs["restoreKeys"])
	req := protocol.CacheRestoreRequest{DispatchID: s.j.msg.DispatchID, Key: key, RestoreKeys: restore}
	if err != nil { // R24: a key that does not resolve is a miss, and nothing is saved under it
		s.log("The cache is a miss: " + err.Error())
		s.j.caches.Store(s.step.Seq, &cacheState{skip: "The cache key did not resolve, so nothing is saved"})
		hit("false")
		return protocol.Succeeded, nil
	}
	st := &cacheState{key: key, path: path}
	defer s.j.caches.Store(s.step.Seq, st)
	s.log("Resolved the cache key " + key)
	exact, err := s.downloadCache(ctx, req, path)
	switch {
	case err != nil:
		s.log("The cache is a miss: " + err.Error())
		s.stat("Cache hit", "miss")
		hit("false")
	case exact == nil:
		s.log("No cache entry matched the key or a restore key")
		s.stat("Cache hit", "miss")
		hit("false")
	case *exact:
		st.skip = "The cache had an exact hit on its key, so it is not saved again"
		hit("true")
	default:
		hit("inexact")
	}
	return protocol.Succeeded, nil
}

// downloadCache fetches the entry req finds to a file under _temp, checks its size and every entry,
// and only then extracts it into path. It returns nil for a miss, else whether the hit was exact.
// An error before the extraction leaves path as it was (KTD6).
func (s *stepRun) downloadCache(ctx context.Context, req protocol.CacheRestoreRequest, path string) (*bool, error) {
	start := time.Now()
	var res protocol.CacheRestoreResponse
	if err := s.try(ctx, "The cache lookup", func(ctx context.Context) (err error) {
		res, err = s.j.cfg.Client.CacheRestore(ctx, s.jobToken, req)
		s.m.Add(res.URL)
		return err
	}); err != nil {
		return nil, fmt.Errorf("look up the cache: %w", err)
	}
	if res.URL == "" {
		return nil, nil
	}
	tmp, err := os.CreateTemp(s.temp, "cache-*.tar.gz")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := s.try(ctx, "The cache download", func(ctx context.Context) error {
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := tmp.Truncate(0); err != nil {
			return err
		}
		return cacheTransfer(ctx, res.Size, func(ctx context.Context) error { return storeGet(ctx, res.URL, tmp, res.Size+1) })
	}); err != nil {
		return nil, fmt.Errorf("download the cache entry %s: %w", res.Key, err)
	}
	if fi, err := tmp.Stat(); err != nil {
		return nil, err
	} else if fi.Size() != res.Size {
		return nil, fmt.Errorf("the cache entry %s has %d bytes, not %d", res.Key, fi.Size(), res.Size)
	}
	files, err := scanArchive(ctx, tmp.Name())
	if err != nil {
		return nil, fmt.Errorf("the cache entry %s is not extracted: %w", res.Key, err)
	}
	root, err := openDest(path, "", false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if _, err := extractArchive(ctx, tmp.Name(), root, func(string) bool { return true }); err != nil {
		return nil, fmt.Errorf("extract the cache entry %s: %w", res.Key, err)
	}
	s.log(fmt.Sprintf("Restored %d files of the cache entry %s to %s", files, res.Key, path))
	kind := "restore key"
	if res.Exact {
		kind = "exact"
	}
	s.stat("Cache hit", kind)
	s.stat("Matched key", res.Key)
	s.stat("Size", sizeText(res.Size))
	s.stat("Files", strconv.Itoa(files))
	s.stat("Restore duration", durationText(time.Since(start)))
	return &res.Exact, nil
}

// saveCache is the post-job step: it packs the folder of its restore step and saves it under the
// key that step resolved, unless there was an exact hit (R13). Every failure is a warning (R14a).
func saveCache(ctx context.Context, s *stepRun) {
	v, ok := s.j.caches.Load(s.step.PostCache)
	if !ok {
		s.log("The cache step did not run or resolved no key, so nothing is saved")
		return
	}
	st := v.(*cacheState)
	if st.skip != "" {
		s.log(st.skip)
		return
	}
	if err := s.uploadCache(ctx, st); err != nil {
		s.warn("the cache was not saved: " + err.Error())
	}
}

func (s *stepRun) uploadCache(ctx context.Context, st *cacheState) error {
	if _, err := os.Stat(st.path); err != nil {
		return fmt.Errorf("the path to cache cannot be read: %w", err)
	}
	tmp, err := os.CreateTemp(s.temp, "cache-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size := &sizeCap{}
	w := bufio.NewWriterSize(io.MultiWriter(size, tmp), 1<<20)
	packed, err := packArchive(ctx, st.path, w)
	if err != nil {
		return fmt.Errorf("pack %s: %w", st.path, err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("pack %s: %w", st.path, err)
	}
	req := protocol.CacheSaveRequest{DispatchID: s.j.msg.DispatchID, Key: st.key, Size: size.n}
	start, held := time.Now(), false
	if err := s.try(ctx, "The cache upload", func(ctx context.Context) error {
		res, err := s.j.cfg.Client.CacheSave(ctx, s.jobToken, req)
		s.m.Add(res.URL)
		if held = err == nil && res.URL == ""; err != nil || held {
			return err
		}
		return cacheTransfer(ctx, size.n, func(ctx context.Context) error {
			return storePut(ctx, res.URL, io.NewSectionReader(tmp, 0, size.n), size.n)
		})
	}); err != nil {
		return err
	}
	if held {
		s.log("The cache already holds the key " + st.key + ", so it is not saved again")
		return nil
	}
	if err := s.try(ctx, "The cache commit", func(ctx context.Context) error {
		return s.j.cfg.Client.CacheCommit(ctx, s.jobToken, req)
	}); err != nil {
		return err
	}
	s.log(fmt.Sprintf("Saved %s under the cache key %s (%d bytes)", st.path, st.key, size.n))
	s.stat("Size", sizeText(size.n))
	s.stat("Files", strconv.FormatInt(packed.files, 10))
	s.stat("Save duration", durationText(time.Since(start)))
	return nil
}
