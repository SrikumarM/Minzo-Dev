// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func t34JSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// t34Files are the names and contents of the files in dir.
func t34Files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		out[e.Name()] = readFile(t, filepath.Join(dir, e.Name()))
	}
	return out
}

func wantFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	if got := t34Files(t, dir); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("files in %s: %v, want %v", dir, got, want)
	}
}

func TestReleaseAssetDownloadGitHub(t *testing.T) {
	storage, stored := t34Host(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "blob "+r.URL.Path) })
	var api string
	release := func(id int, name string) map[string]any {
		a := func(n int, name string) map[string]any {
			return map[string]any{"id": n, "name": name, "url": fmt.Sprintf("%s/api/v3/repos/acme/tools/releases/assets/%d", api, n),
				"browser_download_url": "https://example.invalid/" + name}
		}
		return map[string]any{"id": id, "name": name, "tag_name": "v3.2.0", "assets": []any{
			a(11, "tool-linux-amd64.tar.gz"), a(12, "tool-linux-amd64.tar.gz.sha256"), a(13, "tool-windows.zip")}}
	}
	srv, calls := t34Host(t, func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/v3/repos/acme/tools/releases")
		switch {
		case p == "/latest", p == "/tags/v3.2.0":
			t34JSON(w, release(1, "Version 3"))
		case p == "/42":
			t34JSON(w, release(42, "Version 42"))
		case p == "" && r.URL.Query().Get("page") == "1":
			var page []any
			for i := range 100 {
				page = append(page, map[string]any{"id": 100 + i, "name": fmt.Sprintf("old %d", i), "tag_name": "x", "assets": []any{}})
			}
			t34JSON(w, page)
		case p == "" && r.URL.Query().Get("page") == "2":
			t34JSON(w, []any{release(7, "nightly")})
		case p == "/assets/11", p == "/assets/12": // the files are in storage on another host
			http.Redirect(w, r, storage.URL+"/blob"+p+"?sig=abc", http.StatusFound)
		case p == "/assets/13":
			io.WriteString(w, "windows zip")
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"Not Found"}`)
		}
	})
	api = srv.URL
	vars := map[string]string{}

	// latest, with an exclusion: the API URL with the token, the storage without it.
	dest := t.TempDir()
	f := t34Run(t, srv.URL, vars, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools",
		"itemPattern": "!*.sha256", "downloadPath": dest})
	wantResults(t, f, protocol.Succeeded)
	wantFiles(t, dest, map[string]string{"tool-linux-amd64.tar.gz": "blob /blob/assets/11", "tool-windows.zip": "windows zip"})
	c := calls()
	if c[0].Method != "GET" || c[0].Path != "/api/v3/repos/acme/tools/releases/latest" || c[0].Auth != "Bearer gh-tok" {
		t.Fatalf("release call %+v", c[0])
	}
	for _, x := range c[1:] {
		if x.Auth != "Bearer gh-tok" || x.Accept != "application/octet-stream" {
			t.Errorf("asset call %+v", x)
		}
	}
	for _, x := range stored() {
		if x.Auth != "" || x.Token != "" || x.Query != "sig=abc" {
			t.Errorf("the storage host got %+v", x)
		}
	}
	if len(stored()) != 1 {
		t.Errorf("storage calls %+v", stored())
	}
	if !hasLine(t, f, 1, "Downloaded tool-windows.zip (11 bytes) to "+dest) || !hasLine(t, f, 1, "Release: Version 3 (tag v3.2.0)") ||
		!hasLine(t, f, 1, "The asset tool-linux-amd64.tar.gz came from "+storage.URL) || hasLine(t, f, 1, "The asset tool-windows.zip came from") {
		t.Errorf("log %q", f.stepOutput(t, 1))
	}

	// specificTag, a pattern; specificVersion by id and by name on the second page.
	for _, c := range []struct{ typ, version, path string }{
		{"specificTag", "v3.2.0", "/api/v3/repos/acme/tools/releases/tags/v3.2.0"},
		{"specificVersion", "42", "/api/v3/repos/acme/tools/releases/42"},
		{"specificVersion", "nightly", "/api/v3/repos/acme/tools/releases"},
	} {
		n := len(calls())
		dest = t.TempDir()
		f = t34Run(t, srv.URL, vars, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools",
			"defaultVersionType": c.typ, "version": c.version, "itemPattern": "*linux*\n", "downloadPath": dest})
		wantResults(t, f, protocol.Succeeded)
		wantFiles(t, dest, map[string]string{"tool-linux-amd64.tar.gz": "blob /blob/assets/11", "tool-linux-amd64.tar.gz.sha256": "blob /blob/assets/12"})
		if got := calls()[n]; got.Path != c.path {
			t.Errorf("%s %s: first call %+v", c.typ, c.version, got)
		}
		if c.version == "nightly" {
			if got := calls()[n : n+2]; got[0].Query != "per_page=100&page=1" || got[1].Query != "per_page=100&page=2" {
				t.Errorf("pages %+v", got)
			}
		}
	}

	// A relative downloadPath is under System.DefaultWorkingDirectory.
	work := t.TempDir()
	f = &fakeReports{}
	runInWork(t, f, work, t34Message(srv.URL, vars, installStep("ReleaseAssetDownload", map[string]string{"connection": "gh",
		"userRepository": "acme/tools", "itemPattern": "*.zip", "downloadPath": "tools"})))
	wantResults(t, f, protocol.Succeeded)
	var found []string
	filepath.WalkDir(work, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "tool-windows.zip" {
			found = append(found, filepath.Base(filepath.Dir(p)))
		}
		return nil
	})
	if !slices.Equal(found, []string{"tools"}) {
		t.Errorf("relative downloadPath: found in %q", found)
	}

	// No asset kept: a warning. A missing release or name fails.
	dest = t.TempDir()
	f = t34Run(t, srv.URL, vars, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools",
		"itemPattern": "*.dmg", "downloadPath": dest})
	wantResults(t, f, protocol.Succeeded)
	wantIssue(t, f, 1, "itemPattern kept none of the 3 assets")
	wantFiles(t, dest, map[string]string{})
	for _, c := range []struct{ typ, version, text string }{
		{"specificTag", "v9", "the repository acme/tools or its release does not exist, or the connection cannot see it"},
		{"specificVersion", "missing", "has no release named 'missing' among its newest 1000"},
		{"specificTag", "", "defaultVersionType specificTag needs version"},
	} {
		f = t34Run(t, srv.URL, vars, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools",
			"defaultVersionType": c.typ, "version": c.version, "downloadPath": dest})
		wantResults(t, f, protocol.Failed)
		wantIssue(t, f, 1, c.text)
	}
}

// TestReleaseAssetDownloadGitLab: the links are fetched at their url; the token goes only to the
// project's API and web paths of the connection's host, compared without case; any other link
// gets none and only over https, and a sign-in page fails the asset.
func TestReleaseAssetDownloadGitLab(t *testing.T) {
	storage, stored := t34TLSHost(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "external "+r.URL.Path) })
	var api string
	link := func(name, u string) map[string]any {
		return map[string]any{"name": name, "url": u, "direct_asset_url": api + "/grp/tools/-/releases/v1.0/downloads/" + name}
	}
	release := func(name string, links ...any) map[string]any {
		return map[string]any{"name": name, "tag_name": "v1.0", "assets": map[string]any{
			"count":   len(links) + 1,
			"sources": []any{map[string]any{"format": "zip", "url": api + "/grp/tools/-/archive/v1.0/tools-v1.0.zip"}},
			"links":   links}}
	}
	latest := func() map[string]any {
		return release("Latest",
			link("a.bin", api+"/api/v4/projects/grp%2Ftools/packages/generic/release-assets/v1.0/a.bin"),
			link("w.bin", api+"/GRP/Tools/-/raw/main/w.bin"),
			link("o.bin", api+"/other/proj/-/raw/main/o.bin"),
			link("n.bin", api+"/api/v4/projects/42/packages/generic/release-assets/v1.0/n.bin"),
			link("e.bin", storage.URL+"/e.bin"))
	}
	srv, calls := t34TLSHost(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case p == "/api/v4/projects/grp%2Ftools/releases/permalink/latest", p == "/api/v4/projects/grp%2Ftools/releases/v1%2Frc":
			t34JSON(w, latest())
		case p == "/api/v4/projects/grp%2Ftools/releases" && r.URL.Query().Get("page") == "1":
			var page []any
			for i := range 100 {
				page = append(page, map[string]any{"name": fmt.Sprintf("old %d", i), "tag_name": "x", "assets": map[string]any{"links": []any{}}})
			}
			t34JSON(w, page)
		case p == "/api/v4/projects/grp%2Ftools/releases" && r.URL.Query().Get("page") == "2":
			rel := latest()
			rel["name"] = "1234"
			t34JSON(w, []any{rel})
		case p == "/api/v4/projects/grp%2Ftools/releases/plain":
			t34JSON(w, release("Plain", link("h.bin", strings.Replace(storage.URL, "https:", "http:", 1)+"/h.bin")))
		case p == "/api/v4/projects/grp%2Ftools/releases/private":
			t34JSON(w, release("Private", link("s.bin", api+"/grp/tools/uploads/abc/s.bin")))
		case p == "/grp/tools/uploads/abc/s.bin":
			http.Redirect(w, r, "/users/sign_in", http.StatusFound)
		case p == "/users/sign_in":
			io.WriteString(w, "<html>Sign in</html>")
		case strings.Contains(p, "/releases/"):
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"message":"403 Forbidden"}`)
		case strings.HasSuffix(p, ".bin"):
			io.WriteString(w, "host "+p)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	api = srv.URL
	files := map[string]string{"a.bin": "host /api/v4/projects/grp%2Ftools/packages/generic/release-assets/v1.0/a.bin",
		"w.bin": "host /GRP/Tools/-/raw/main/w.bin", "o.bin": "host /other/proj/-/raw/main/o.bin",
		"n.bin": "host /api/v4/projects/42/packages/generic/release-assets/v1.0/n.bin", "e.bin": "external /e.bin"}
	for _, c := range []struct{ typ, version, path string }{
		{"latest", "", "/api/v4/projects/grp%2Ftools/releases/permalink/latest"},
		{"specificTag", "v1/rc", "/api/v4/projects/grp%2Ftools/releases/v1%2Frc"},
		{"specificVersion", "1234", "/api/v4/projects/grp%2Ftools/releases"}, // gitlab: digits are a name too
	} {
		n := len(calls())
		dest := t.TempDir()
		f := t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gl", "userRepository": "grp/tools",
			"defaultVersionType": c.typ, "version": c.version, "downloadPath": dest})
		wantResults(t, f, protocol.Succeeded)
		wantFiles(t, dest, files)
		got := calls()[n:]
		if got[0].Path != c.path || got[0].Token != "gl-tok" || got[0].Auth != "" {
			t.Errorf("%s: release call %+v", c.typ, got[0])
		}
		if c.typ == "specificVersion" && (got[0].Query != "per_page=100&page=1" || got[1].Query != "per_page=100&page=2") {
			t.Errorf("pages %+v", got[:2])
		}
		for _, x := range got {
			if !strings.HasSuffix(x.Path, ".bin") {
				continue
			}
			want := map[string]string{"a.bin": "gl-tok", "w.bin": "gl-tok"}[x.Path[strings.LastIndex(x.Path, "/")+1:]]
			if x.Token != want || x.Auth != "" || strings.Contains(x.Path, "/downloads/") {
				t.Errorf("%s: asset call %+v, want token %q", c.typ, x, want)
			}
		}
	}
	for _, x := range stored() {
		if x.Token != "" || x.Auth != "" || x.Path != "/e.bin" {
			t.Errorf("the other host got %+v", x)
		}
	}

	// An http link outside the repository is refused; a sign-in page fails the asset.
	n := len(stored())
	f := t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gl", "userRepository": "grp/tools",
		"defaultVersionType": "specificTag", "version": "plain", "downloadPath": t.TempDir()})
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "download the asset h.bin: it links to "+strings.TrimPrefix(storage.URL, "https://")+" over http")
	if len(stored()) != n {
		t.Errorf("the http link was fetched: %+v", stored()[n:])
	}
	n = len(calls())
	f = t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gl", "userRepository": "grp/tools",
		"defaultVersionType": "specificTag", "version": "private", "downloadPath": t.TempDir()})
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "download the asset s.bin: the host answered with its sign-in page: the connection cannot read this asset")
	for _, x := range calls()[n+1:] {
		if x.Token != "" {
			t.Errorf("a link outside the project got the token: %+v", x)
		}
	}

	f = t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gl", "userRepository": "grp/tools",
		"defaultVersionType": "specificTag", "version": "nope", "downloadPath": t.TempDir()})
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "connection 'gl' may not read the releases of grp/tools")
}

// TestGitHostTrusted: the credentials go only to the API base's scheme and host (and github.com's
// upload host over https), on gitlab only to the project's API and web paths.
func TestGitHostTrusted(t *testing.T) {
	host := func(kind, base string) *gitHost {
		b, _ := url.Parse(base)
		return &gitHost{kind: kind, base: b, repo: "Grp/Tools"}
	}
	gh, ghe := host("github", "https://api.github.com"), host("github", "https://git.example/api/v3")
	gl, sub := host("gitlab", "https://lab.example/api/v4"), host("gitlab", "https://lab.example/gitlab/api/v4")
	for _, c := range []struct {
		h    *gitHost
		u    string
		want bool
	}{
		{gh, "https://api.github.com/repos/x/y", true},
		{gh, "https://uploads.github.com/repos/x/y/releases/1/assets", true},
		{gh, "http://uploads.github.com/repos/x/y/releases/1/assets", false},
		{gh, "http://api.github.com/repos/x/y", false},
		{ghe, "https://GIT.example/api/uploads/repos/x/y", true},
		{ghe, "https://uploads.github.com/x", false},
		{ghe, "http://git.example/api/v3/repos/x/y", false},
		{gl, "https://lab.example/api/v4/projects/grp%2Ftools/packages/generic/a/1/a.bin", true},
		{gl, "https://lab.example/grp/tools/-/releases/v1/downloads/a.bin", true},
		{gl, "http://lab.example/grp/tools/-/releases/v1/downloads/a.bin", false},
		{gl, "https://lab.example/api/v4/projects/42/packages/generic/a/1/a.bin", false},
		{gl, "https://lab.example/api/v4/projects/grp%2Ftoolsx/a.bin", false},
		{gl, "https://lab.example/grp/tools/uploads/abc/a.bin", false},
		{gl, "https://lab.example/grp/tools/-/../../other/proj/-/a.bin", false},
		{gl, "https://lab.example/other/proj/-/raw/a.bin", false},
		{gl, "https://other.example/api/v4/projects/grp%2Ftools/a.bin", false},
		{sub, "https://lab.example/gitlab/grp/tools/-/raw/a.bin", true},
		{sub, "https://lab.example/grp/tools/-/raw/a.bin", false},
	} {
		u, _ := url.Parse(c.u)
		if got := c.h.trusted(u); got != c.want {
			t.Errorf("%s on %s: %v, want %v", c.u, c.h.base, got, c.want)
		}
	}
}

// TestGitHostRedirectDropsCredentials: a redirect that changes the scheme or the host loses the
// credentials, one within the host keeps them.
func TestGitHostRedirectDropsCredentials(t *testing.T) {
	via, _ := http.NewRequest(http.MethodGet, "https://lab.example/api/v4/projects/1/a", nil)
	for _, c := range []struct {
		to   string
		keep bool
	}{
		{"https://lab.example/grp/tools/-/a", true},
		{"http://lab.example/grp/tools/-/a", false},
		{"https://storage.example/a", false},
	} {
		req, _ := http.NewRequest(http.MethodGet, c.to, nil)
		req.Header.Set("Authorization", "Bearer x")
		req.Header.Set("Private-Token", "x")
		if err := gitHostClient.CheckRedirect(req, []*http.Request{via}); err != nil {
			t.Fatal(err)
		}
		if kept := req.Header.Get("Authorization") != "" || req.Header.Get("Private-Token") != ""; kept != c.keep {
			t.Errorf("redirect to %s: credentials kept %v, want %v", c.to, kept, c.keep)
		}
	}
}

func TestReleaseAssetDownloadRefusals(t *testing.T) {
	var api string
	srv, calls := t34Host(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/assets/1" {
			io.WriteString(w, "ok")
			return
		}
		t34JSON(w, map[string]any{"id": 1, "name": "bad", "tag_name": "v1", "assets": []any{
			map[string]any{"name": "ok.txt", "url": api + "/api/v3/assets/1"},
			map[string]any{"name": "../evil.sh", "url": api + "/api/v3/assets/2"},
		}})
	})
	api = srv.URL
	parent := t.TempDir()
	dest := filepath.Join(parent, "dl")
	f := t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools", "downloadPath": dest})
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "the release asset name '../evil.sh' is not a plain file name, so nothing was downloaded")
	if len(calls()) != 1 {
		t.Errorf("assets were downloaded: %+v", calls())
	}
	wantFiles(t, parent, map[string]string{})

	// A bad name that itemPattern leaves out is never looked at.
	f = t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": "gh", "userRepository": "acme/tools",
		"itemPattern": "ok.txt", "downloadPath": dest})
	wantResults(t, f, protocol.Succeeded)
	wantFiles(t, dest, map[string]string{"ok.txt": "ok"})

	n := len(calls())
	for _, c := range []struct{ conn, text string }{
		{"ado", "a ms-git-repos connection has no releases"},
		{"plain", "which has no host API"},
	} {
		f = t34Run(t, srv.URL, nil, "ReleaseAssetDownload", map[string]string{"connection": c.conn, "userRepository": "proj/repo", "downloadPath": dest})
		wantResults(t, f, protocol.Failed)
		wantIssue(t, f, 1, c.text)
	}
	if len(calls()) != n {
		t.Errorf("a refused step called the host: %+v", calls()[n:])
	}
}
