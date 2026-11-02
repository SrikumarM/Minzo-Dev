// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

const relSHA = "0123456789abcdef0123456789abcdef01234567"

type relCall struct {
	method, path, query, auth, ctype string
	length                           int64
	body                             []byte
}

// relHost is a fake github or gitlab API that records every call and answers by "METHOD path"
// (the escaped path); an unknown route answers 404.
type relHost struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []relCall
	routes map[string]http.HandlerFunc
}

func newRelHost(t *testing.T) *relHost {
	h := &relHost{routes: map[string]http.HandlerFunc{}}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.calls = append(h.calls, relCall{r.Method, r.URL.EscapedPath(), r.URL.RawQuery,
			cmp.Or(r.Header.Get("Authorization"), r.Header.Get("Private-Token")), r.Header.Get("Content-Type"), r.ContentLength, b})
		fn := h.routes[r.Method+" "+r.URL.EscapedPath()]
		h.mu.Unlock()
		if fn == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
			return
		}
		fn(w, r)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *relHost) on(route string, v any) {
	h.routes[route] = func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(v) }
}

func (h *relHost) fail(route string, code int, body string) {
	h.routes[route] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code); _, _ = w.Write([]byte(body)) }
}

// paged answers page n of route with pages[n-1], an empty list after the last.
func (h *relHost) paged(route string, pages ...any) {
	h.routes[route] = func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if r.URL.Query().Get("per_page") != "100" || n < 1 {
			w.WriteHeader(400)
			return
		}
		var v any = []any{}
		if n <= len(pages) {
			v = pages[n-1]
		}
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (h *relHost) find(method, path string) []relCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []relCall
	for _, c := range h.calls {
		if c.method == method && c.path == path {
			out = append(out, c)
		}
	}
	return out
}

func (h *relHost) count(method string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if c.method == method {
			n++
		}
	}
	return n
}

// body is the JSON body of the only method call to path.
func (h *relHost) body(t *testing.T, method, path string) map[string]any {
	t.Helper()
	cs := h.find(method, path)
	if len(cs) != 1 {
		t.Fatalf("%s %s called %d times, want 1; calls %v", method, path, len(cs), h.calls)
	}
	var m map[string]any
	if err := json.Unmarshal(cs[0].body, &m); err != nil {
		t.Fatalf("%s %s body %q: %v", method, path, cs[0].body, err)
	}
	return m
}

// relRun runs GitReleaseManage@1 with in against a connection "git" of kind on h.
func relRun(t *testing.T, h *relHost, kind string, in map[string]string) *fakeReports {
	t.Helper()
	newFakeTask(t)
	m := fakeMessage(installStep("GitReleaseManage", in))
	m["connections"] = map[string]protocol.Connection{"git": {Kind: kind, URL: h.srv.URL, Auth: protocol.ConnectionAuth{Token: "host-tok"}}}
	vars := m["variables"].(map[string]string)
	vars["Build.SourceVersion"], vars["Build.Repository.Name"] = relSHA, "acme/cli"
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), m)
	return f
}

func relIn(kv ...string) map[string]string {
	in := map[string]string{"gitConnection": "git", "addChangeLog": "false", "assets": ""}
	for i := 0; i+1 < len(kv); i += 2 {
		in[kv[i]] = kv[i+1]
	}
	return in
}

func relFails(t *testing.T, f *fakeReports, text string) {
	t.Helper()
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, text) {
		t.Fatalf("issues %q, want %q", issueTexts(f.record(1).Issues), text)
	}
}

func relOK(t *testing.T, f *fakeReports) {
	t.Helper()
	if r := f.results(1)[0]; r == protocol.Failed || r == "" {
		t.Fatalf("result %q, issues %q", r, issueTexts(f.record(1).Issues))
	}
}

const ghRepo = "/api/v3/repos/acme/cli"
const glProject = "/api/v4/projects/acme%2Fcli"

func ghTags(h *relHost) {
	var page1 []any
	for i := range 100 {
		page1 = append(page1, map[string]any{"name": fmt.Sprintf("old-%d", i), "commit": map[string]string{"sha": "ffff"}})
	}
	h.paged("GET "+ghRepo+"/tags", page1, []any{
		map[string]any{"name": "v1.2.0", "commit": map[string]string{"sha": relSHA}},
		map[string]any{"name": "build-7", "commit": map[string]string{"sha": relSHA}},
	})
	h.on("GET "+ghRepo+"/commits/main", map[string]string{"sha": relSHA})
	h.on("POST "+ghRepo+"/releases", map[string]any{"id": 5, "tag_name": "v1.2.0"})
}

// TestGitReleaseCreateGitTag: target main resolves to its commit, the tags are paged, and the
// tag that tagPattern matches as a whole names the release.
func TestGitReleaseCreateGitTag(t *testing.T) {
	h := newRelHost(t)
	ghTags(h)
	f := relRun(t, h, "github", relIn("target", "main", "tagPattern", `v1\..*`))
	relOK(t, f)
	b := h.body(t, "POST", ghRepo+"/releases")
	want := map[string]any{"tag_name": "v1.2.0", "target_commitish": "main", "name": "v1.2.0", "body": "", "draft": false,
		"prerelease": false, "make_latest": "true"}
	if fmt.Sprint(b) != fmt.Sprint(want) {
		t.Errorf("create body %v, want %v", b, want)
	}
	if c := h.find("POST", ghRepo+"/releases")[0]; c.auth != "Bearer host-tok" {
		t.Errorf("Authorization %q", c.auth)
	}

	// tagPattern v1 does not match v1.2.0 as a whole: no release, a warning.
	h = newRelHost(t)
	ghTags(h)
	f = relRun(t, h, "github", relIn("target", "main", "tagPattern", "v1"))
	relOK(t, f)
	if h.count("POST") != 0 || !issueWith(f, 1, "has no tag that matches tagPattern 'v1', so no release is created") {
		t.Errorf("posts %d, issues %q", h.count("POST"), issueTexts(f.record(1).Issues))
	}

	// Two tags and no pattern: the task cannot pick.
	h = newRelHost(t)
	ghTags(h)
	relFails(t, relRun(t, h, "github", relIn("target", "main")), "more than one tag: v1.2.0, build-7")
}

// TestGitReleaseCreateUserTag: the tag input, title, flags and inline notes go to the host; a
// release that exists already fails clearly, another host error fails with the host's answer.
func TestGitReleaseCreateUserTag(t *testing.T) {
	h := newRelHost(t)
	h.on("POST "+ghRepo+"/releases", map[string]any{"id": 6})
	f := relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v2", "title", "Two", "isDraft", "true",
		"isPreRelease", "true", "makeLatest", "legacy", "releaseNotesSource", "inline", "releaseNotesInline", "Hello"))
	relOK(t, f)
	b := h.body(t, "POST", ghRepo+"/releases")
	want := map[string]any{"tag_name": "v2", "target_commitish": relSHA, "name": "Two", "body": "Hello", "draft": true,
		"prerelease": true, "make_latest": "legacy"}
	if fmt.Sprint(b) != fmt.Sprint(want) {
		t.Errorf("create body %v, want %v", b, want)
	}
	relFails(t, relRun(t, newRelHost(t), "github", relIn("tagSource", "userSpecifiedTag")), "the input tag is required when tagSource = userSpecifiedTag")

	h = newRelHost(t)
	h.fail("POST "+ghRepo+"/releases", 422, `{"message":"Validation Failed","errors":[{"resource":"Release","code":"already_exists","field":"tag_name"}]}`)
	relFails(t, relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v2")), "a release for tag 'v2' already exists")

	h = newRelHost(t)
	h.fail("POST "+ghRepo+"/releases", 500, `{"message":"boom"}`)
	relFails(t, relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v2")), `answered 500 Internal Server Error: {"message":"boom"}`)
}

// TestGitReleaseEditDraft: releases/tags/<tag> leaves drafts out, so the release is found by
// paging the list, and only the set field is patched.
func TestGitReleaseEditDraft(t *testing.T) {
	h := newRelHost(t)
	var page1 []any
	for i := range 100 {
		page1 = append(page1, map[string]any{"id": i + 100, "tag_name": fmt.Sprintf("x%d", i)})
	}
	h.paged("GET "+ghRepo+"/releases", page1, []any{map[string]any{"id": 33, "tag_name": "v3", "draft": true}})
	h.on("PATCH "+ghRepo+"/releases/33", map[string]any{"id": 33})
	f := relRun(t, h, "github", relIn("action", "edit", "tag", "v3", "isDraft", "false"))
	relOK(t, f)
	if b := h.body(t, "PATCH", ghRepo+"/releases/33"); fmt.Sprint(b) != "map[draft:false]" {
		t.Errorf("patch body %v, want only draft", b)
	}
	if len(h.find("GET", ghRepo+"/releases/tags/v3")) != 1 {
		t.Error("releases/tags/v3 was not tried first")
	}

	// title, notes and makeLatest set: those three go.
	h = newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v3", map[string]any{"id": 34, "tag_name": "v3"})
	h.on("PATCH "+ghRepo+"/releases/34", map[string]any{})
	notes := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(notes, []byte("From file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	relOK(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v3", "title", "Three", "releaseNotesFilePath", notes, "makeLatest", "false")))
	if b := h.body(t, "PATCH", ghRepo+"/releases/34"); fmt.Sprint(b) != "map[body:From file\n make_latest:false name:Three]" {
		t.Errorf("patch body %v", b)
	}

	h = newRelHost(t)
	h.paged("GET " + ghRepo + "/releases")
	relFails(t, relRun(t, h, "github", relIn("action", "edit", "tag", "nope")), "the repository has no release with tag 'nope'")
	h = newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v3", map[string]any{"id": 34, "tag_name": "v3"})
	relFails(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v3", "releaseNotesFilePath", filepath.Join(t.TempDir(), "missing.md"))),
		"read releaseNotesFilePath")
	if h.count("PATCH") != 0 {
		t.Error("patched without notes")
	}
}

// TestGitReleaseDelete deletes the release by id on github and by tag on gitlab; the tag stays.
func TestGitReleaseDelete(t *testing.T) {
	h := newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v4", map[string]any{"id": 44, "tag_name": "v4"})
	h.on("DELETE "+ghRepo+"/releases/44", nil)
	relOK(t, relRun(t, h, "github", relIn("action", "delete", "tag", "v4")))
	if len(h.find("DELETE", ghRepo+"/releases/44")) != 1 || h.count("DELETE") != 1 {
		t.Errorf("calls %v", h.calls)
	}

	h = newRelHost(t)
	h.on("GET "+glProject+"/releases/v4", map[string]any{"tag_name": "v4"})
	h.on("DELETE "+glProject+"/releases/v4", map[string]any{"tag_name": "v4"})
	relOK(t, relRun(t, h, "gitlab", relIn("action", "delete", "tag", "v4")))
	if c := h.find("DELETE", glProject+"/releases/v4"); len(c) != 1 || c[0].auth != "host-tok" {
		t.Errorf("calls %v", h.calls)
	}
	relFails(t, relRun(t, newRelHost(t), "gitlab", relIn("action", "delete", "tag", "v4")), "the repository has no release with tag 'v4'")
	relFails(t, relRun(t, newRelHost(t), "github", relIn("action", "delete")), "the input tag is required when action = delete")
}

func relFiles(t *testing.T, names ...string) string {
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("data of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestGitReleaseAssetsGithub: delete mode removes every asset, replace mode only the same-name
// ones, and each file goes to the upload URL with its length.
func TestGitReleaseAssetsGithub(t *testing.T) {
	for _, mode := range []string{"delete", "replace"} {
		h := newRelHost(t)
		h.on("GET "+ghRepo+"/releases/tags/v5", map[string]any{"id": 55, "tag_name": "v5",
			"upload_url": h.srv.URL + "/api/uploads/repos/acme/cli/releases/55/assets{?name,label}",
			"assets":     []any{map[string]any{"id": 1, "name": "a.zip"}, map[string]any{"id": 2, "name": "old.txt"}}})
		h.on("DELETE "+ghRepo+"/releases/assets/1", nil)
		h.on("DELETE "+ghRepo+"/releases/assets/2", nil)
		h.on("POST /api/uploads/repos/acme/cli/releases/55/assets", map[string]any{"id": 9})
		dir := relFiles(t, "a.zip", "b.zip")
		relOK(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v5", "assets", dir+"/*.zip", "assetUploadMode", mode)))
		if got, want := h.count("DELETE"), map[string]int{"delete": 2, "replace": 1}[mode]; got != want || len(h.find("DELETE", ghRepo+"/releases/assets/1")) != 1 {
			t.Errorf("%s: %d deletes, want %d: %v", mode, got, want, h.calls)
		}
		ups := h.find("POST", "/api/uploads/repos/acme/cli/releases/55/assets")
		if len(ups) != 2 || ups[0].query != "name=a.zip" || string(ups[0].body) != "data of a.zip" || ups[0].length != int64(len("data of a.zip")) ||
			ups[0].ctype != "application/octet-stream" || ups[0].auth != "Bearer host-tok" || ups[1].query != "name=b.zip" {
			t.Errorf("%s: uploads %+v", mode, ups)
		}
	}

	// No file matches: a warning, nothing removed.
	h := newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v5", map[string]any{"id": 55, "tag_name": "v5", "assets": []any{map[string]any{"id": 1, "name": "a.zip"}}})
	f := relRun(t, h, "github", relIn("action", "edit", "tag", "v5", "assets", t.TempDir()+"/*.zip"))
	relOK(t, f)
	if h.count("DELETE") != 0 || !issueWith(f, 1, "so the release gets no assets") {
		t.Errorf("deletes %d, issues %q", h.count("DELETE"), issueTexts(f.record(1).Issues))
	}
}

// TestGitReleaseGitlab: the flags gitlab has no field for warn; a file goes to the generic
// package release-assets under the sanitised tag and gets a release link; replace removes
// only the same-name link.
func TestGitReleaseGitlab(t *testing.T) {
	h := newRelHost(t)
	h.on("POST "+glProject+"/releases", map[string]any{"tag_name": "v1.0/rc"})
	h.on("PUT "+glProject+"/packages/generic/release-assets/v1.0-rc/my-file.bin", map[string]any{"message": "201 Created"})
	h.on("POST "+glProject+"/releases/v1.0%2Frc/assets/links", map[string]any{"id": 3})
	dir := relFiles(t, "my file.bin")
	f := relRun(t, h, "gitlab", relIn("tagSource", "userSpecifiedTag", "tag", "v1.0/rc", "isDraft", "true", "isPreRelease", "false",
		"makeLatest", "legacy", "assets", dir+"/*"))
	relOK(t, f)
	if b := h.body(t, "POST", glProject+"/releases"); fmt.Sprint(b) != fmt.Sprint(map[string]any{"tag_name": "v1.0/rc", "ref": relSHA, "name": "v1.0/rc", "description": ""}) {
		t.Errorf("create body %v", b)
	}
	if !issueWith(f, 1, "the input isDraft = true was ignored") || !issueWith(f, 1, "the input makeLatest = legacy was ignored") || issueWith(f, 1, "isPreRelease") {
		t.Errorf("issues %q", issueTexts(f.record(1).Issues))
	}
	put := h.find("PUT", glProject+"/packages/generic/release-assets/v1.0-rc/my-file.bin")
	if len(put) != 1 || string(put[0].body) != "data of my file.bin" || put[0].auth != "host-tok" {
		t.Errorf("package upload %+v", put)
	}
	link := h.body(t, "POST", glProject+"/releases/v1.0%2Frc/assets/links")
	if link["name"] != "my file.bin" || link["link_type"] != "other" || link["url"] != h.srv.URL+glProject+"/packages/generic/release-assets/v1.0-rc/my-file.bin" {
		t.Errorf("link %v", link)
	}

	h = newRelHost(t)
	h.on("GET "+glProject+"/releases/v5", map[string]any{"tag_name": "v5", "assets": map[string]any{"links": []any{
		map[string]any{"id": 9, "name": "a.zip"}, map[string]any{"id": 10, "name": "keep.txt"}}}})
	h.on("PUT "+glProject+"/releases/v5", map[string]any{})
	h.on("DELETE "+glProject+"/releases/v5/assets/links/9", map[string]any{})
	h.on("PUT "+glProject+"/packages/generic/release-assets/v5/a.zip", map[string]any{})
	h.on("POST "+glProject+"/releases/v5/assets/links", map[string]any{})
	relOK(t, relRun(t, h, "gitlab", relIn("action", "edit", "tag", "v5", "title", "Five", "assets", relFiles(t, "a.zip")+"/a.zip", "assetUploadMode", "replace")))
	if h.count("DELETE") != 1 || len(h.find("DELETE", glProject+"/releases/v5/assets/links/9")) != 1 {
		t.Errorf("calls %v", h.calls)
	}
	if b := h.body(t, "PUT", glProject+"/releases/v5"); fmt.Sprint(b) != "map[name:Five]" {
		t.Errorf("edit body %v", b)
	}
}

// relChangelogHost answers the releases newest first: the one being made, a draft, a
// pre-release, a full release and a build release; compare answers two commits oldest first.
func relChangelogHost(t *testing.T) *relHost {
	h := newRelHost(t)
	h.paged("GET "+ghRepo+"/releases", []any{
		map[string]any{"tag_name": "v9"}, map[string]any{"tag_name": "v8", "draft": true},
		map[string]any{"tag_name": "v7-rc", "prerelease": true}, map[string]any{"tag_name": "v6"},
		map[string]any{"tag_name": "build-5"}})
	for _, base := range []string{"v6", "v7-rc", "build-5"} {
		h.on("GET "+ghRepo+"/compare/"+base+"..."+relSHA, map[string]any{"total_commits": 2, "commits": []any{
			map[string]any{"sha": "aaaaaaaaaa", "commit": map[string]string{"message": "First (#12)\n\nbody"}},
			map[string]any{"sha": "bbbbbbbbbb", "commit": map[string]string{"message": "Second, closes #13 and #99"}},
			map[string]any{"sha": "cccccccccc", "commit": map[string]string{"message": "Third #14, again #12"}}}})
	}
	h.on("POST "+ghRepo+"/releases", map[string]any{"id": 9})
	return h
}

// TestGitReleaseChangelog: each compare mode picks its release, commits list newest first
// after the notes, and with no earlier release the target's commits are listed, up to 250.
func TestGitReleaseChangelog(t *testing.T) {
	for _, c := range []struct{ mode, tag, base string }{
		{"lastFullRelease", "", "v6"}, {"lastNonDraftRelease", "", "v7-rc"},
		{"lastNonDraftReleaseByTag", "build-.*", "build-5"}, {"lastNonDraftReleaseByTag", "v6", "v6"},
	} {
		h := relChangelogHost(t)
		relOK(t, relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v9", "addChangeLog", "true",
			"changeLogCompareToRelease", c.mode, "changeLogCompareToReleaseTag", c.tag, "releaseNotesSource", "inline", "releaseNotesInline", "Notes\n")))
		if len(h.find("GET", ghRepo+"/compare/"+c.base+"..."+relSHA)) != 1 {
			t.Errorf("%s %s: compare not with %s: %v", c.mode, c.tag, c.base, h.calls)
			continue
		}
		want := "Notes\n\n## Changes\n\n- ccccccc Third #14, again #12\n- bbbbbbb Second, closes #13 and #99\n- aaaaaaa First (#12)\n"
		if b := h.body(t, "POST", ghRepo+"/releases"); b["body"] != want {
			t.Errorf("%s: body %q, want %q", c.mode, b["body"], want)
		}
	}

	h := newRelHost(t)
	h.paged("GET " + ghRepo + "/releases")
	h.routes["GET "+ghRepo+"/commits"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sha") != relSHA {
			w.WriteHeader(400)
			return
		}
		var page []any
		for i := range 100 {
			page = append(page, map[string]any{"sha": fmt.Sprintf("%s%03d", r.URL.Query().Get("page"), i), "commit": map[string]string{"message": "c"}})
		}
		_ = json.NewEncoder(w).Encode(page)
	}
	h.on("POST "+ghRepo+"/releases", map[string]any{"id": 9})
	f := relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v1", "addChangeLog", "true"))
	relOK(t, f)
	body := h.body(t, "POST", ghRepo+"/releases")["body"].(string)
	if n := strings.Count(body, "\n- "); n != 250 || !strings.HasSuffix(body, "- 3049 c\n\nThe list stops at 250 commits.\n") || len(h.find("GET", ghRepo+"/commits")) != 3 {
		t.Errorf("%d commits, %d pages, tail %q", n, len(h.find("GET", ghRepo+"/commits")), body[max(0, len(body)-80):])
	}
	if !hasLine(t, f, 1, "No earlier release to compare with: the changelog lists the commits of "+relSHA) {
		t.Errorf("log %q", f.stepOutput(t, 1))
	}
	relFails(t, relRun(t, relChangelogHost(t), "github", relIn("tagSource", "userSpecifiedTag", "tag", "v9", "addChangeLog", "true",
		"changeLogCompareToRelease", "lastNonDraftReleaseByTag")), "the input changeLogCompareToReleaseTag is required")
}

// TestGitReleaseIssueLog groups the referenced issues by the first matching label and state,
// leaves out a missing one, and gives one flat list without labels; on gitlab !N is a merge
// request, a reference with the project's own path counts, one to another project does not, and
// the default labels apply.
func TestGitReleaseIssueLog(t *testing.T) {
	issues := func(h *relHost) {
		h.on("GET "+ghRepo+"/issues/12", map[string]any{"title": "Crash fix", "state": "closed", "labels": []any{map[string]string{"name": "bug"}}})
		h.on("GET "+ghRepo+"/issues/13", map[string]any{"title": "New thing", "state": "open", "pull_request": map[string]any{},
			"labels": []any{map[string]string{"name": "Enhancement"}}})
		h.on("GET "+ghRepo+"/issues/14", map[string]any{"title": "Open bug", "state": "open", "labels": []any{map[string]string{"name": "bug"}}})
	}
	h := relChangelogHost(t)
	issues(h)
	relOK(t, relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v9", "addChangeLog", "true", "changeLogType", "issueBased",
		"changeLogLabels", `[{"label":"bug","displayName":"Bugs","state":"closed"},{"label":"enhancement","displayName":"Features"}]`)))
	want := "## Changes\n\n### Bugs\n\n- #12 Crash fix\n\n### Features\n\n- #13 New thing\n\n### Others\n\n- #14 Open bug\n"
	if b := h.body(t, "POST", ghRepo+"/releases"); b["body"] != want {
		t.Errorf("body %q, want %q", b["body"], want)
	}
	if len(h.find("GET", ghRepo+"/issues/12")) != 1 || len(h.find("GET", ghRepo+"/issues/99")) != 1 {
		t.Errorf("issue fetches %v", h.calls)
	}

	h = relChangelogHost(t)
	issues(h)
	relOK(t, relRun(t, h, "github", relIn("tagSource", "userSpecifiedTag", "tag", "v9", "addChangeLog", "true", "changeLogType", "issueBased", "changeLogLabels", "")))
	if b := h.body(t, "POST", ghRepo+"/releases"); b["body"] != "## Changes\n\n- #14 Open bug\n- #12 Crash fix\n- #13 New thing\n" {
		t.Errorf("flat body %q", b["body"])
	}

	h = newRelHost(t)
	h.paged("GET "+glProject+"/releases", []any{map[string]any{"tag_name": "v1"}})
	h.on("GET "+glProject+"/repository/compare", map[string]any{"commits": []any{
		map[string]any{"id": "dddddddddd", "title": "Fix", "message": "Fix !5 and #6, not other/proj#8 or other/proj!9"},
		map[string]any{"id": "eeeeeeeeee", "title": "Merge", "message": "Merge branch 'x'\n\nCloses ACME/cli#6\n\nSee merge request acme/cli!7"}}})
	h.on("GET "+glProject+"/merge_requests/5", map[string]any{"title": "MR five", "state": "merged", "labels": []string{"bug"}})
	h.on("GET "+glProject+"/issues/6", map[string]any{"title": "Issue six", "state": "opened", "labels": []string{}})
	h.on("GET "+glProject+"/merge_requests/7", map[string]any{"title": "MR seven", "state": "merged", "labels": []string{}})
	h.on("POST "+glProject+"/releases", map[string]any{})
	relOK(t, relRun(t, h, "gitlab", relIn("tagSource", "userSpecifiedTag", "tag", "v2", "addChangeLog", "true", "changeLogType", "issueBased")))
	if b := h.body(t, "POST", glProject+"/releases"); b["description"] != "## Changes\n\n### Bugs\n\n- !5 MR five\n\n### Others\n\n- #6 Issue six\n- !7 MR seven\n" {
		t.Errorf("gitlab body %q", b["description"])
	}
	if len(h.find("GET", glProject+"/issues/8"))+len(h.find("GET", glProject+"/merge_requests/9")) != 0 || len(h.find("GET", glProject+"/issues/6")) != 1 {
		t.Errorf("issue fetches %v", h.calls)
	}
	if c := h.find("GET", glProject+"/repository/compare"); len(c) != 1 || c[0].query != "from=v1&to="+relSHA {
		t.Errorf("compare %+v", c)
	}
}

// TestGitReleaseAssetNames: replace compares names as github renames an upload, so "my file.zip"
// replaces "my.file.zip"; when github still answers already_exists, the asset the release now
// lists under that name is removed and the file uploaded again; an empty file goes with
// Content-Length 0, not chunked.
func TestGitReleaseAssetNames(t *testing.T) {
	const up = "/api/uploads/repos/acme/cli/releases/55/assets"
	h := newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v5", map[string]any{"id": 55, "tag_name": "v5", "upload_url": h.srv.URL + up + "{?name,label}",
		"assets": []any{map[string]any{"id": 3, "name": "my.file.zip"}, map[string]any{"id": 4, "name": "keep.zip"}}})
	h.on("DELETE "+ghRepo+"/releases/assets/3", nil)
	h.on("POST "+up, map[string]any{"id": 9})
	relOK(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v5", "assets", relFiles(t, "my file.zip")+"/*.zip", "assetUploadMode", "replace")))
	if h.count("DELETE") != 1 || len(h.find("DELETE", ghRepo+"/releases/assets/3")) != 1 {
		t.Errorf("deletes %v", h.calls)
	}

	// The release answer does not list the asset yet: the upload's 422 finds it.
	h = newRelHost(t)
	h.on("GET "+ghRepo+"/releases/tags/v5", map[string]any{"id": 55, "tag_name": "v5", "upload_url": h.srv.URL + up + "{?name,label}"})
	h.paged("GET "+ghRepo+"/releases/55/assets", []any{map[string]any{"id": 4, "name": "keep.zip"}, map[string]any{"id": 6, "name": "my.file.zip"}})
	h.on("DELETE "+ghRepo+"/releases/assets/6", nil)
	uploads := 0
	h.routes["POST "+up] = func(w http.ResponseWriter, r *http.Request) {
		if uploads++; r.URL.Query().Get("name") == "my file.zip" && uploads <= 2 {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"message":"Validation Failed","errors":[{"resource":"ReleaseAsset","code":"already_exists","field":"name"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":10}`))
	}
	dir := relFiles(t, "my file.zip")
	if err := os.WriteFile(filepath.Join(dir, "empty.zip"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	relOK(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v5", "assets", dir+"/*.zip", "assetUploadMode", "replace")))
	if h.count("DELETE") != 1 || len(h.find("DELETE", ghRepo+"/releases/assets/6")) != 1 {
		t.Errorf("deletes %v", h.calls)
	}
	ups := h.find("POST", up)
	if len(ups) != 3 || ups[0].query != "name=empty.zip" || ups[0].length != 0 || ups[1].query != "name=my+file.zip" || ups[2].query != ups[1].query ||
		string(ups[2].body) != "data of my file.zip" {
		t.Errorf("uploads %+v", ups)
	}

	// delete mode does not try again: the 422 fails the step.
	uploads = 0
	relFails(t, relRun(t, h, "github", relIn("action", "edit", "tag", "v5", "assets", relFiles(t, "my file.zip")+"/*.zip")), "already_exists")
}

// TestGitReleaseRefusals: ms-git-repos has no releases, and a generic-git connection no API.
func TestGitReleaseRefusals(t *testing.T) {
	h := newRelHost(t)
	relFails(t, relRun(t, h, "ms-git-repos", relIn("tagSource", "userSpecifiedTag", "tag", "v1")), "a ms-git-repos connection has no releases")
	relFails(t, relRun(t, h, "generic-git", relIn("tagSource", "userSpecifiedTag", "tag", "v1")), "which has no host API")
	if len(h.calls) != 0 {
		t.Errorf("calls %v", h.calls)
	}
}
