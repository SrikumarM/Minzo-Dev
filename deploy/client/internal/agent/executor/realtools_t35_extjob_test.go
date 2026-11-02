// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool run of ExternalJobQueue@1 and ExternalJobArtifactDownload@1 against the official LTS
// container of the external CI server, started with realtools/t35extjob/rt35.groovy:
//   T35_CI        its URL
//   T35_CI_TOKEN  the API token of its user ci

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestRealT35ExternalJob(t *testing.T) {
	base, tok := envOrSkip(t, "T35_CI"), envOrSkip(t, "T35_CI_TOKEN")
	saved := extJobPoll
	extJobPoll = 500 * 1e6
	t.Cleanup(func() { extJobPoll = saved })
	newFakeTask(t)
	work := t.TempDir()
	q := func(job string, kv ...string) map[string]any {
		in := map[string]string{"serverEndpoint": "ci", "jobName": job, "retryCount": "1", "delayBetweenRetries": "1"}
		for i := 0; i+1 < len(kv); i += 2 {
			in[kv[i]] = kv[i+1]
		}
		return step("ExternalJobQueue", in, "condition", "always()")
	}
	dl := func(conn string, kv ...string) map[string]any {
		in := map[string]string{"ciServerConnection": conn, "jobName": "rt35-job"}
		for i := 0; i+1 < len(kv); i += 2 {
			in[kv[i]] = kv[i+1]
		}
		return step("ExternalJobArtifactDownload", in, "condition", "always()")
	}
	f := &fakeReports{}
	runInWork(t, f, work, t3conns(fakeMessage(
		q("rt35-job"),
		q("rt35-param", "isParameterizedJob", "true", "jobParameters", "GREETING=hi there"),
		q("rt35-fail"),
		dl("ci", "saveTo", "got", "downloadCommitsAndWorkItems", "true"),
		dl("ci", "saveTo", "got2", "ciBuild", "BuildNumber", "ciBuildNumber", "1", "itemPattern", "**/*.txt", "downloadCommitsAndWorkItems", "true",
			"artifactDetailsFileNameSuffix", "b1"),
		dl("bad", "saveTo", "got3"),
	), map[string]protocol.Connection{
		"ci":  {Kind: "generic", URL: base, Auth: protocol.ConnectionAuth{Username: "ci", Token: tok}},
		"bad": {Kind: "generic", URL: base, Auth: protocol.ConnectionAuth{Username: "ci", Token: "0123456789abcdef0123456789abcdef"}},
	}))
	for seq := 1; seq <= 6; seq++ {
		t.Logf("---- step %d: %s %q", seq, f.record(seq).Result, issueTexts(f.record(seq).Issues))
		for _, l := range f.stepLines(t, seq) {
			t.Log(l)
		}
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	if hasLine(t, f, 1, "\x1b[8mha:") || !hasLine(t, f, 1, `Started by upstream project "rt35-job" build number `) {
		t.Errorf("console notes are not stripped")
	}
	for _, w := range []string{"hello from rt35", "downstream ran"} {
		if !hasLine(t, f, 1, w) {
			t.Errorf("step 1 has no line %q", w)
		}
	}
	if !hasLine(t, f, 2, "greeting=hi there") {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	src := filepath.Join(work, "12", "s")
	if got := readFile(t, filepath.Join(src, "got", "out", "sub", "a.txt")); got != "artifact-body\n" {
		t.Errorf("a.txt %q", got)
	}
	readFile(t, filepath.Join(src, "got", "out", "b.log"))
	t.Logf("commits.json: %s", readFile(t, filepath.Join(src, "got", "commits.json")))
	readFile(t, filepath.Join(src, "got2", "commits_b1.json"))
	if _, err := os.Stat(filepath.Join(src, "got2", "out", "b.log")); err == nil {
		t.Errorf("itemPattern **/*.txt kept b.log")
	}
	noSecretInLog(t, f, 6, tok)
}
