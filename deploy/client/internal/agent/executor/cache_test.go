// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// fakeCache is the cache side of fakeReports: one scope, whose committed entries live in the fake
// object store; a key saved earlier is older.
type fakeCache struct {
	cacheKeys []string          // committed keys, oldest first
	cacheObjs map[string]string // object key by committed key
	saves     []protocol.CacheSaveRequest
}

func cacheObject(key string, dispatch int64) string {
	return fmt.Sprintf("cache/%x/%d.tar.gz", sha256.Sum256([]byte(key)), dispatch)
}

func (f *fakeReports) CacheRestore(ctx context.Context, _ string, r protocol.CacheRestoreRequest) (protocol.CacheRestoreResponse, error) {
	var out protocol.CacheRestoreResponse
	if err := f.artifactCall(ctx, "cache restore"); err != nil {
		return out, err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	found := ""
	if _, ok := f.cacheObjs[r.Key]; ok {
		found, out.Exact = r.Key, true
	}
	for _, p := range r.RestoreKeys {
		for i := len(f.cacheKeys) - 1; i >= 0 && found == ""; i-- {
			if strings.HasPrefix(f.cacheKeys[i], p) {
				found = f.cacheKeys[i]
			}
		}
	}
	if found == "" {
		return out, nil
	}
	b, _ := f.store.Get(f.cacheObjs[found])
	out.Key, out.Size = found, int64(len(b))
	var err error
	out.URL, err = f.store.PresignGet(ctx, f.cacheObjs[found], protocol.ArtifactURLTTL)
	if f.mangle != nil {
		out.URL = f.mangle(out.URL)
	}
	return out, err
}

func (f *fakeReports) CacheSave(ctx context.Context, _ string, r protocol.CacheSaveRequest) (protocol.CacheSaveResponse, error) {
	var out protocol.CacheSaveResponse
	if err := f.artifactCall(ctx, "cache save"); err != nil {
		return out, err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	f.saves = append(f.saves, r)
	if _, ok := f.cacheObjs[r.Key]; ok {
		return out, nil
	}
	var err error
	out.URL, err = f.store.PresignPut(ctx, cacheObject(r.Key, r.DispatchID), r.Size, protocol.ArtifactURLTTL)
	return out, err
}

func (f *fakeReports) CacheCommit(ctx context.Context, _ string, r protocol.CacheSaveRequest) error {
	if err := f.artifactCall(ctx, "cache commit"); err != nil {
		return err
	}
	f.amu.Lock()
	defer f.amu.Unlock()
	obj := cacheObject(r.Key, r.DispatchID)
	if b, ok := f.store.Get(obj); !ok || int64(len(b)) != r.Size {
		return statusErr(http.StatusBadRequest)
	}
	f.putCacheLocked(r.Key, obj)
	return nil
}

func (f *fakeReports) putCacheLocked(key, obj string) {
	if f.cacheObjs == nil {
		f.cacheObjs = map[string]string{}
	}
	if _, ok := f.cacheObjs[key]; !ok {
		f.cacheObjs[key] = obj
		f.cacheKeys = append(f.cacheKeys, key)
	}
}

func (f *fakeReports) seedCache(t *testing.T, key string, entries ...tarEntry) {
	t.Helper()
	obj := cacheObject(key, 1)
	f.store.Put(obj, tarGz(t, entries...))
	f.amu.Lock()
	defer f.amu.Unlock()
	f.putCacheLocked(key, obj)
}

func cacheStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "PipelineCache", "version": "1.0.0"}, "displayName", "cache")
}

func postCacheStep(seq int) map[string]any {
	return fakeStep(map[string]string{}, "task", map[string]string{"name": "PipelineCache", "version": "1.0.0"},
		"displayName", "Post-job: cache", "postCache", seq)
}

// newWriteTask registers Write@1, which writes text to file under System.DefaultWorkingDirectory.
func newWriteTask(t *testing.T) {
	taskRunners["Write@1"] = func(_ context.Context, s *stepRun) (string, error) {
		writeTree(t, s.workDir, map[string]string{s.inputs["file"]: s.inputs["text"]})
		return protocol.Succeeded, nil
	}
	t.Cleanup(func() { delete(taskRunners, "Write@1") })
}

func writeStep(file, text string) map[string]any {
	return fakeStep(map[string]string{"file": file, "text": text}, "task", map[string]string{"name": "Write", "version": "1.0.0"})
}

// filesHash is a key segment's value for files with these contents, in path order.
func filesHash(contents ...string) string {
	h := sha256.New()
	for _, c := range contents {
		sum := sha256.Sum256([]byte(c))
		fmt.Fprintf(h, "%s\n", hex.EncodeToString(sum[:]))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// npmInputs key on a lockfile, which cacheWork's sources hold with v1.
var npmInputs = map[string]string{"key": `npm | "$(Agent.Name)" | package-lock.json`, "path": "deps", "cacheHitVar": "HIT"}

func npmKey() string { return "npm|a1|" + filesHash("v1") }

// cacheWork is a work folder whose sources hold files.
func cacheWork(t *testing.T, files map[string]string) (work, src string) {
	work = t.TempDir()
	src = filepath.Join(work, "12", "s")
	writeTree(t, src, files)
	return work, src
}

func wantHit(t *testing.T, f *fakeReports, seq int, want string) {
	t.Helper()
	if got := f.stepOutput(t, seq); !slices.Contains(got, "hit="+want) {
		t.Errorf("cacheHitVar lines %q, want hit=%s", got, want)
	}
}

func TestCacheKey(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package-lock.json": "v1", "a/x.lock": "x", "b/y.lock": "y"})
	for text, want := range map[string]string{
		`npm | "Linux" | package-lock.json`: "npm|Linux|" + filesHash("v1"),
		`"package-lock.json"`:               "package-lock.json",
		`locks|b/*.lock, a/*.lock`:          "locks|" + filesHash("x", "y"),
		`none | missing.json`:               "none|missing.json",
	} {
		if got, err := cacheKey(dir, text); err != nil || got != want {
			t.Errorf("cacheKey(%s) = %q %v, want %q", text, got, err, want)
		}
	}
}

// TestCacheMissSaves: a miss sets false, and the post-job step saves the folder under the key the
// restore resolved, though a later step changed the lockfile (R13, KTD7).
func TestCacheMissSaves(t *testing.T) {
	newFakeTask(t)
	newWriteTask(t)
	f := newArtifactReports(t)
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), writeStep("deps/pkg.txt", "pkg"), writeStep("package-lock.json", "v2"),
		fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 4, "false")
	if !slices.Equal(f.cacheKeys, []string{npmKey()}) {
		t.Fatalf("saved keys %q, want [%s]", f.cacheKeys, npmKey())
	}
	b, _ := f.store.Get(f.cacheObjs[npmKey()])
	if got := archiveEntries(t, b); len(got) != 1 || !strings.HasPrefix(got[0], "pkg.txt ") {
		t.Errorf("saved archive %q", got)
	}
}

// TestCacheNoSaveAfterFailure covers AE4.
func TestCacheNoSaveAfterFailure(t *testing.T) {
	newFakeTask(t)
	f := newArtifactReports(t)
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), fakeStep(map[string]string{"result": protocol.Failed}), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Failed, protocol.Skipped)
	if got := f.artifactCalls(); !slices.Equal(got, []string{"cache restore"}) {
		t.Errorf("calls %q", got)
	}
}

// TestCacheExactHit covers AE3 on the agent: the entry lands in a path that holds files, over
// them, and nothing is saved.
func TestCacheExactHit(t *testing.T) {
	newFakeTask(t)
	f := newArtifactReports(t)
	f.seedCache(t, npmKey(), file("pkg.txt", "cached"), file("sub/new.txt", "n"))
	work, src := cacheWork(t, map[string]string{"package-lock.json": "v1", "deps/pkg.txt": "old", "deps/keep.txt": "k"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 2, "true")
	deps := filepath.Join(src, "deps")
	if got := tree(t, deps); !slices.Equal(got, []string{"keep.txt", "pkg.txt", "sub/", "sub/new.txt"}) {
		t.Errorf("path %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(deps, "pkg.txt")); string(b) != "cached" {
		t.Errorf("pkg.txt %q", b)
	}
	if got := f.artifactCalls(); !slices.Equal(got, []string{"cache restore"}) {
		t.Errorf("calls %q", got)
	}
}

// TestCacheInexactHit: a restore key hit sets inexact, and the post-job step saves under the key.
func TestCacheInexactHit(t *testing.T) {
	newFakeTask(t)
	f := newArtifactReports(t)
	f.seedCache(t, "npm|a1|old", file("pkg.txt", "old"))
	work, src := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	in := map[string]string{"restoreKeys": "\n  npm | \"$(Agent.Name)\"\n"}
	for k, v := range npmInputs {
		in[k] = v
	}
	runInWork(t, f, work, fakeMessage(cacheStep(in), fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 2, "inexact")
	if got := tree(t, filepath.Join(src, "deps")); !slices.Equal(got, []string{"pkg.txt"}) {
		t.Errorf("path %q", got)
	}
	if !slices.Equal(f.cacheKeys, []string{"npm|a1|old", npmKey()}) {
		t.Errorf("keys %q", f.cacheKeys)
	}
}

// TestCacheFailedDownload: a download the store refuses is a miss that leaves path as it was, and
// the post-job step still saves (R14a).
func TestCacheFailedDownload(t *testing.T) {
	newFakeTask(t)
	f := newArtifactReports(t)
	f.seedCache(t, npmKey(), file("pkg.txt", "cached"))
	f.store.FailNext(http.StatusForbidden)
	work, src := cacheWork(t, map[string]string{"package-lock.json": "v1", "deps/keep.txt": "k"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 2, "false")
	if got := tree(t, filepath.Join(src, "deps")); !slices.Equal(got, []string{"keep.txt"}) {
		t.Errorf("path %q", got)
	}
	if got := f.artifactCalls(); !slices.Equal(got, []string{"cache restore", "cache save"}) {
		t.Errorf("calls %q", got)
	}
}

// TestCacheFork covers R14a on the agent: no cache request, false, nothing saved.
func TestCacheFork(t *testing.T) {
	newFakeTask(t)
	f := newArtifactReports(t)
	f.seedCache(t, npmKey(), file("pkg.txt", "cached"))
	work, src := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	msg := fakeMessage(cacheStep(npmInputs), fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1))
	msg["variables"].(map[string]string)["System.PullRequest.IsFork"] = "True"
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 2, "false")
	if got := f.artifactCalls(); len(got) != 0 {
		t.Errorf("calls %q", got)
	}
	if got := tree(t, filepath.Join(src, "deps")); got != nil {
		t.Errorf("path %q", got)
	}
}

// TestCacheKeyUnreadable covers AE2: a key or restore-key segment naming a file that cannot be
// read is a logged miss naming the segment; the step succeeds and nothing is saved (R24).
func TestCacheKeyUnreadable(t *testing.T) {
	for name, in := range map[string]map[string]string{
		"key":         {"key": "deps | locks/**"},
		"restore key": {"key": "deps | ok.lock", "restoreKeys": "deps | locks/**"},
	} {
		t.Run(name, func(t *testing.T) {
			newFakeTask(t)
			newWriteTask(t)
			f := newArtifactReports(t)
			work, src := cacheWork(t, map[string]string{"ok.lock": "v1", "locks/a.lock": "a"})
			// A dangling link, not a chmod 000 file: the tests run as root.
			if err := os.Symlink(filepath.Join(src, "gone"), filepath.Join(src, "locks", "b.lock")); err != nil {
				t.Skip("cannot create links here:", err)
			}
			in["path"], in["cacheHitVar"] = "deps", "HIT"
			runInWork(t, f, work, fakeMessage(cacheStep(in), writeStep("deps/pkg.txt", "pkg"),
				fakeStep(map[string]string{"out": "hit=$(HIT)"}), postCacheStep(1)))
			wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
			wantHit(t, f, 3, "false")
			if got := f.stepOutput(t, 1); !slices.ContainsFunc(got, func(s string) bool {
				return strings.Contains(s, "The cache is a miss") && strings.Contains(s, "locks/**")
			}) {
				t.Errorf("lines %q", got)
			}
			if got := f.artifactCalls(); len(got) != 0 {
				t.Errorf("calls %q", got)
			}
		})
	}
}

// TestCacheBadPathFails: a bad path input is a pipeline bug, so it stays a step error (KTD11).
func TestCacheBadPathFails(t *testing.T) {
	f := newArtifactReports(t)
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(map[string]string{"key": "npm"})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "the input path is required")
}

// shortCacheFloor shortens the least deadline of a cache transfer attempt for one test.
func shortCacheFloor(t *testing.T) {
	saved := cacheFloor
	cacheFloor = 300 * time.Millisecond
	t.Cleanup(func() { cacheFloor = saved })
}

// TestCacheStalledDownload: a download that outruns its deadline is a logged miss after one
// attempt, and the step succeeds (R25).
func TestCacheStalledDownload(t *testing.T) {
	newFakeTask(t)
	shortCacheFloor(t)
	f := newArtifactReports(t)
	f.seedCache(t, npmKey(), file("pkg.txt", "cached"))
	defer f.store.Hold()()
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), fakeStep(map[string]string{"out": "hit=$(HIT)"})))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	wantHit(t, f, 2, "false")
	if got := f.store.Requests(); len(got) != 1 {
		t.Errorf("%d store requests, want 1", len(got))
	}
	if got := f.stepOutput(t, 1); !slices.ContainsFunc(got, func(s string) bool {
		return strings.Contains(s, "The cache is a miss") && strings.Contains(s, "did not finish")
	}) {
		t.Errorf("lines %q", got)
	}
}

// TestCacheStalledUpload: an upload that outruns its deadline is the warning after one attempt.
func TestCacheStalledUpload(t *testing.T) {
	newFakeTask(t)
	newWriteTask(t)
	shortCacheFloor(t)
	f := newArtifactReports(t)
	defer f.store.Hold()()
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), writeStep("deps/pkg.txt", "pkg"), postCacheStep(1)))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wantIssue(t, f, 3, "the cache was not saved")
	wantIssue(t, f, 3, "did not finish")
	if got := f.store.Requests(); len(got) != 1 || got[0].Method != http.MethodPut {
		t.Errorf("store requests %+v, want one PUT", got)
	}
	if got := f.artifactCalls(); !slices.Equal(got, []string{"cache restore", "cache save"}) || len(f.cacheKeys) != 0 {
		t.Errorf("calls %q, keys %q", got, f.cacheKeys)
	}
}

// TestDownloadRetriesAPITimeout: try stops on a cache transfer's own deadline only, so an agent
// API call that timed out is still tried again (KTD11).
func TestDownloadRetriesAPITimeout(t *testing.T) {
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("a.txt", "a")))
	timedOut := false
	f.hook = func(_ context.Context, kind string) error {
		if kind == "presign get" && !timedOut {
			timedOut = true // as the agent client answers when its own 30 s run out
			return &url.Error{Op: "Post", URL: "http://server/api/agent/artifacts/presign", Err: context.DeadlineExceeded}
		}
		return nil
	}
	runInWork(t, f, t.TempDir(), downloadJob(map[string]string{}))
	wantResults(t, f, protocol.Succeeded)
	if got := f.artifactCalls(); !slices.Equal(got, []string{"resolve", "presign get", "presign get"}) {
		t.Errorf("calls %q", got)
	}
}
