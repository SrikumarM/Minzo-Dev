// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"minzo.dev/minzo/internal/server/rbac"
)

// runEventGap is the least time between two changed events of one stream, so a burst of step
// updates costs the page one re-read, not one per row; tests shorten it.
var runEventGap = time.Second

// runEvents streams run id's changes as Server-Sent Events: a changed event whenever anything the
// run page shows changes (the mz_run_view notification), at most one per runEventGap, plus a
// keepalive comment after 15 s of quiet. The page re-reads the run on each event. The stream ends
// after streamLife, and the browser reconnects with the caller's access judged again; the page
// re-reads on every (re)connect, because changes made while it was away sent nothing.
func (s *Server) runEvents(c *call) error {
	r, err := s.pathRun(c, rbac.RunsView)
	if err != nil {
		return err
	}
	if openStreams.Add(1) > streamCap {
		openStreams.Add(-1)
		return errStreamsFull
	}
	defer openStreams.Add(-1)
	sub := s.opts.RunViews.Subscribe(r.ID) // before the first byte, so no change is missed
	defer sub.Close()

	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	c.w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(c.w)
	write := func(msg string) bool {
		err := rc.SetWriteDeadline(time.Now().Add(streamWrite))
		if err == nil {
			_, err = c.w.Write([]byte(msg))
		}
		if err == nil {
			err = rc.Flush()
		}
		if err == nil { // over HTTP/2 an armed deadline resets the stream even while it is quiet
			err = rc.SetWriteDeadline(time.Time{})
		}
		return err == nil
	}
	if !write("retry: 2000\n\n") {
		return nil
	}
	life := time.NewTimer(streamLife)
	defer life.Stop()
	keepalive := time.NewTicker(streamKeepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-c.ctx().Done():
			return nil
		case <-s.opts.PollStop.Done():
			return nil
		case <-life.C:
			return nil
		case <-keepalive.C:
			if !write(": keepalive\n\n") {
				return nil
			}
		case <-sub.C:
			// Wait out the gap first, so the rows the same burst writes are read in one go.
			select {
			case <-c.ctx().Done():
				return nil
			case <-time.After(runEventGap):
			}
			select { // a wake that came during the gap is part of this event
			case <-sub.C:
			default:
			}
			if !write("event: changed\ndata: {}\n\n") {
				return nil
			}
			keepalive.Reset(streamKeepalive)
		}
	}
}
