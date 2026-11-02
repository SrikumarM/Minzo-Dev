// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// extTree is the files under dir, slash paths to contents.
func extTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = readFile(t, p)
		}
		return nil
	})
	return out
}

// extArtifactServer serves job orders-api: build 12 is the last successful one, with artifacts
// arts; builds 410 and 412 have commits, 411 is gone.
func extArtifactServer(t *testing.T, arts ...string) (string, func() []extCall) {
	var list []any
	for _, a := range arts {
		list = append(list, map[string]any{"fileName": filepath.Base(a), "relativePath": a})
	}
	srv, calls := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		job := "/ci/job/team/job/orders-api"
		switch {
		case p == job+"/lastSuccessfulBuild/api/json":
			t34JSON(w, map[string]any{"number": 12, "artifacts": list})
		case p == job+"/412/api/json" && strings.Contains(r.URL.Query().Get("tree"), "artifacts"):
			t34JSON(w, map[string]any{"number": 412, "artifacts": list})
		case p == job+"/412/api/json":
			t34JSON(w, map[string]any{"changeSets": []any{map[string]any{"items": []any{
				map[string]any{"commitId": "c3", "msg": "third", "timestamp": 1700000000000, "author": map[string]any{"fullName": "Ann"}},
				map[string]any{"commitId": "c2", "msg": "second", "author": map[string]any{"fullName": "Bo"}},
			}}}})
		case p == job+"/12/api/json":
			t34JSON(w, map[string]any{})
		case p == job+"/410/api/json":
			t34JSON(w, map[string]any{"changeSet": map[string]any{"items": []any{
				map[string]any{"commitId": "c1", "msg": "first", "timestamp": 1690000000000, "author": map[string]any{"fullName": "Ann"}}}}})
		case strings.HasPrefix(p, job+"/12/artifact/"), strings.HasPrefix(p, job+"/412/artifact/"):
			io.WriteString(w, "content of "+r.URL.Path[strings.Index(r.URL.Path, "/artifact/")+10:])
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	return srv.URL, calls
}

func TestExternalJobArtifactDownload(t *testing.T) {
	host, calls := extArtifactServer(t, "drop/app.zip", "drop/sub/a b.txt", "drop/app.pdb", "other/x.txt")
	dest := t.TempDir()
	f, _ := extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "ci", "jobName": "team/orders-api",
		"saveTo": dest, "itemPattern": "drop/sub/**\nother/*\n"})
	wantResults(t, f, protocol.Succeeded)
	if got := extTree(t, dest); len(got) != 2 || got["drop/sub/a b.txt"] != "content of drop/sub/a b.txt" || got["other/x.txt"] != "content of other/x.txt" {
		t.Fatalf("files %v", got)
	}
	if !hasLine(t, f, 1, "External build: team/orders-api #12") || !hasLine(t, f, 1, "Downloaded drop/sub/a b.txt (27 bytes)") ||
		!hasLine(t, f, 1, "Artifacts downloaded: 2 to "+dest) {
		t.Errorf("log %q", f.stepOutput(t, 1))
	}
	c := calls()
	paths := []string{}
	for _, x := range c {
		if x.Auth != extBasic {
			t.Errorf("call %+v without the connection's Basic auth", x)
		}
		paths = append(paths, x.Path)
	}
	if !slices.Equal(paths, []string{"/ci/job/team/job/orders-api/lastSuccessfulBuild/api/json",
		"/ci/job/team/job/orders-api/12/artifact/drop/sub/a%20b.txt", "/ci/job/team/job/orders-api/12/artifact/other/x.txt"}) {
		t.Errorf("calls %q", paths)
	}

	// The default pattern takes every file; an exclusion line alone takes every file but those.
	dest = t.TempDir()
	f, _ = extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "tok", "jobName": "team/orders-api",
		"saveTo": dest, "itemPattern": "!**/*.pdb"})
	wantResults(t, f, protocol.Succeeded)
	if got := extTree(t, dest); len(got) != 3 || got["drop/app.pdb"] != "" {
		t.Fatalf("files %v", got)
	}
	if x := calls()[len(c)]; x.Auth != "Bearer bearer-tok-9" {
		t.Errorf("token call %+v", x)
	}

	// Nothing matches: a warning, and still success.
	dest = t.TempDir()
	f, _ = extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "ci", "jobName": "team/orders-api",
		"saveTo": dest, "itemPattern": "nothing/**"})
	wantResults(t, f, protocol.Succeeded)
	if !issueWith(f, 1, "itemPattern kept none of the 4 artifacts of team/orders-api #12") || len(extTree(t, dest)) != 0 {
		t.Errorf("issues %+v", f.record(1).Issues)
	}
}

func TestExternalJobArtifactCommits(t *testing.T) {
	host, calls := extArtifactServer(t, "drop/app.zip")
	dest := t.TempDir()
	f, _ := extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "ci", "jobName": "team/orders-api",
		"saveTo": dest, "ciBuild": "buildnumber", "ciBuildNumber": "412", "downloadCommitsAndWorkItems": "true",
		"startCiBuildNumber": "410", "artifactDetailsFileNameSuffix": "v1"})
	wantResults(t, f, protocol.Succeeded)
	got := extTree(t, dest)
	want := `[
  {
    "id": "c3",
    "message": "third",
    "author": "Ann",
    "timestamp": "2023-11-14T22:13:20Z",
    "build": 412
  },
  {
    "id": "c2",
    "message": "second",
    "author": "Bo",
    "build": 412
  },
  {
    "id": "c1",
    "message": "first",
    "author": "Ann",
    "timestamp": "2023-07-22T04:26:40Z",
    "build": 410
  }
]
`
	if got["commits_v1.json"] != want || got["drop/app.zip"] != "content of drop/app.zip" || len(got) != 2 {
		t.Fatalf("files %v", got)
	}
	for _, l := range []string{"Build #411 does not exist on the server, so its commits are skipped",
		"Saved 3 commits of builds #410 to #412", "Work items are not saved: the platform has no work-item tracker"} {
		if !hasLine(t, f, 1, l) {
			t.Errorf("no line %q in %q", l, f.stepOutput(t, 1))
		}
	}
	if slices.ContainsFunc(calls(), func(c extCall) bool { return strings.Contains(c.Path, "/409/") }) {
		t.Error("read a build before startCiBuildNumber")
	}

	// The last successful build alone, as commits.json; no commits there is an empty list.
	dest = t.TempDir()
	f, _ = extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "ci", "jobName": "team/orders-api",
		"saveTo": dest, "downloadCommitsAndWorkItems": "true", "startCiBuildNumber": "1", "itemPattern": "none"})
	wantResults(t, f, protocol.Succeeded) // startCiBuildNumber applies to BuildNumber only
	if got := extTree(t, dest); len(got) != 1 || got["commits.json"] != "[]\n" {
		t.Fatalf("files %v", got)
	}
	if !hasLine(t, f, 1, "Saved 0 commits of builds #12 to #12") {
		t.Errorf("log %q", f.stepOutput(t, 1))
	}
}

func TestExternalJobArtifactRefusals(t *testing.T) {
	for _, bad := range []string{"../evil.txt", "drop/../../evil.txt", "/etc/evil", `drop\..\evil.txt`, "drop//x"} {
		host, calls := extArtifactServer(t, "drop/ok.txt", bad)
		dest := filepath.Join(t.TempDir(), "in")
		f, _ := extRun(t, host, "ExternalJobArtifactDownload", map[string]string{"ciServerConnection": "ci", "jobName": "team/orders-api",
			"saveTo": dest})
		wantResults(t, f, protocol.Failed)
		if !issueWith(f, 1, "the artifact path '"+bad+"' leaves saveTo, so nothing was downloaded") {
			t.Errorf("%s: issues %+v", bad, f.record(1).Issues)
		}
		if len(calls()) != 1 {
			t.Errorf("%s: calls %+v", bad, calls())
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "evil.txt")); err == nil {
			t.Errorf("%s was written", bad)
		}
	}
	host, _ := extArtifactServer(t)
	for _, c := range []struct {
		in    map[string]string
		issue string
	}{
		{map[string]string{"jobName": "gone"}, "the external CI server has no job 'gone' with build lastSuccessfulBuild"},
		{map[string]string{"jobName": "team/orders-api", "ciBuild": "BuildNumber", "ciBuildNumber": "x"}, "the input ciBuildNumber must be a build number"},
		{map[string]string{"jobName": "team/orders-api", "ciBuild": "BuildNumber", "ciBuildNumber": "412", "downloadCommitsAndWorkItems": "true",
			"startCiBuildNumber": "413"}, "startCiBuildNumber 413 is after ciBuildNumber 412"},
		{map[string]string{"jobName": "team/orders-api", "downloadCommitsAndWorkItems": "true", "artifactDetailsFileNameSuffix": "../x"},
			"artifactDetailsFileNameSuffix '../x' does not make a plain file name"},
	} {
		c.in["ciServerConnection"], c.in["saveTo"] = "ci", t.TempDir()
		f, _ := extRun(t, host, "ExternalJobArtifactDownload", c.in)
		wantResults(t, f, protocol.Failed)
		if !issueWith(f, 1, c.issue) {
			t.Errorf("%v: issues %+v", c.in, f.record(1).Issues)
		}
	}
}
