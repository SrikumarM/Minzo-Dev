// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/httptask"
	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// httpWorkers is the size of the leader's pool of HttpRequest@1 workers, and of its queue.
const httpWorkers = 16

// httpCap is the longest a pool: server HttpRequest@1 attempt holds a worker, whatever its
// timeoutSeconds (R23).
const httpCap = 300 * time.Second

// httpCall is one attempt of a pool: server HttpRequest@1 step, collected by a reconcile and
// handed to the worker pool once that reconcile commits (R20, KTD10).
type httpCall struct {
	httpKey
	run        int64
	project    string
	connection string            // the generic connection that gives the base URL and the auth
	inputs     map[string]string // expanded inside the reconcile transaction
	timeout    time.Duration     // the smallest of timeoutSeconds, httpCap and the job's remaining time
}

// httpKey names one attempt: run_server_results' key.
type httpKey struct {
	runJob        int64
	step, attempt int
}

// sendHTTP hands calls to the worker pool and marks each in flight for this leader term. A call
// the full queue cannot take is dropped and flagged: its step sends it again on the reconcile a
// worker's completion asks for (KTD10).
func (s *Scheduler) sendHTTP(calls []httpCall) {
	for _, c := range calls {
		s.mu.Lock()
		select {
		case s.httpq <- c:
			s.inflight[c.httpKey] = true
			delete(s.dropped, c.httpKey)
		default:
			s.dropped[c.httpKey] = c.run
			s.log.Warn("the HttpRequest queue is full, so a request waits to be sent again", "run", c.run, "job", c.runJob)
		}
		s.mu.Unlock()
	}
}

// inFlight reports whether attempt k is handed to this term's worker pool and not yet done.
func (s *Scheduler) inFlight(k httpKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight[k]
}

// takeDropped reports whether the full queue dropped attempt k, and clears its flag.
func (s *Scheduler) takeDropped(k httpKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.dropped[k]
	delete(s.dropped, k)
	return ok
}

// httpWorker sends the calls of the queue until ctx ends.
func (s *Scheduler) httpWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-s.httpq:
			s.doHTTP(ctx, c)
		}
	}
}

// doHTTP sends c, stores its result and wakes its run. It never writes job state: the next
// reconcile reads the result (KTD10). Once done it wakes the runs of the dropped attempts, since
// the queue now has room.
func (s *Scheduler) doHTTP(ctx context.Context, c httpCall) {
	defer func() {
		s.mu.Lock()
		delete(s.inflight, c.httpKey)
		runs := slices.Collect(maps.Values(s.dropped))
		s.mu.Unlock()
		for _, run := range runs {
			s.notify(run, false)
		}
	}()
	r := s.callHTTP(ctx, c)
	// PostgreSQL text holds neither NUL nor invalid UTF-8, which a cut body excerpt may have.
	r.Message = strings.ToValidUTF8(strings.ReplaceAll(r.Message, "\x00", ""), "�")
	if err := store.AddServerResult(ctx, s.db, c.runJob, c.step, c.attempt, r); err != nil {
		if ctx.Err() == nil {
			s.log.Error("store an HttpRequest result", "run", c.run, "job", c.runJob, "err", err)
		}
		return
	}
	s.notify(c.run, false)
}

// callHTTP reads and opens c's generic connection, sends the request with its auth and returns
// the result, the excerpt and any error text masked with the connection's secrets (R19, R21).
func (s *Scheduler) callHTTP(ctx context.Context, c httpCall) store.ServerResult {
	fail := func(msg string) store.ServerResult { return store.ServerResult{Message: msg} }
	conn, err := store.ConnectionByName(ctx, s.db, c.project, c.connection)
	switch {
	case errors.Is(err, store.ErrNotFound) || err == nil && conn.Kind != "generic":
		return fail(fmt.Sprintf("connection '%s': no generic connection of that name exists in the project", c.connection))
	case err != nil:
		return fail(fmt.Sprintf("connection '%s' cannot be read: %v", c.connection, err))
	}
	a, err := gitprovider.OpenAuth(s.o.Sealer, conn)
	if err != nil {
		return fail(fmt.Sprintf("connection '%s': its auth cannot be read with this server's master key", c.connection))
	}
	m := mask.New(protocol.ConnectionAuth(a).Secrets()...)
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	r, err := httptask.Do(ctx, c.inputs, &httptask.Connection{URL: conn.URL, Token: a.Token, Username: a.Username, Password: a.Password})
	if err != nil {
		return fail(m.Mask(err.Error()))
	}
	msg := m.Mask(r.Message)
	if x := r.Excerpt(m); x != "" {
		msg += "\n" + x
	}
	return store.ServerResult{Status: r.Status, Passed: r.Passed, Message: msg}
}
