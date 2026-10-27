// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

func (j job) cache(route string, body any) resp {
	j.f.t.Helper()
	return j.f.do(req{method: "POST", path: agentAPI + "/cache/" + route, bearer: j.secret, body: body,
		headers: map[string]string{protocol.JobTokenHeader: j.token}})
}

func (j job) restore(key string, prefixes ...string) protocol.CacheRestoreResponse {
	j.f.t.Helper()
	var out protocol.CacheRestoreResponse
	decodeBody(j.f.t, j.cache("restore", protocol.CacheRestoreRequest{DispatchID: j.id, Key: key, RestoreKeys: prefixes}).want(http.StatusOK), &out)
	return out
}

// saveCache saves body under key through the routes and returns the commit answer, or the save
// answer when it hands out no URL.
func (j job) saveCache(key string, body []byte) resp {
	j.f.t.Helper()
	req := protocol.CacheSaveRequest{DispatchID: j.id, Key: key, Size: int64(len(body))}
	got := j.cache("save", req)
	var p protocol.CacheSaveResponse
	if got.Code != http.StatusOK {
		return got
	}
	if decodeBody(j.f.t, got, &p); p.URL == "" {
		return got
	}
	put, _ := http.NewRequest(http.MethodPut, p.URL, bytes.NewReader(body))
	r, err := http.DefaultClient.Do(put)
	if err != nil || r.StatusCode != http.StatusOK {
		j.f.t.Fatalf("PUT: %v %v", r, err)
	}
	r.Body.Close()
	return j.cache("commit", req)
}

func (f *artFixture) backdate(key string) {
	f.t.Helper()
	if _, err := f.pool.Exec(ctx, "UPDATE cache_entries SET created_at = created_at - interval '1 hour' WHERE key = $1", key); err != nil {
		f.t.Fatal(err)
	}
}

func fetch(t *testing.T, u string) string {
	t.Helper()
	r, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

// TestCacheRestore covers AE3 on the server and the scopes of R12 and KTD6.
func TestCacheRestore(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app") // default branch "main", short
	onMain := f.job(f.run(pl, "", store.NewRun{}))
	onMain.saveCache("npm|linux|abc", []byte("abc")).want(http.StatusCreated)
	onMain.saveCache("npm|linux|old", []byte("old")).want(http.StatusCreated)
	onMain.saveCache("npm|linux|new", []byte("new")).want(http.StatusCreated)
	f.backdate("npm|linux|old")

	feature := f.job(f.run(pl, "", store.NewRun{SourceBranch: "refs/heads/feature/x"}))
	got := feature.restore("npm|linux|abc", "npm|")
	if !got.Exact || got.Key != "npm|linux|abc" || got.Size != 3 || fetch(t, got.URL) != "abc" {
		t.Errorf("exact hit in the default scope: %+v", got)
	}
	if got = feature.restore("npm|linux|zzz", "pip|", "npm|linux|"); got.Exact || got.Key != "npm|linux|new" || fetch(t, got.URL) != "new" {
		t.Errorf("prefix hit in the default scope: %+v", got)
	}
	// The branch scope comes first, even with an older entry.
	feature.saveCache("npm|linux|feature", []byte("feature")).want(http.StatusCreated)
	f.backdate("npm|linux|feature")
	f.backdate("npm|linux|feature")
	if got = feature.restore("npm|linux|zzz", "npm|linux|"); got.Exact || got.Key != "npm|linux|feature" {
		t.Errorf("prefix hit in the branch scope: %+v", got)
	}
	if got = onMain.restore("npm|linux|feature"); got.URL != "" {
		t.Errorf("the default scope read a branch's entry: %+v", got)
	}
	if got = feature.restore("pip|linux|abc", "pip|"); got != (protocol.CacheRestoreResponse{}) {
		t.Errorf("miss: %+v", got)
	}

	// A pull request run saves into refs/pull/<n>/head.
	pr := f.job(f.run(pl, "", store.NewRun{Reason: "PullRequest", SourceBranch: "refs/pull/7/head",
		PullRequest: map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": false}}))
	pr.saveCache("pr|key", []byte("pr")).want(http.StatusCreated)
	var scope string
	if err := f.pool.QueryRow(ctx, "SELECT scope FROM cache_entries WHERE key = 'pr|key'").Scan(&scope); err != nil || scope != "refs/pull/7/head" {
		t.Errorf("pull request scope %q %v", scope, err)
	}
	if got = pr.restore("npm|linux|abc"); !got.Exact {
		t.Errorf("a pull request run did not fall back to the default branch: %+v", got)
	}
}

// TestCacheSave covers the first-save-wins rule of R13 and the commit checks of KTD6.
func TestCacheSave(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	j := f.job(f.run(pl, "", store.NewRun{}))
	j.saveCache("npm|a", []byte("first")).want(http.StatusCreated)

	var p protocol.CacheSaveResponse
	decodeBody(t, f.job(f.run(pl, "", store.NewRun{})).saveCache("npm|a", []byte("second")).want(http.StatusOK), &p)
	if p.URL != "" {
		t.Errorf("a second save of a key got a URL")
	}
	if got := j.restore("npm|a"); fetch(t, got.URL) != "first" {
		t.Errorf("the second save replaced the first")
	}

	// A commit whose object has another size, or is missing, is refused.
	decodeBody(t, j.cache("save", protocol.CacheSaveRequest{DispatchID: j.id, Key: "npm|b", Size: 5}).want(http.StatusOK), &p)
	put, _ := http.NewRequest(http.MethodPut, p.URL, bytes.NewReader([]byte("12345")))
	if r, err := http.DefaultClient.Do(put); err != nil {
		t.Fatal(err)
	} else {
		r.Body.Close()
	}
	if got := j.cache("commit", protocol.CacheSaveRequest{DispatchID: j.id, Key: "npm|b", Size: 4}); got.Code != http.StatusBadRequest ||
		!bytes.Contains(got.Body.Bytes(), []byte("size_mismatch")) {
		t.Errorf("wrong size: %d %s", got.Code, got.Body)
	}
	j.cache("save", protocol.CacheSaveRequest{DispatchID: j.id, Key: "npm|c", Size: 3}).want(http.StatusOK)
	j.cache("commit", protocol.CacheSaveRequest{DispatchID: j.id, Key: "npm|c", Size: 3}).want(http.StatusGone)
	for _, key := range []string{"npm|b", "npm|c"} {
		if got := j.restore(key); got.URL != "" {
			t.Errorf("refused commit of %s recorded", key)
		}
	}

	j.cache("save", protocol.CacheSaveRequest{DispatchID: j.id, Key: "big", Size: protocol.MaxArtifactSize + 1}).want(http.StatusBadRequest)
	j.cache("save", protocol.CacheSaveRequest{DispatchID: j.id, Key: "", Size: 1}).want(http.StatusBadRequest)
}

// TestCacheFork covers R14a on the server: a fork run neither restores nor saves.
func TestCacheFork(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	f.job(f.run(pl, "", store.NewRun{})).saveCache("npm|a", []byte("x")).want(http.StatusCreated)
	fork := f.job(f.run(pl, "", store.NewRun{Reason: "PullRequest", SourceBranch: "refs/pull/7/head", PullRequest: forkPR}))
	fork.cache("restore", protocol.CacheRestoreRequest{DispatchID: fork.id, Key: "npm|a"}).want(http.StatusForbidden)
	fork.cache("save", protocol.CacheSaveRequest{DispatchID: fork.id, Key: "npm|b", Size: 1}).want(http.StatusForbidden)
}
