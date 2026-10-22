// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/protocol"
)

// ReportClient is the server side of a job's reports and artifacts; *agent.Client satisfies it.
// An error that has a StatusCode() int method is an answer of the server, any other error a
// network failure. A 409 put presign error also has CommittedBy() int64 and
// CommittedSHA256() string (R5).
type ReportClient interface {
	Timeline(ctx context.Context, id int64, jobToken string, recs []protocol.TimelineRecord) error
	Logs(ctx context.Context, id int64, jobToken string, b protocol.LogBatch) error
	Variables(ctx context.Context, id int64, jobToken string, vars []protocol.Variable) error
	Presign(ctx context.Context, jobToken string, r protocol.PresignRequest) (protocol.PresignResponse, error)
	Commit(ctx context.Context, jobToken string, r protocol.CommitRequest) error
	Resolve(ctx context.Context, jobToken string, r protocol.ResolveRequest) (protocol.ResolveResponse, error)
	SecureFile(ctx context.Context, id int64, jobToken, ref string) (protocol.SecureFileResponse, error)
	CacheRestore(ctx context.Context, jobToken string, r protocol.CacheRestoreRequest) (protocol.CacheRestoreResponse, error)
	CacheSave(ctx context.Context, jobToken string, r protocol.CacheSaveRequest) (protocol.CacheSaveResponse, error)
	CacheCommit(ctx context.Context, jobToken string, r protocol.CacheSaveRequest) error
}

// errJobGone means the server answered 401 to a report: the dispatch is no longer this agent's,
// so nothing more is sent, complete included.
var errJobGone = errors.New("the server no longer accepts reports of this job")

// reportBodyMax bounds the encoded body of one post; the server refuses bodies over 1 MiB.
const reportBodyMax = 768 << 10

// reportTiming holds the waits of a jobReporter; tests shorten them.
type reportTiming struct {
	batchWait  time.Duration // a log batch is sent this long after its first line at the latest
	backoffMin time.Duration
	backoffMax time.Duration
}

var reportTimes = reportTiming{batchWait: time.Second, backoffMin: time.Second, backoffMax: time.Minute}

// jobReporter sends one job's log lines, step records and secret variables. Lines go to a spool
// file first (spool.go); one goroutine posts records, variables and spooled lines in that order,
// retrying each post until the server takes or refuses it (KTD5).
type jobReporter struct {
	c     ReportClient
	id    int64
	token string
	m     *mask.Masker
	kill  func()
	t     reportTiming

	ctx  context.Context
	stop context.CancelFunc
	wake chan struct{}
	done chan struct{}

	spoolPath string
	out       *os.File // the spool, written by line
	in        *os.File // the spool, read by the uploader
	partial   []byte   // a spool line read without its end yet
	readBuf   []byte

	mu        sync.Mutex
	enc       *json.Encoder
	closed    bool        // flush began: nothing more is spooled or queued
	written   int         // lines spooled, the cap marker included
	stepLines map[int]int // last line number spooled per step
	stepDone  int         // the highest step seq that ended
	spoolErr  bool
	records   map[int]pendingRecord
	recordVer uint64
	vars      []protocol.Variable
	issues    []protocol.Issue

	consumed atomic.Int64 // spooled lines the server took or refused
	gone     atomic.Bool
	killOnce sync.Once
}

type pendingRecord struct {
	rec protocol.TimelineRecord
	ver uint64
}

// newJobReporter creates the spool <work>/_spool/<id>.jsonl and starts sending. Reports stop when
// ctx ends; kill is called once when the server answers 401.
func newJobReporter(ctx context.Context, c ReportClient, id int64, jobToken, work string, m *mask.Masker, kill func()) (*jobReporter, error) {
	dir := filepath.Join(work, "_spool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, strconv.FormatInt(id, 10)+".jsonl")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	in, err := os.Open(path)
	if err != nil {
		out.Close()
		return nil, err
	}
	r := &jobReporter{c: c, id: id, token: jobToken, m: m, kill: kill, t: reportTimes,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
		spoolPath: path, out: out, in: in, enc: json.NewEncoder(out),
		stepLines: map[int]int{}, records: map[int]pendingRecord{}}
	r.enc.SetEscapeHTML(false)
	r.ctx, r.stop = context.WithCancel(ctx)
	go r.run()
	return r, nil
}

func (r *jobReporter) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// stepRecord queues rec for the timeline, masked and within the server's record limits. A later
// record of the same seq replaces one not sent yet.
func (r *jobReporter) stepRecord(rec protocol.TimelineRecord) {
	rec.Name = reportCutRunes(r.m.Mask(rec.Name), protocol.MaxNameLength)
	issues := rec.Issues[:min(len(rec.Issues), protocol.MaxRecordIssues)]
	rec.Issues = make([]protocol.Issue, len(issues))
	for i, is := range issues {
		is.Code = r.m.Mask(is.Code)
		is.SourcePath = r.m.Mask(is.SourcePath)
		is.Message = mask.Cut(r.m.Mask(is.Message), protocol.MaxIssueMessage)
		rec.Issues[i] = is
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.recordVer++
	r.records[rec.Seq] = pendingRecord{rec, r.recordVer}
	r.poke()
}

// secretVariables queues secret variables a step set. One the server would refuse is dropped
// here with a warning, so it cannot take the others of its post with it.
func (r *jobReporter) secretVariables(vars ...protocol.Variable) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	for _, v := range vars {
		switch {
		case v.Name == "" || utf8.RuneCountInString(v.Name) > protocol.MaxNameLength ||
			utf8.RuneCountInString(v.StepName) > protocol.MaxNameLength:
			r.warnLocked(fmt.Sprintf("the secret variable %q of step %q was not reported: names must be 1 to %d characters",
				reportCutRunes(v.Name, 64), reportCutRunes(v.StepName, 64), protocol.MaxNameLength))
		case len(v.Value) > protocol.MaxVariableValue:
			r.warnLocked(fmt.Sprintf("the secret variable %q was not reported: its value is over %d bytes", v.Name, protocol.MaxVariableValue))
		default:
			r.vars = append(r.vars, v)
		}
	}
	r.poke()
}

// flush stops spooling and waits until every spooled line, record and variable is sent or
// dropped, or ctx ends, then removes the spool. It returns errJobGone after a 401, so the caller
// must not complete, else ctx's error when the drain did not finish. Call it once.
func (r *jobReporter) flush(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.poke()
	var err error
	select {
	case <-r.done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	r.stop()
	<-r.done
	r.out.Close()
	r.in.Close()
	os.Remove(r.spoolPath)
	if r.gone.Load() {
		return errJobGone
	}
	return err
}

// unsentLines is the number of spooled lines the server has neither taken nor refused.
func (r *jobReporter) unsentLines() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.written - int(r.consumed.Load())
}

// warnings returns the job warnings reporting added: dropped posts, the line cap, spool errors.
func (r *jobReporter) warnings() []protocol.Issue {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.issues)
}

func (r *jobReporter) warn(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.warnLocked(msg)
}

func (r *jobReporter) warnLocked(msg string) {
	r.issues = append(r.issues, protocol.Issue{Type: protocol.IssueWarning, Message: msg})
}

// post sends one report until the server takes or refuses it. A 401 marks the job gone and calls
// kill; 400, 413, 422 and other 4xx answers drop the report with a warning (R46); a network
// error, 5xx, 404, 405, 408 or 429 is retried with back-off, since an older replica during an
// upgrade answers 404 or 405. It returns false when nothing more may be sent.
func (r *jobReporter) post(what string, send func(context.Context) error) bool {
	wait := r.t.backoffMin
	for {
		err := send(r.ctx)
		if err == nil {
			return true
		}
		if r.ctx.Err() != nil {
			return false
		}
		var se interface{ StatusCode() int }
		status := 0
		if errors.As(err, &se) {
			status = se.StatusCode()
		}
		switch status {
		case http.StatusUnauthorized:
			r.jobGone()
			return false
		case 0, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusRequestTimeout, http.StatusTooManyRequests:
		default:
			if status < 500 {
				r.warn(fmt.Sprintf("the server refused %s, which were dropped: %v", what, err))
				return true
			}
		}
		select {
		case <-time.After(time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64()))):
		case <-r.ctx.Done():
			return false
		}
		wait = min(wait*2, r.t.backoffMax)
	}
}

// jobGone marks the job gone after a 401 and calls kill once: nothing more is sent.
func (r *jobReporter) jobGone() {
	r.gone.Store(true)
	r.killOnce.Do(r.kill)
}

// pendingRecords is the number of step records still queued to post.
func (r *jobReporter) pendingRecords() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.records)
}

// sendRecords posts the queued records until none is left. A record replaced while its post was
// in flight stays queued and goes in the next round.
func (r *jobReporter) sendRecords() bool {
	for {
		r.mu.Lock()
		pending := slices.SortedFunc(maps.Values(r.records), func(a, b pendingRecord) int { return cmp.Compare(a.rec.Seq, b.rec.Seq) })
		r.mu.Unlock()
		if len(pending) == 0 {
			return true
		}
		recs := make([]protocol.TimelineRecord, len(pending))
		for i, p := range pending {
			recs[i] = p.rec
		}
		for _, part := range splitReport(recs, protocol.MaxRecords) {
			if !r.post(fmt.Sprintf("%d step records", len(part)), func(ctx context.Context) error {
				return r.c.Timeline(ctx, r.id, r.token, part)
			}) {
				return false
			}
		}
		r.mu.Lock()
		for _, p := range pending {
			if r.records[p.rec.Seq].ver == p.ver {
				delete(r.records, p.rec.Seq)
			}
		}
		r.mu.Unlock()
	}
}

// sendVariables posts the queued secret variables until none is left.
func (r *jobReporter) sendVariables() bool {
	for {
		r.mu.Lock()
		vars := slices.Clone(r.vars)
		r.mu.Unlock()
		if len(vars) == 0 {
			return true
		}
		for _, part := range splitReport(vars, protocol.MaxVariables) {
			if !r.post(fmt.Sprintf("%d secret variables", len(part)), func(ctx context.Context) error {
				return r.c.Variables(ctx, r.id, r.token, part)
			}) {
				return false
			}
		}
		r.mu.Lock()
		r.vars = r.vars[len(vars):]
		r.mu.Unlock()
	}
}

// splitReport cuts items into posts of at most maxItems whose JSON array stays under
// reportBodyMax. One item larger than that goes alone, and the server refuses it.
func splitReport[T any](items []T, maxItems int) [][]T {
	var parts [][]T
	start, size := 0, 2
	for i, it := range items {
		n := reportEncodedLen(it) + 1
		if i > start && (i-start == maxItems || size+n > reportBodyMax) {
			parts = append(parts, items[start:i])
			start, size = i, 2
		}
		size += n
	}
	if start < len(items) {
		parts = append(parts, items[start:])
	}
	return parts
}

// reportEncodedLen is the length of v encoded as the client sends it, HTML escaping off.
func reportEncodedLen(v any) int {
	var n reportByteCount
	enc := json.NewEncoder(&n)
	enc.SetEscapeHTML(false)
	enc.Encode(v) //nolint:errcheck // report values always encode
	return int(n)
}

type reportByteCount int

func (c *reportByteCount) Write(p []byte) (int, error) {
	*c += reportByteCount(len(p))
	return len(p), nil
}

// reportCutRunes cuts s to at most n characters.
func reportCutRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
