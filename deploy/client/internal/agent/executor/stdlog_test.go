// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"minzo.dev/minzo/internal/httptask"
	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/protocol"
)

// stdStep is a step 1 of a job with a reporter that masks s3cr3t, for the helpers of stdlog.go;
// lines flushes the reporter and returns the step's stored lines.
func stdStep(t *testing.T) (s *stepRun, lines func() []string) {
	t.Helper()
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	m := mask.New("s3cr3t")
	s = &stepRun{j: &job{rep: r, m: m}, step: &messageStep{Seq: 1}, m: m, once: map[string]bool{}}
	return s, func() []string {
		flushed(t, r)
		return f.stepLines(t, 1)
	}
}

func TestStdlogHelpers(t *testing.T) {
	s, lines := stdStep(t)
	s.section("Build")
	s.group("Restore\npackages")
	s.command([]string{"curl", "-H", "Authorization: s3cr3t", "--url", "a b", ""})
	s.stat("Key", "value s3cr3t")
	s.endgroup()
	want := []string{
		"##[section]Build",
		`##[group]Restore\npackages`,
		`##[command]curl -H "Authorization: ***" --url "a b" ""`,
		"Key: value ***",
		"##[endgroup]",
	}
	if got := lines(); !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
}

// TestCommandMasksSecretWithQuote covers F13: a secret containing a double quote must not survive
// command()'s quoting; masking now runs before the " is escaped to \", which the masker never held.
func TestCommandMasksSecretWithQuote(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	const secret = `sup"ersecret`
	m := mask.New(secret)
	s := &stepRun{j: &job{rep: r, m: m}, step: &messageStep{Seq: 1}, m: m, once: map[string]bool{}}
	s.command([]string{"helm", "--set", "pass=" + secret})
	flushed(t, r)
	for _, l := range f.stepLines(t, 1) {
		if strings.Contains(l, secret) || strings.Contains(l, `sup\"ersecret`) {
			t.Fatalf("the secret leaked into %q", l)
		}
	}
}

func TestTransferProgressThrottle(t *testing.T) {
	for _, tc := range []struct {
		name         string
		total, chunk int64
		wantLines    int
		wantLast     string
	}{
		{"under 8 MiB prints nothing", 7 << 20, 4 << 10, 0, ""},
		{"100 MiB in 1 MiB reads, a line per 10 percent", 100 << 20, 1 << 20, 10, "Up: 100% (100.0 MiB of 100.0 MiB)"},
		{"64 MiB in 4 KiB reads is still 10 lines", 64 << 20, 4 << 10, 10, "Up: 100% (64.0 MiB of 64.0 MiB)"},
		{"one read of everything is one line", 20 << 20, 20 << 20, 1, "Up: 100% (20.0 MiB of 20.0 MiB)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, lines := stdStep(t)
			tr := s.newTransfer("Up")
			for done := tc.chunk; ; done += tc.chunk {
				tr.progress(min(done, tc.total), tc.total)
				if done >= tc.total {
					break
				}
			}
			got := lines()
			if len(got) != tc.wantLines || len(got) > progressMaxLines || len(got) > 0 && got[len(got)-1] != tc.wantLast {
				t.Fatalf("%d lines, last of %q; want %d lines ending %q", len(got), got, tc.wantLines, tc.wantLast)
			}
		})
	}
}

func TestReporterMasksAndCutsInputs(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	in := map[string]string{"script": "echo s3cr3t", "pw": "s3cr3t", "big": strings.Repeat("é", protocol.MaxInputValue)}
	for i := range 60 {
		in[fmt.Sprintf("zz%02d", i)] = "v"
	}
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "x", Kind: protocol.KindTask, Status: protocol.StepRunning, Inputs: in})
	flushed(t, r)
	got := f.records[1].Inputs
	if len(got) != protocol.MaxRecordInputs || got["pw"] != "***" || got["script"] != "echo ***" ||
		len(got["big"]) > protocol.MaxInputValue || len(got["big"]) < protocol.MaxInputValue-1 || !strings.HasPrefix(got["big"], "éé") {
		t.Fatalf("inputs %d: pw %q script %q big %d bytes", len(got), got["pw"], got["script"], len(got["big"]))
	}
	if _, ok := got["zz47"]; ok {
		t.Fatalf("an entry past the first %d names was kept", protocol.MaxRecordInputs)
	}
}

// stdMessage is a job message of the given steps with a pool, a secret pw and the run's attempt.
func stdMessage(attempt int, steps ...map[string]any) map[string]any {
	msg := fakeMessage(steps...)
	msg["job"].(map[string]any)["pool"] = "Default"
	msg["run"] = map[string]any{"id": 5, "attempt": attempt}
	msg["secrets"] = map[string]string{"pw": "hunter2"}
	msg["variables"].(map[string]string)["Color"] = "blue"
	msg["readOnlyVariables"] = []string{"Color"}
	msg["repositories"] = []repository{{Alias: "self", URL: "https://git.example/p/1.git", SHA: "abc123", Ref: "refs/heads/main"}}
	msg["connections"] = map[string]protocol.Connection{"api": {Kind: "generic", URL: "https://x", Auth: protocol.ConnectionAuth{Token: "conn-secret-tok"}}}
	return msg
}

func TestInitAndFinalizeRecords(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, stdMessage(1,
		fakeStep(map[string]string{"sleep": "300ms", "pw": "$(pw)", "color": "$(Color)"}, "displayName", "build"),
		fakeStep(nil, "displayName", "Post-job: cache", "postCache", 1),
		fakeStep(nil, "displayName", "skipped", "condition", "failed()")))
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s", req.Result)
	}
	for _, tc := range []struct {
		seq        int
		name, kind string
		result     string
	}{
		{0, "Initialize job", protocol.KindInit, protocol.Succeeded},
		{1, "build", protocol.KindTask, protocol.Succeeded},
		{2, "Post-job: cache", protocol.KindPost, protocol.Succeeded},
		{3, "skipped", protocol.KindTask, protocol.Skipped},
		{4, "Finalize job", protocol.KindFinalize, protocol.Succeeded},
	} {
		r := f.record(tc.seq)
		if r.Name != tc.name || r.Kind != tc.kind || r.Result != tc.result || r.Status != protocol.StepCompleted {
			t.Errorf("record %d: %+v, want %s %s %s", tc.seq, r, tc.name, tc.kind, tc.result)
		}
		if tc.result != protocol.Skipped && (r.StartedAt == nil || r.FinishedAt == nil) {
			t.Errorf("record %d has no times: %+v", tc.seq, r)
		}
	}
	var running *protocol.TimelineRecord
	for _, r := range f.history {
		if r.Seq == 1 && r.Status == protocol.StepRunning {
			running = &r
		}
		if r.Status == protocol.StepCompleted && len(r.Inputs) != 0 {
			t.Errorf("the completed record %d carries inputs %v", r.Seq, r.Inputs)
		}
	}
	if running == nil || running.Inputs["pw"] != "***" || running.Inputs["color"] != "blue" {
		t.Fatalf("running record of step 1: %+v", running)
	}
}

var groupLine = regexp.MustCompile(`^##\[(group|endgroup)\]`)

func TestInitializeJobLog(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := stdMessage(2, fakeStep(nil, "displayName", "build"), fakeStep(nil, "displayName", "Checkout self", "kind", "checkout"))
	msg["job"].(map[string]any)["demands"] = []string{"git", "docker"}
	runJob(t, f, msg)
	log := f.stepLines(t, 0)
	text := strings.Join(log, "\n")
	for _, want := range []string{
		"##[group]Job preparation", "##[group]Job preparation parameters", "Agent: a1", "Pool: Default", "Job: Build",
		"Job timeout: 60 minutes", "Cancel timeout: 5 minutes", "Run attempt: 2", "Demands matched: git, docker",
		"Workspace folders created: ", "Work folder: ", "Read-only variables: Color",
		"  Color: blue", "  pw: ***", "  self: https://git.example/p/1.git sha abc123 ref refs/heads/main", "  api (generic)",
		"  1 task build: succeeded()", "  2 checkout Checkout self: succeeded()", "  Fake@1.0.0",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the Initialize job log lacks %q", want)
		}
	}
	if strings.Contains(text, "hunter2") || strings.Contains(text, "conn-secret-tok") {
		t.Fatal("a secret is in the Initialize job log")
	}
	open := 0
	for _, l := range log {
		switch m := groupLine.FindStringSubmatch(l); {
		case m == nil:
		case m[1] == "group":
			open++
			if open > 1 {
				t.Fatalf("a group opens inside a group: %q", log)
			}
		default:
			open--
		}
	}
	if open != 0 || strings.Count(text, "##[group]") != 2 {
		t.Fatalf("groups are not balanced in %q", log)
	}
}

// TestInitializeJobLogCut: 603 variables with the secret last, a budget of 500 entries for the
// group, then "and N more" and nothing after it.
func TestInitializeJobLogCut(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := stdMessage(1, fakeStep(nil))
	for i := range 600 {
		msg["variables"].(map[string]string)[fmt.Sprintf("v%03d", i)] = "x"
	}
	runJob(t, f, msg)
	log := f.stepLines(t, 0)
	listed := len(slices.DeleteFunc(slices.Clone(log), func(l string) bool { return !strings.HasPrefix(l, "  v") }))
	// Color and System.DefinitionId sort before the v-names; pw comes last and is cut.
	if listed != maxPreparedEntries-2 || !slices.Contains(log, "  and 103 more") || slices.Contains(log, "  pw: ***") {
		t.Fatalf("%d variables listed (want %d), log %d lines", listed, maxPreparedEntries-2, len(log))
	}
	if len(log) > maxPreparedEntries+60 {
		t.Fatalf("%d lines", len(log))
	}
}

func TestFinalizeJobLog(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := stdMessage(1,
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=plain;isOutput=true]one\n##mz[task.setvariable variable=hid;isOutput=true;issecret=true]two\n##mz[task.logissue type=warning]careful"}, "name", "mk"),
		fakeStep(map[string]string{"result": "Failed"}, "continueOnError", true))
	runJob(t, f, msg)
	n := len(msg["steps"].([]map[string]any)) + 1
	log := f.stepLines(t, n)
	for _, want := range []string{"Output variables set: 2", "  mk.hid: ***", "  mk.plain: one", "Issues: 0 errors, 1 warnings",
		"Result: SucceededWithIssues"} {
		if !slices.Contains(log, want) {
			t.Errorf("the Finalize job log lacks %q: %q", want, log)
		}
	}
	if !slices.ContainsFunc(log, func(l string) bool { return strings.HasPrefix(l, "Temp folder emptied: ") }) ||
		!slices.ContainsFunc(log, func(l string) bool { return strings.HasPrefix(l, "Duration: ") }) {
		t.Errorf("the Finalize job log: %q", log)
	}
	if r := f.record(n); r.Kind != protocol.KindFinalize || r.Name != "Finalize job" {
		t.Fatalf("record %+v", r)
	}
}

// oldServer refuses the standard records and their lines with 400, as a server before ADR 0026.
// runWithConfig runs msg to its end under cfg, with short report waits.
func runWithConfig(t *testing.T, cfg Config, msg map[string]any) protocol.CompleteRequest {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	req, ok := Run(context.Background(), cfg, NewControl(time.Hour, 5*time.Minute), raw)
	if !ok {
		t.Fatal("the job is not to be completed")
	}
	return req
}

type oldServer struct {
	*fakeReports
	last           int
	timelineRefuse atomic.Int32
}

func (o *oldServer) Timeline(ctx context.Context, id int64, tok string, recs []protocol.TimelineRecord) error {
	for _, r := range recs {
		if r.Seq == 0 || r.Seq == o.last {
			o.timelineRefuse.Add(1)
			return statusErr(http.StatusBadRequest)
		}
	}
	return o.fakeReports.Timeline(ctx, id, tok, recs)
}

func (o *oldServer) Logs(ctx context.Context, id int64, tok string, b protocol.LogBatch) error {
	if b.StepSeq == 0 || b.StepSeq == o.last {
		return statusErr(http.StatusBadRequest)
	}
	return o.fakeReports.Logs(ctx, id, tok, b)
}

func TestOldServerRefusingStandardRecordsIsTolerated(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	o := &oldServer{fakeReports: f, last: 3}
	req := runWithConfig(t, Config{Client: o, Work: t.TempDir(), Secret: "x", Agent: map[string]string{"Agent.Name": "a1"}},
		fakeMessage(fakeStep(map[string]string{"out": "hello"}), fakeStep(map[string]string{"result": "Failed"})))
	if req.Result != protocol.Failed {
		t.Fatalf("job %s", req.Result)
	}
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if got := f.stepLines(t, 1); !slices.Contains(got, "hello") {
		t.Fatalf("step 1 log %q", got)
	}
	var warns []string
	for _, is := range req.Issues {
		if strings.Contains(is.Message, "older server") {
			warns = append(warns, is.Message)
		}
		if is.Type == protocol.IssueWarning && strings.Contains(is.Message, "refused") {
			t.Errorf("a real drop was warned of: %s", is.Message)
		}
	}
	if len(warns) != 1 || o.timelineRefuse.Load() != 1 {
		t.Fatalf("%d warnings %q, %d refused posts", len(warns), warns, o.timelineRefuse.Load())
	}
	for _, seq := range []int{0, 3} {
		if _, ok := f.records[seq]; ok {
			t.Errorf("record %d was stored", seq)
		}
		for k := range f.lines {
			if k[0] == seq {
				t.Errorf("line %v of step %d was stored", k, seq)
			}
		}
	}
}

// strictOldServer decodes a record with DisallowUnknownFields: any record with kind or inputs gets
// 400, as does a standard one.
type strictOldServer struct{ oldServer }

func (o *strictOldServer) Timeline(ctx context.Context, id int64, tok string, recs []protocol.TimelineRecord) error {
	for _, r := range recs {
		if r.Kind != "" || r.Inputs != nil {
			return statusErr(http.StatusBadRequest)
		}
	}
	return o.oldServer.Timeline(ctx, id, tok, recs)
}

func TestOldServerRejectingKindAndInputsKeepsStepRecords(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	o := &strictOldServer{oldServer{fakeReports: f, last: 3}}
	req := runWithConfig(t, Config{Client: o, Work: t.TempDir(), Secret: "x", Agent: map[string]string{"Agent.Name": "a1"}},
		fakeMessage(fakeStep(map[string]string{"out": "hello"}), fakeStep(map[string]string{"result": "Failed"})))
	if req.Result != protocol.Failed {
		t.Fatalf("job %s", req.Result)
	}
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	for _, h := range f.history {
		if h.Kind != "" || h.Inputs != nil {
			t.Errorf("record %+v carries kind or inputs", h)
		}
	}
	if r := f.record(1); r.Status != protocol.StepCompleted || r.StartedAt == nil || r.FinishedAt == nil {
		t.Fatalf("record 1 %+v", r)
	}
}

func TestNewServerGetsKindAndInputs(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "a", Kind: protocol.KindTask, Inputs: map[string]string{"out": "hello"}, Status: protocol.StepRunning})
	flushed(t, r)
	if got := f.record(1); got.Kind != protocol.KindTask || got.Inputs["out"] != "hello" || len(r.warnings()) != 0 {
		t.Fatalf("record %+v, warnings %v", got, r.warnings())
	}
}

func TestOldServerRejectingInputsOnARecordKeepsIt(t *testing.T) {
	f := &fakeReports{}
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 20 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 20 * time.Millisecond}
	r, err := newJobReporter(context.Background(), &strictOldServer{oldServer{fakeReports: f, last: 3}}, 7, "mzj_x", t.TempDir(), mask.New("s3cr3t"), func() {})
	reportTimes = saved
	if err != nil {
		t.Fatal(err)
	}
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "a", Kind: protocol.KindTask, Inputs: map[string]string{"out": "hello"}, Status: protocol.StepRunning})
	flushed(t, r)
	if got := f.record(1); got.Name != "a" || got.Kind != "" || got.Inputs != nil || len(r.warnings()) != 1 {
		t.Fatalf("record %+v, warnings %v", got, r.warnings())
	}
}

func TestStandardStepsAtTheLineCap(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	r.setFinalSeq(2)
	r.mu.Lock()
	r.written = protocol.MaxDispatchLines - 3
	r.consumed.Store(int64(r.written))
	r.mu.Unlock()
	r.stepRecord(protocol.TimelineRecord{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepRunning})
	r.line(0, "##[group]Job preparation")
	r.line(0, "Agent: a1")
	r.endStep(0)
	r.line(0, "##[endgroup]") // the dispatch's last storable line: the marker replaces it
	r.line(2, "Result: Succeeded")
	r.endStep(2)
	r.stepRecord(protocol.TimelineRecord{Seq: 2, Name: "Finalize job", Kind: protocol.KindFinalize, Status: protocol.StepCompleted, Result: protocol.Succeeded})
	flushed(t, r)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.lines) != 3 || f.lines[[2]int{0, 1}] != "##[group]Job preparation" || f.lines[[2]int{0, 3}] != logCapMarker {
		t.Fatalf("lines %v", f.lines)
	}
	if f.records[0].Kind != protocol.KindInit || f.records[2].Result != protocol.Succeeded {
		t.Fatalf("records %+v", f.records)
	}
	if w := r.warnings(); len(w) != 1 || !strings.Contains(w[0].Message, "limit") {
		t.Fatalf("warnings %v", w)
	}
}

func TestPublishStatistics(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	writeTree(t, src, map[string]string{"bin/app": strings.Repeat("0123456789", 2000), "readme.md": "hi"})
	req := runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "drop"})))
	a, _, _ := f.committed(t, "drop")
	log := f.stepLines(t, 1)
	text := "\n" + strings.Join(log, "\n") + "\n"
	for _, want := range []string{"\nArtifact: drop\n", "\nPath: " + src + "\n", "\nFiles processed: 2\n",
		"\nSize before packing: 20002 bytes (19.5 KiB)\n", "\nSize after packing: " + strconv.FormatInt(a.Size, 10),
		"\nSHA-256: " + a.SHA256 + "\n", "\nUpload attempts: 1\n", "\nUpload duration: ", "\nAverage rate: "} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q:\n%s", strings.TrimSpace(want), text)
		}
	}
	if !regexp.MustCompile(`\nCompression saved: (9\d\.\d|[1-8]\d\.\d)%\n`).MatchString(text) {
		t.Errorf("compression line missing or odd:\n%s", text)
	}
	for _, bad := range []string{"chunk", "dedup", "Upload progress"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(bad)) {
			t.Errorf("the log of a small archive holds %q", bad)
		}
	}
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s", req.Result)
	}
}

func TestPublishProgressLines(t *testing.T) {
	f := newArtifactReports(t)
	src := t.TempDir()
	big := make([]byte, 9<<20)
	rng := rand.NewChaCha8([32]byte{1})
	rng.Read(big)
	if err := os.WriteFile(filepath.Join(src, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	runJob(t, f, fakeMessage(publishStep(map[string]string{"targetPath": src, "artifact": "big"})))
	wantResults(t, f, protocol.Succeeded)
	n := 0
	for _, l := range f.stepLines(t, 1) {
		if strings.HasPrefix(l, "Upload progress: ") {
			n++
		}
	}
	if n < 1 || n > progressMaxLines {
		t.Fatalf("%d progress lines: %q", n, f.stepLines(t, 1))
	}
}

func TestDownloadStatistics(t *testing.T) {
	f := newArtifactReports(t)
	b := tarGz(t, file("a.txt", "a"), file("sub/b.txt", "b"))
	f.published("drop", b)
	a, _, _ := f.committed(t, "drop")
	runJob(t, f, fakeMessage(downloadStep(map[string]string{"artifactName": "drop"})))
	wantResults(t, f, protocol.Succeeded)
	text := "\n" + strings.Join(f.stepLines(t, 1), "\n") + "\n"
	for _, want := range []string{"\nArtifact: drop\n", "\nRun: " + strconv.Itoa(fakeRunID) + "\n", "\nFiles extracted: 2\n",
		"\nSize: " + sizeText(a.Size) + "\n", "\nSHA-256 verified: " + a.SHA256 + "\n", "\nDownload duration: "} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q:\n%s", strings.TrimSpace(want), text)
		}
	}
}

func TestCheckoutStatistics(t *testing.T) {
	srv := checkoutHost(t, checkoutToken)
	shas := appRepo(t, srv)
	repo := repoPin(srv, "self", "team/app", shas[2])
	repo.Ref = "refs/heads/main"
	work := t.TempDir()
	f, req := runCheckout(t, work, checkoutToken, []repository{repo}, checkoutStep("self", "fetchDepth", "1"))
	wantSucceeded(t, f, req)
	text := "\n" + strings.Join(f.stepLines(t, 1), "\n") + "\n"
	for _, want := range []string{"\nDestination: " + filepath.Join(work, "12", "s") + "\n", "\nRef: refs/heads/main\n", "\nFetch depth: 1\n", "\n##[command]git fetch --no-tags ",
		"\n##[command]git checkout --force --detach " + shas[2] + "\n", "\nHEAD is now at " + shas[2][:7] + " three\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q:\n%s", strings.TrimSpace(want), text)
		}
	}
	if strings.Contains(text, checkoutToken) {
		t.Fatalf("the log holds the token:\n%s", text)
	}
	for _, r := range f.history {
		if r.Seq == 1 && r.Status == protocol.StepRunning {
			if r.Kind != protocol.KindCheckout || r.Inputs["repository"] != "self" || r.Inputs["fetchDepth"] != "1" {
				t.Fatalf("running record %+v", r)
			}
			return
		}
	}
	t.Fatal("no running record of the checkout")
}

func TestCacheStatistics(t *testing.T) {
	newFakeTask(t)
	newWriteTask(t)
	f := newArtifactReports(t)
	work, _ := cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f, work, fakeMessage(cacheStep(npmInputs), writeStep("deps/pkg.txt", "pkg"), postCacheStep(1)))
	miss := strings.Join(f.stepLines(t, 1), "\n")
	save := strings.Join(f.stepLines(t, 3), "\n")
	if !strings.Contains(miss, "Resolved the cache key "+npmKey()) || !strings.Contains(miss, "\nCache hit: miss") ||
		!strings.Contains(save, "\nFiles: 1\n") || !strings.Contains(save, "\nSave duration: ") || !strings.Contains(save, "\nSize: ") {
		t.Fatalf("miss log:\n%s\nsave log:\n%s", miss, save)
	}
	f2 := newArtifactReports(t)
	f2.seedCache(t, npmKey(), file("pkg.txt", "x"))
	work, _ = cacheWork(t, map[string]string{"package-lock.json": "v1"})
	runInWork(t, f2, work, fakeMessage(cacheStep(npmInputs)))
	hit := strings.Join(f2.stepLines(t, 1), "\n")
	for _, want := range []string{"\nCache hit: exact\n", "\nMatched key: " + npmKey() + "\n", "\nFiles: 1\n", "\nRestore duration: "} {
		if !strings.Contains(hit, want) {
			t.Errorf("the hit log lacks %q:\n%s", strings.TrimSpace(want), hit)
		}
	}
}

func TestHTTPRequestStatistics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()
	f := &fakeReports{}
	runJob(t, f, fakeMessage(httpStep(map[string]string{"url": srv.URL + "/ping?token=abc123", "method": "get"})))
	text := "\n" + strings.Join(f.stepLines(t, 1), "\n") + "\n"
	if !strings.Contains(text, "\nRequest: GET "+srv.URL+"/ping?***\n") || !strings.Contains(text, "\nStatus: 200\n") ||
		!strings.Contains(text, "\nRequest duration: ") || strings.Contains(text, "abc123") {
		t.Fatalf("log:\n%s", text)
	}
}

func TestRequestText(t *testing.T) {
	conn := &httptask.Connection{URL: "https://api.example/v1/"}
	for _, tc := range []struct {
		in   map[string]string
		conn *httptask.Connection
		want string
	}{
		{map[string]string{"url": "https://h/a?x=1&y=2#f"}, nil, "POST https://h/a?***#f"},
		{map[string]string{"url": "https://u:pw@h/a", "method": "put"}, nil, "PUT https://u:xxxxx@h/a"},
		{map[string]string{"urlSuffix": "/items?key=k", "method": "GET"}, conn, "GET https://api.example/v1/items?***"},
	} {
		if got := requestText(tc.in, tc.conn); got != tc.want {
			t.Errorf("requestText(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
