// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestSpoolPath(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	if want := filepath.Join("_spool", "7.jsonl"); !strings.HasSuffix(r.spoolPath, want) {
		t.Fatalf("spool %s", r.spoolPath)
	}
	r.line(1, "a")
	flushed(t, r)
	if _, err := os.Stat(r.spoolPath); !os.IsNotExist(err) {
		t.Fatalf("the spool is left after flush: %v", err)
	}
}

func TestSpoolPartialLine(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	write := func(s string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if _, err := r.out.WriteString(s); err != nil {
			t.Fatal(err)
		}
		r.poke()
	}
	write(`{"step":1,"line":1,"ts":"2026-10-22T00:00:00Z","text":"ha`)
	time.Sleep(100 * time.Millisecond)
	if n := f.count("logs"); n != 0 {
		t.Fatalf("%d posts of a partial line", n)
	}
	write("lf\"}\n")
	r.endStep(1)
	eventually(t, "the completed line", func() bool { return f.count("logs") == 1 })
	if got := f.stepLines(t, 1); len(got) != 1 || got[0] != "half" {
		t.Fatalf("lines %q", got)
	}
}

func TestSpoolBatchLimits(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	for range 450 {
		r.line(1, "x")
	}
	r.line(2, "y")
	r.endStep(2)
	flushed(t, r)
	for _, p := range f.posts {
		if len(p.Lines) > logBatchLines || p.StepSeq == 2 && p.FromLine != 1 {
			t.Fatalf("post %d lines of step %d from %d", len(p.Lines), p.StepSeq, p.FromLine)
		}
	}
	if len(f.stepLines(t, 1)) != 450 || len(f.stepLines(t, 2)) != 1 {
		t.Fatal("lines missing")
	}
}

func TestSpoolLineCap(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	r.mu.Lock()
	r.written = protocol.MaxDispatchLines - 2
	r.stepLines[1] = protocol.MaxDispatchLines - 2
	r.consumed.Store(int64(r.written))
	r.mu.Unlock()
	for _, s := range []string{"last", "cut", "gone"} {
		r.line(1, s)
	}
	r.endStep(1)
	flushed(t, r)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.lines) != 2 || f.lines[[2]int{1, protocol.MaxDispatchLines - 1}] != "last" ||
		f.lines[[2]int{1, protocol.MaxDispatchLines}] != "[the log ends here: this job reached its limit of 1,000,000 log lines]" {
		t.Fatalf("lines %v", f.lines)
	}
	if w := r.warnings(); len(w) != 1 || !strings.Contains(w[0].Message, "limit") {
		t.Fatalf("warnings %v", w)
	}
}
