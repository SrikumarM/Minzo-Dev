// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// shortcut: only a per-replica stream cap (1,000, a constant) and no per-user cap, add a per-user
// cap and a setting when a user can exhaust a replica's streams (TD-87).
const streamCap = 1000

// The stream's poll interval, keepalive, lifetime and write deadline (ADR 0021); tests shorten them.
var streamTick, streamKeepalive, streamLife, streamWrite = time.Second, 15 * time.Second, 5 * time.Minute, 10 * time.Second

// openStreams counts this replica's open log streams.
var openStreams atomic.Int32

var errStreamsFull = &apiError{status: http.StatusServiceUnavailable, code: "unavailable",
	msg: "this server has too many open log streams; retry in 5 s"}

// streamLogs streams dispatch id's log as Server-Sent Events after the route's gates (R41, ADR
// 0021): every line after Last-Event-ID, or else ?after=, as a log event with id <stepSeq>:<lineNo>,
// each changed step record as a step event, and end once the dispatch is final. Once the first
// byte is written, an error ends the stream instead of writing a JSON body.
func (s *Server) streamLogs(c *call, id int64) error {
	v := c.r.Header.Get("Last-Event-ID")
	if v == "" {
		v = c.r.URL.Query().Get("after")
	}
	var after logCursor
	if v != "" {
		st, ln, _ := strings.Cut(v, ":")
		var err1, err2 error
		after.S, err1 = strconv.Atoi(st)
		after.L, err2 = strconv.Atoi(ln)
		if err1 != nil || err2 != nil || after.S < 0 || after.L < 1 {
			return badRequest("Last-Event-ID and after must be <stepSeq>:<lineNo>")
		}
	}
	if openStreams.Add(1) > streamCap {
		openStreams.Add(-1)
		return errStreamsFull
	}
	defer openStreams.Add(-1)

	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	c.w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(c.w)
	var buf bytes.Buffer
	buf.WriteString("retry: 2000\n\n")
	quiet := time.Now()
	flush := func() bool {
		if buf.Len() == 0 {
			return true
		}
		err := rc.SetWriteDeadline(time.Now().Add(streamWrite))
		if err == nil {
			_, err = c.w.Write(buf.Bytes())
		}
		if err == nil {
			err = rc.Flush()
		}
		if err == nil { // over HTTP/2 an armed deadline resets the stream even while it is quiet
			err = rc.SetWriteDeadline(time.Time{})
		}
		buf.Reset()
		quiet = time.Now()
		return err == nil
	}
	failed := func(err error) {
		if c.ctx().Err() == nil {
			s.log.Error("log stream", "dispatch", id, "err", err)
		}
	}
	if !flush() {
		return nil
	}
	life := time.NewTimer(streamLife)
	defer life.Stop()
	// shortcut: each open stream polls the database once a second, move to a per-replica fan-out
	// or a shared per-dispatch poll when open streams are a visible share of database load, many
	// people watch one dispatch, or delivery must be under a second (TD-86).
	tick := time.NewTicker(streamTick)
	defer tick.Stop()
	sent := map[int]protocol.TimelineRecord{}
	for {
		// The state is read before the lines, so end follows every stored line.
		final, result, steps, err := store.DispatchStream(c.ctx(), s.pool, id)
		if err != nil {
			failed(err)
			return nil
		}
		for {
			lines, err := store.LogPage(c.ctx(), s.pool, id, after.S, after.L, 200)
			if err != nil {
				failed(err)
				return nil
			}
			for _, l := range lines {
				data, _ := json.Marshal(toLogLine(l))
				fmt.Fprintf(&buf, "event: log\nid: %d:%d\ndata: %s\n\n", l.StepSeq, l.LineNo, data)
				after = logCursor{S: l.StepSeq, L: l.LineNo}
			}
			if !flush() {
				return nil
			}
			if len(lines) < 200 {
				break
			}
		}
		for _, st := range steps {
			if old, ok := sent[st.Seq]; !ok || old.Name != st.Name || old.Status != st.Status || old.Result != st.Result {
				data, _ := json.Marshal(st)
				fmt.Fprintf(&buf, "event: step\ndata: %s\n\n", data)
				sent[st.Seq] = st
			}
		}
		if final {
			data, _ := json.Marshal(struct {
				Status string `json:"status"`
				Result string `json:"result"`
			}{"completed", result})
			fmt.Fprintf(&buf, "event: end\ndata: %s\n\n", data)
			flush()
			return nil
		}
		if buf.Len() == 0 && time.Since(quiet) >= streamKeepalive {
			buf.WriteString(": keepalive\n\n")
		}
		if !flush() {
			return nil
		}
		select {
		case <-c.ctx().Done():
			return nil
		case <-s.opts.PollStop.Done():
			return nil
		case <-life.C:
			return nil
		case <-tick.C:
		}
	}
}
