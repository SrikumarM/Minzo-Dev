// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/tar"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// Inputs the compiler cannot judge reach the agent: paths, archive contents, URLs and free
// text. Each case must fail its step with a clear issue and write nothing outside the folder it
// was given. Markers are harmless: a shell that ran one would only print INJECTED.

// fence makes work/deep/er, a folder whose parents hold a canary file each, and returns it with
// a check that the parents hold nothing else when the test ends.
func fence(t *testing.T) (string, func()) {
	t.Helper()
	work := t.TempDir()
	inner := filepath.Join(work, "deep", "er")
	writeTree(t, work, map[string]string{"canary": "c", "deep/canary": "c", "deep/er/.keep": ""})
	return inner, func() {
		t.Helper()
		for _, dir := range []string{work, filepath.Join(work, "deep")} {
			var names []string
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				names = append(names, e.Name())
			}
			want := []string{"canary", "deep"}
			if dir != work {
				want = []string{"canary", "er"}
			}
			if !slices.Equal(names, want) {
				t.Fatalf("%s holds %q, want %q: a step wrote outside its folder", dir, names, want)
			}
		}
	}
}

// noMarkerRan fails when a step printed the marker on its own line, as a shell running it would.
func noMarkerRan(t *testing.T, f *fakeReports, seq int) {
	t.Helper()
	for _, l := range f.stepOutput(t, seq) {
		if strings.TrimSpace(l) == "INJECTED" {
			t.Fatalf("step %d ran a marker: %q", seq, f.stepOutput(t, seq))
		}
	}
}

// TestNegativeFileExtract: an archive entry that is absolute, has a drive, climbs with .. or
// \.., or is a hard link, a device or a link out of the folder fails the step naming the
// entry; so do a file that is no archive, a cut-off archive and an archive that does not exist.
func TestNegativeFileExtract(t *testing.T) {
	work, fenced := fence(t)
	dest := filepath.Join(work, "dest")
	archives := map[string][]byte{
		"abs.zip":      zipOf(t, "/abs.txt", "x"),
		"drive.zip":    zipOf(t, "C:/drive.txt", "x"),
		"backup.zip":   zipOf(t, `..\..\escaped.txt`, "x"),
		"middle.zip":   zipOf(t, "a/../../../escaped.txt", "x"),
		"dotdot.zip":   zipOf(t, "./../escaped.txt", "x"),
		"marker.zip":   zipOf(t, "../$(echo INJECTED).txt", "x"),
		"up.tgz":       tarGz(t, file("ok.txt", "ok"), file("../../escaped.txt", "x")),
		"hard.tgz":     tarGz(t, tarEntry{name: "h", typ: tar.TypeLink, body: "../../canary"}),
		"device.tgz":   tarGz(t, tarEntry{name: "dev", typ: tar.TypeChar}),
		"symlink.tgz":  tarGz(t, tarEntry{name: "s", typ: tar.TypeSymlink, body: "../../canary"}),
		"absolute.tgz": tarGz(t, tarEntry{name: "s", typ: tar.TypeSymlink, body: "/etc/passwd"}),
		"garbage.zip":  []byte("this is not an archive at all"),
		"cut.zip":      zipOf(t, "a.txt", strings.Repeat("a", 4096))[:60],
	}
	names := slices.Sorted(maps.Keys(archives))
	var steps []map[string]any
	for _, n := range names {
		writeBytes(t, filepath.Join(work, "in", n), archives[n])
		steps = append(steps, fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "in", n), "destinationFolder": dest}))
	}
	steps = append(steps, fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "in", "missing.zip"), "destinationFolder": dest}))
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(steps...))
	want := map[string]string{
		"abs.zip": `"/abs.txt" would land outside`, "drive.zip": `"C:/drive.txt" would land outside`,
		"backup.zip": `escaped.txt" would land outside`, "middle.zip": `"a/../../../escaped.txt" would land outside`,
		"dotdot.zip": `"./../escaped.txt" would land outside`, "marker.zip": `"../$(echo INJECTED).txt" would land outside`,
		"up.tgz": `"../../escaped.txt" would land outside`, "hard.tgz": `"h" is not a file, a folder or a link`,
		"device.tgz": `"dev" is not a file, a folder or a link`, "symlink.tgz": `"s" points to "../../canary", outside`,
		"absolute.tgz": `"s" points to "/etc/passwd", outside`, "garbage.zip": "extract", "cut.zip": "extract",
	}
	if runtime.GOOS == "windows" {
		want["symlink.tgz"], want["absolute.tgz"] = `link "s", which a Windows agent does not extract`, `link "s", which a Windows agent does not extract`
	}
	for i, n := range names {
		if r := f.record(i + 1).Result; r != protocol.Failed {
			t.Errorf("%s: step %s, issues %q", n, r, issueTexts(f.record(i+1).Issues))
			continue
		}
		wantIssue(t, f, i+1, want[n])
	}
	wantIssue(t, f, len(names)+1, "no archive matches 'archiveFilePatterns'")
	fenced()
	if got := tree(t, dest); slices.Contains(got, "escaped.txt") || slices.Contains(got, "h") || slices.Contains(got, "s") {
		t.Fatalf("dest %q", got)
	}
}

// TestNegativeFileCopy: a Contents pattern that matches outside SourceFolder fails the step
// before it cleans or copies anything, retryCount and delayBetweenRetries must be whole numbers,
// and a SourceFolder that does not exist copies nothing.
func TestNegativeFileCopy(t *testing.T) {
	work, fenced := fence(t)
	src, dst := filepath.Join(work, "src"), filepath.Join(work, "dst")
	writeTree(t, src, map[string]string{"a.txt": "a"})
	writeTree(t, work, map[string]string{"secret.txt": "s", "dst/old.txt": "o"})
	step := func(kv ...string) map[string]any {
		in := map[string]string{"SourceFolder": src, "TargetFolder": dst}
		for i := 0; i+1 < len(kv); i += 2 {
			in[kv[i]] = kv[i+1]
		}
		return fileStep("FileCopy", in)
	}
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		step("Contents", "../**"),
		step("Contents", "../secret.txt"),
		step("Contents", filepath.Join(work, "secret.txt")),
		step("Contents", "**", "retryCount", "abc"),
		step("Contents", "**", "retryCount", "-1"),
		step("Contents", "**", "delayBetweenRetries", ";echo INJECTED"),
		step("SourceFolder", filepath.Join(work, "missing"), "Contents", "**", "failOnEmpty", "true"),
		step("Contents", "**\n../secret.txt", "CleanTargetFolder", "true"),
	))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed)
	for seq := 1; seq <= 3; seq++ {
		wantIssue(t, f, seq, "is outside SourceFolder")
	}
	// The refusal comes before the clean and before any copy, so the target keeps what it held.
	wantIssue(t, f, 8, "secret.txt is outside SourceFolder")
	if got := tree(t, dst); !slices.Equal(got, []string{"old.txt"}) {
		t.Fatalf("dst %q: the step cleaned or copied before it refused", got)
	}
	wantIssue(t, f, 4, "the input 'retryCount' is 'abc': use a whole number, 0 or more")
	wantIssue(t, f, 5, "the input 'retryCount' is '-1'")
	wantIssue(t, f, 6, "the input 'delayBetweenRetries' is ';echo INJECTED'")
	wantIssue(t, f, 7, "no file under")
	noMarkerRan(t, f, 6)
	if _, err := os.Stat(filepath.Join(dst, "secret.txt")); !os.IsNotExist(err) {
		t.Fatalf("a file from outside SourceFolder was copied: %v", err)
	}
	fenced()
}

// TestNegativeCleanGuard: CleanTargetFolder and cleanDestinationFolder, which defaults to true,
// refuse a folder that holds the workspace, such as the work folder above it, and leave it whole.
func TestNegativeCleanGuard(t *testing.T) {
	work := t.TempDir()
	writeTree(t, work, map[string]string{"other-pipeline/keep.txt": "k", "in/a.zip": "", "src/x": "x"})
	writeBytes(t, filepath.Join(work, "in", "a.zip"), zipOf(t, "f.txt", "f"))
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(
		fileStep("FileCopy", map[string]string{"SourceFolder": filepath.Join(work, "src"), "TargetFolder": "$(Pipeline.Workspace)/..", "CleanTargetFolder": "true"}),
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "in", "a.zip"), "destinationFolder": "../.."}),
		fileStep("FileExtract", map[string]string{"archiveFilePatterns": filepath.Join(work, "in", "a.zip"), "destinationFolder": "$(Build.SourcesDirectory)/.."}),
	))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Failed)
	for seq := 1; seq <= 3; seq++ {
		wantIssue(t, f, seq, "will not empty")
	}
	if got := readFile(t, filepath.Join(work, "other-pipeline", "keep.txt")); got != "k" {
		t.Fatalf("keep.txt %q", got)
	}
}

// TestNegativeHTTPRequest: a URL that is not absolute http or https, a urlSuffix that moves a
// connection's request to another host, headers that are not a JSON object or hold a line break,
// and counts that are not whole numbers all fail the step before a request reaches the server.
func TestNegativeHTTPRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	for _, c := range []struct {
		in   map[string]string
		conn bool
		want string
	}{
		{map[string]string{"url": "file:///etc/passwd"}, false, "base URL 'file:///etc/passwd' is not an absolute http or https URL"},
		{map[string]string{"url": "ftp://" + host + "/x"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "gopher://" + host + "/"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "javascript:alert(1)"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "//" + host + "/x"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": host + "/x"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "http://"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "http:///x"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "$(echo INJECTED)"}, false, "is not an absolute http or https URL"},
		{map[string]string{"url": "http://" + host + "/;echo INJECTED", "headers": "not json"}, false, "input 'headers' must be a JSON object"},
		{map[string]string{"url": "http://" + host + "/", "headers": `{"X-A": "a\r\nX-B: b"}`}, false, "invalid header field value"},
		{map[string]string{"url": "http://" + host + "/", "headers": `{"Bad Name": "a"}`}, false, "invalid header field name"},
		{map[string]string{"url": "http://" + host + "/", "retries": "abc"}, false, "the input 'retries' is 'abc': use a whole number, 0 or more"},
		{map[string]string{"url": "http://" + host + "/", "timeoutSeconds": "`echo INJECTED`"}, false, "the input 'timeoutSeconds' is '`echo INJECTED`'"},
		{map[string]string{"url": "http://" + host + "/", "expectedStatus": "abc"}, false, "expectedStatus"},
		{map[string]string{"serviceConnection": "api", "urlSuffix": "@169.254.169.254/"}, true, "input 'urlSuffix' changes the request from host"},
		{map[string]string{"serviceConnection": "api", "urlSuffix": "/x\x00y"}, true, "input 'urlSuffix' makes an invalid URL"},
		{map[string]string{"serviceConnection": "nosuch"}, false, "nosuch"},
	} {
		in := c.in
		in["method"], in["retryIntervalSeconds"] = "GET", "0"
		msg := fakeMessage(httpStep(in))
		if c.conn {
			msg["connections"] = map[string]protocol.Connection{"api": {Kind: "generic", URL: srv.URL, Auth: protocol.ConnectionAuth{Token: "conn-token"}}}
		}
		f := &fakeReports{}
		before := hits.Load()
		req := runJob(t, f, msg)
		if req.Result != protocol.Failed || hits.Load() != before {
			t.Errorf("%q: job %s, %d requests reached the server, issues %q", in, req.Result, hits.Load()-before, issueTexts(f.record(1).Issues))
			continue
		}
		wantIssue(t, f, 1, c.want)
		if strings.Contains(stepText(t, f, 1, req), "conn-token") {
			t.Errorf("%q: the connection token reached the log", in)
		}
	}
}

// TestNegativeDockerArgv: markers in arguments, repository and tags stay literal words of one
// docker command line, never a shell, and an unclosed quote fails before any command runs.
func TestNegativeDockerArgv(t *testing.T) {
	for _, m := range []string{"$(echo INJECTED)", ";echo INJECTED", "`echo INJECTED`", "&& echo INJECTED", "| echo INJECTED"} {
		got, err := containerImageArgv(map[string]string{"command": "build", "repository": "acme/api", "tags": "7", "arguments": m,
			"buildContext": "/w/s"}, "", "/w/s/Dockerfile", nil)
		if err != nil {
			t.Fatalf("%q: %v", m, err)
		}
		if len(got) != 1 || got[0][0] != "docker" || slices.Contains(got[0], "sh") || slices.Contains(got[0], "-c") {
			t.Fatalf("%q: argv %q", m, got)
		}
		if words := strings.Fields(m); !slices.Equal(got[0][len(got[0])-1-len(words):len(got[0])-1], words) {
			t.Fatalf("%q: argv %q does not hold the words as written", m, got)
		}
		got, err = containerImageArgv(map[string]string{"command": "push", "repository": "acme/api" + m, "tags": m}, "", "", nil)
		if err != nil || len(got) != 1 || got[0][len(got[0])-1] != "acme/api"+m+":"+m {
			t.Fatalf("push %q: argv %q, %v", m, got, err)
		}
	}
	for _, args := range []string{`--build-arg "V=1`, `--label 'x`} {
		if _, err := containerImageArgv(map[string]string{"command": "build", "repository": "a", "arguments": args}, "", "/w/s/Dockerfile", nil); err == nil ||
			!strings.Contains(err.Error(), "unclosed") {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// TestNegativeCheckoutOptions: a checkout option that is not true or false, a fetchDepth that
// is not a whole number and a path that leaves the workspace fail the step before git runs.
func TestNegativeCheckoutOptions(t *testing.T) {
	pin := []repository{{Alias: "self", URL: "https://127.0.0.1:1/team/app.git", SHA: strings.Repeat("a", 40)}}
	cases := []struct{ k, v, want string }{
		{"clean", "maybe", `error: clean must be true or false, not "maybe"`},
		{"clean", "yes", `error: clean must be true or false, not "yes"`},
		{"persistCredentials", "1", `error: persistCredentials must be true or false, not "1"`},
		{"workspaceRepo", ";echo INJECTED", `error: workspaceRepo must be true or false, not ";echo INJECTED"`},
		{"fetchDepth", "abc", `error: fetchDepth must be 0 or a positive whole number, not "abc"`},
		{"fetchDepth", "1e3", `error: fetchDepth must be 0 or a positive whole number, not "1e3"`},
		{"fetchDepth", "$(echo INJECTED)", `error: fetchDepth must be 0 or a positive whole number, not "$(echo INJECTED)"`},
		{"path", "s/../../x", "error: the checkout path s/../../x must name a folder inside Pipeline.Workspace"},
		{"path", "x/../../../etc", "error: the checkout path x/../../../etc must name a folder inside Pipeline.Workspace"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			struct{ k, v, want string }{"path", `..\x`, `error: the checkout path ..\x must name a folder inside Pipeline.Workspace`},
			struct{ k, v, want string }{"path", `C:\x`, `error: the checkout path C:\x must be relative to Pipeline.Workspace`},
			struct{ k, v, want string }{"path", `C:x`, `error: the checkout path C:x must be relative to Pipeline.Workspace`},
			struct{ k, v, want string }{"path", `\x`, `error: the checkout path \x must be relative to Pipeline.Workspace`})
	}
	for _, c := range cases {
		work := t.TempDir()
		f, req := runCheckout(t, work, checkoutToken, pin, checkoutStep("self", c.k, c.v))
		if got := issueTexts(f.record(1).Issues); req.Result != protocol.Failed || !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s: %q: job %s, issues %q", c.k, c.v, req.Result, got)
		}
		if _, err := os.Stat(filepath.Join(work, "12", "s", ".git")); !os.IsNotExist(err) {
			t.Errorf("%s: %q: git ran: %v", c.k, c.v, err)
		}
	}
}

// TestNegativeCommandLine: a workingDirectory that does not exist, named with a marker, fails
// the step without running the script or the marker.
func TestNegativeCommandLine(t *testing.T) {
	work := t.TempDir()
	f := &fakeReports{}
	var steps []map[string]any
	for _, dir := range []string{"missing", "missing;echo INJECTED", "$(echo INJECTED)", "missing && echo INJECTED"} {
		steps = append(steps, fileStep("CommandLine", map[string]string{"script": "echo RAN", "workingDirectory": dir}))
	}
	runInWork(t, f, work, fakeMessage(steps...))
	for seq := 1; seq <= len(steps); seq++ {
		if r := f.record(seq).Result; r != protocol.Failed {
			t.Errorf("step %d: %s, output %q", seq, r, f.stepOutput(t, seq))
			continue
		}
		if len(f.record(seq).Issues) == 0 {
			t.Errorf("step %d failed with no issue", seq)
		}
		noMarkerRan(t, f, seq)
		if slices.ContainsFunc(f.stepOutput(t, seq), func(l string) bool { return strings.TrimSpace(l) == "RAN" }) {
			t.Errorf("step %d ran its script: %q", seq, f.stepOutput(t, seq))
		}
	}
}
