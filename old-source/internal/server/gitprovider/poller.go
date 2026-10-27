// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PollerOptions are the poller's settings. The zero values take the defaults in brackets.
type PollerOptions struct {
	// Workers is how many polls run at once on this replica, CI_GIT_POLL_WORKERS [4].
	Workers int
	// Wake is called after a poll queued an event, to wake this replica's queue workers; nil:
	// none.
	Wake func()
	// Lease is how long a claimed repository stays with this replica [2 min].
	Lease time.Duration
	// Deadline bounds each poll, inside the lease [90 s].
	Deadline time.Duration
	// Idle is the wait before a poller looks for a due repository again [1 s].
	Idle time.Duration
}

// Poller polls the repositories of poll and both connections (docs/git-hosts.md section 3).
type Poller struct {
	db     *pgxpool.Pool
	ms     *Mirrors
	sealer *secrets.Sealer
	hc     *http.Client
	log    *slog.Logger
	o      PollerOptions
	rand   func() float64 // in [0, 1), for the jitter
}

// NewPoller returns a poller over db. hc makes the pull request list calls and ms runs ls-remote.
func NewPoller(db *pgxpool.Pool, ms *Mirrors, s *secrets.Sealer, hc *http.Client, log *slog.Logger, o PollerOptions) *Poller {
	if o.Workers == 0 {
		o.Workers = 4
	}
	if o.Lease == 0 {
		o.Lease = 2 * time.Minute
	}
	if o.Deadline == 0 {
		o.Deadline = 90 * time.Second
	}
	if o.Idle == 0 {
		o.Idle = time.Second
	}
	if o.Wake == nil {
		o.Wake = func() {}
	}
	return &Poller{db: db, ms: ms, sealer: s, hc: hc, log: log, o: o, rand: rand.Float64}
}

// Run polls due repositories with o.Workers loops until ctx ends. A loop that finds none due
// looks again after o.Idle.
func (p *Poller) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range p.o.Workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				polled, err := p.once(ctx)
				if err != nil && ctx.Err() == nil {
					p.log.Error("poll", "err", err)
				}
				if polled && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(p.o.Idle):
				}
			}
		})
	}
	wg.Wait()
}

// once claims one due repository and polls it. It reports whether one was due.
func (p *Poller) once(ctx context.Context) (bool, error) {
	job, err := store.ClaimPoll(ctx, p.db, p.o.Lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res, queued := p.poll(ctx, job)
	if queued {
		p.o.Wake()
	}
	if res.Error != "" {
		p.log.Warn("poll failed", "repository", job.Repository.Path, "id", job.Repository.ID, "err", res.Error)
	}
	if err := store.FinishPoll(ctx, p.db, job.Repository.ID, res); err != nil && !errors.Is(err, store.ErrNotFound) {
		return true, err
	}
	return true, nil
}

// poll reads the host's branches, tags and open pull requests of a claimed repository under the
// deadline and records each difference (docs/git-hosts.md section 3.2), or the baseline on the
// first poll. It returns the poll's result and whether it queued an event.
func (p *Poller) poll(ctx context.Context, job store.PollJob) (res store.PollResult, queued bool) {
	ctx, cancel := context.WithTimeout(ctx, p.o.Deadline)
	defer cancel()
	res = store.PollResult{Result: "unchanged", Next: time.Minute, ETag: job.ETag}
	fail := func(err error) (store.PollResult, bool) {
		// A new ETag is kept only once its list was recorded, or the next 304 would skip it.
		res.Result, res.Error, res.ETag = "error", err.Error(), job.ETag
		return res, queued
	}
	repo := job.Repository
	c, err := store.ConnectionByID(ctx, p.db, repo.ConnectionID)
	if err != nil {
		return fail(err)
	}
	res.Next = time.Duration(float64(c.PollIntervalSeconds) * (0.9 + 0.2*p.rand()) * float64(time.Second))
	a, err := OpenAuth(p.sealer, c)
	if err != nil {
		return fail(err)
	}
	remote, err := NewRemote(c.Kind, c.URL, repo.Path, a)
	if err != nil {
		return fail(err)
	}
	since, err := store.Now(ctx, p.db)
	if err != nil {
		return fail(err)
	}
	refs, err := p.ms.Mirror(repo.ID, remote).LsRemote(ctx, "")
	if err != nil {
		return fail(err)
	}

	var list PullList
	var listErr error
	var limited *RateLimitError
	listed := false
	if c.Kind != GenericGit {
		etag := job.ETag
		if !job.PullsBaselined {
			etag = ""
		}
		list, listErr = ListPulls(ctx, p.hc, c.Kind, c.URL, repo.Path, a, etag)
		until := list.RetryAt
		if errors.As(listErr, &limited) {
			until = limited.Until
		}
		if wait := time.Until(until); wait > 0 {
			if err := store.RateLimitConnection(ctx, p.db, c.ID, wait); err != nil {
				return fail(err)
			}
			res.Next = max(res.Next, wait)
		}
		if listErr == nil {
			res.ETag, listed = list.ETag, !list.NotModified
		}
	}

	stored, err := store.ListRefs(ctx, p.db, repo.ID)
	if err != nil {
		return fail(err)
	}
	for _, ch := range readings(stored, refs, list.Pulls, listed) {
		s := Sighting{Change: ch, Since: since, Baseline: !job.Baselined}
		if ch.Kind == ChangePull {
			s.Baseline = !job.PullsBaselined
		}
		var o Outcome
		err := store.InTx(ctx, p.db, func(tx pgx.Tx) (err error) {
			o, err = Record(ctx, tx, repo.ID, s)
			return err
		})
		if err != nil {
			return fail(err)
		}
		queued = queued || o == Recorded && !s.Baseline
	}
	// Branches and tags are baselined even when the list failed; pull requests only by a full list.
	res.Baselined, res.PullsBaselined = !job.Baselined, !job.PullsBaselined && listErr == nil
	switch {
	case limited != nil:
		res.Result, res.Error = "rate_limited", listErr.Error()
	case listErr != nil:
		res.Result, res.Error = "error", listErr.Error()
	case queued:
		res.Result = "changed"
	case res.Baselined || res.PullsBaselined:
		res.Result = "baseline"
	}
	return res, queued
}

// readings returns what a poll saw that differs from the stored state: each listed branch and
// tag whose SHA is not stored, and each stored one the host no longer lists, as deleted. When
// listed, the pull request list was read in full and changed: each open pull request whose head,
// draft flag or target is not stored, and each stored open one missing from it, as closed.
func readings(stored []store.Ref, refs map[string]string, pulls []PullRequest, listed bool) []Change {
	type key struct{ kind, name string }
	open := map[key]store.Ref{}
	for _, r := range stored {
		if r.UpdatedAt != nil && !r.Deleted {
			open[key{r.Kind, r.Name}] = r
		}
	}
	var out []Change
	for name, sha := range refs {
		kind, ok := refKind(name)
		if !ok {
			continue
		}
		k := key{kind, name}
		if r, ok := open[k]; !ok || r.SHA != sha {
			out = append(out, Change{Kind: kind, Ref: name, After: sha})
		}
		delete(open, k)
	}
	if listed {
		for _, pr := range pulls {
			k := key{ChangePull, strconv.Itoa(pr.Number)}
			if r, ok := open[k]; !ok || r.SHA != pr.Head || r.Draft != pr.Draft || r.Target != pr.Target {
				out = append(out, Change{Kind: ChangePull, Pull: pr})
			}
			delete(open, k)
		}
	}
	for k, r := range open {
		if k.kind != ChangePull {
			out = append(out, Change{Kind: k.kind, Ref: k.name, Deleted: true})
		} else if listed {
			n, _ := strconv.Atoi(k.name)
			out = append(out, Change{Kind: ChangePull, Closed: true,
				Pull: PullRequest{Number: n, Head: r.SHA, Target: r.Target, Draft: r.Draft}})
		}
	}
	return out
}
