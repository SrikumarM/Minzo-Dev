// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// logBatchLines is the most lines one log post carries (R27).
const logBatchLines = 200

// logCapMarker replaces the dispatch's last storable line, so a reader sees why the log ends (R43).
var logCapMarker = fmt.Sprintf("[the log ends here: this job reached its limit of %s log lines]", groupDigits(protocol.MaxDispatchLines))

// groupDigits writes n >= 0 with a comma between groups of three digits, as 1,000,000.
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// spoolEntry is one line of the spool file: a masked log line with its step and line number.
type spoolEntry struct {
	Step int       `json:"step"`
	Line int       `json:"line"`
	TS   time.Time `json:"ts"`
	Text string    `json:"text"`
}

// line spools one masked log line of step seq. Line numbers count from 1 in each step. The
// dispatch's line protocol.MaxDispatchLines is the cap marker, and later lines are dropped.
func (r *jobReporter) line(seq int, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.spoolErr || r.written >= protocol.MaxDispatchLines {
		return
	}
	if r.written == protocol.MaxDispatchLines-1 {
		text = logCapMarker
		r.warnLocked(fmt.Sprintf("the job reached its limit of %d log lines; later lines were not uploaded", protocol.MaxDispatchLines))
	}
	e := spoolEntry{Step: seq, Line: r.stepLines[seq] + 1, TS: time.Now().UTC(), Text: text}
	if err := r.enc.Encode(e); err != nil {
		r.spoolErr = true
		r.warnLocked(fmt.Sprintf("the log spool could not be written, so later lines were not uploaded: %v", err))
		return
	}
	r.stepLines[seq] = e.Line
	r.written++
	r.poke()
}

func (r *jobReporter) refusedStd() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.noStd
}

// endStep sends step seq's last batch without waiting for the batch timer.
func (r *jobReporter) endStep(seq int) {
	r.mu.Lock()
	r.stepDone = max(r.stepDone, seq)
	r.mu.Unlock()
	r.poke()
}

// readEntry returns the next whole spool line and its length. A line still being written is
// kept until its end arrives.
func (r *jobReporter) readEntry() (spoolEntry, int, bool) {
	for {
		if i := bytes.IndexByte(r.partial, '\n'); i >= 0 {
			line := r.partial[:i+1]
			var e spoolEntry
			err := json.Unmarshal(line, &e)
			r.partial = r.partial[i+1:]
			if err != nil {
				r.warn(fmt.Sprintf("a log spool line could not be read: %v", err))
				continue
			}
			return e, len(line), true
		}
		if r.readBuf == nil {
			r.readBuf = make([]byte, 32<<10)
		}
		n, err := r.in.Read(r.readBuf)
		r.partial = append(r.partial, r.readBuf[:n]...)
		if n == 0 || err != nil && err != io.EOF {
			return spoolEntry{}, 0, false
		}
	}
}

// run is the reporter's goroutine. It posts queued records and variables, then tails the spool
// and posts one step's lines at a time: a batch closes at logBatchLines lines, before it would
// pass reportBodyMax, at batchWait after its first line, when its step ends, and at flush.
func (r *jobReporter) run() {
	defer close(r.done)
	var b protocol.LogBatch
	var size int
	var first time.Time
	send := func() bool {
		if !r.post(fmt.Sprintf("%d log lines of step %d", len(b.Lines), b.StepSeq), r.isStd(b.StepSeq), func(ctx context.Context) error {
			return r.c.Logs(ctx, r.id, r.token, b)
		}) {
			return false
		}
		r.consumed.Add(int64(len(b.Lines)))
		b.Lines = b.Lines[:0]
		return true
	}
	for {
		r.mu.Lock()
		closing := r.closed
		r.mu.Unlock()
		if !r.sendRecords() || !r.sendVariables() {
			return
		}
		for {
			e, n, ok := r.readEntry()
			if !ok {
				break
			}
			if r.isStd(e.Step) && r.refusedStd() {
				r.consumed.Add(1)
				continue
			}
			if len(b.Lines) > 0 && (e.Step != b.StepSeq || e.Line != b.FromLine+len(b.Lines) || size+n > reportBodyMax) {
				if !send() {
					return
				}
			}
			if len(b.Lines) == 0 {
				b.StepSeq, b.FromLine, size, first = e.Step, e.Line, 0, e.TS
			}
			b.Lines = append(b.Lines, protocol.LogLine{TS: e.TS, Text: e.Text})
			size += n
			if len(b.Lines) == logBatchLines && !send() {
				return
			}
		}
		var due <-chan time.Time
		if len(b.Lines) > 0 {
			r.mu.Lock()
			ended := b.StepSeq <= r.stepDone
			r.mu.Unlock()
			wait := time.Until(first.Add(r.t.batchWait))
			if closing || ended || wait <= 0 {
				if !send() {
					return
				}
				continue
			}
			due = time.After(wait)
		} else if closing {
			return
		}
		select {
		case <-r.wake:
		case <-due:
		case <-r.ctx.Done():
			return
		}
	}
}
