// SPDX-License-Identifier: Apache-2.0

package cronrunner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/server/store"
)

// Rules is the part of a pipeline's stored rules (store.Rules.Rules) that the runner reads: the
// schedules of the pipeline file on the default branch, in file order. The trigger worker stores
// them under this field, so a schedule's position in its pipeline is its index here.
type Rules struct {
	Schedules []schema.Schedule
}

// Event is the payload of a schedule event: Schedule, as the rules held it, fired in Minute.
type Event struct {
	Key      string    // Key of the schedule, for schedule_state
	Minute   time.Time // UTC
	Schedule schema.Schedule
}

// Key identifies schedule s at position pos of its pipeline, in dedup keys and schedule_state. It
// hashes the cron, the branches, the display name and the position (KTD15), so changing always or
// batch keeps the schedule's state.
func Key(s schema.Schedule, pos int) string {
	b, _ := json.Marshal([]any{s.Cron, s.Branches.Include, s.Branches.Exclude, s.DisplayName, pos})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// Options are the runner's timers. The zero durations take the defaults in brackets.
type Options struct {
	// Tick is the time between passes [15 s].
	Tick time.Duration
}

// Runner queues schedule firings on the leader. A Runner is one leadership term: start a new one
// in each term. It is not safe for concurrent use.
type Runner struct {
	db   store.DB
	log  *slog.Logger
	o    Options
	now  func(context.Context) (time.Time, error) // the database clock
	last time.Time                                // the last minute queued in this term; zero before the first
}

// New returns a runner over db.
func New(db store.DB, log *slog.Logger, o Options) *Runner {
	if o.Tick == 0 {
		o.Tick = 15 * time.Second
	}
	return &Runner{db: db, log: log, o: o, now: func(ctx context.Context) (time.Time, error) { return store.Now(ctx, db) }}
}

// Run passes every tick until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(r.o.Tick)
	defer t.Stop()
	for {
		if err := r.Pass(ctx); err != nil && ctx.Err() == nil {
			r.log.Error("cron pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass queues a schedule event for each schedule matching a minute since the last pass, or only
// the current minute on the first pass of the term, so minutes without a leader are not replayed
// (R26). The minute is read from the database clock and keys each event, so another runner that
// evaluates the same minute queues nothing twice, and a failed pass is completed by the next.
func (r *Runner) Pass(ctx context.Context) error {
	now, err := r.now(ctx)
	if err != nil {
		return err
	}
	to := now.UTC().Truncate(time.Minute)
	from := to
	if !r.last.IsZero() {
		from = r.last.Add(time.Minute)
	}
	if from.After(to) {
		return nil
	}
	all, err := store.ListRules(ctx, r.db)
	if err != nil {
		return err
	}
	n := 0
	for _, pr := range all {
		var rules Rules
		if err := json.Unmarshal(pr.Rules, &rules); err != nil {
			r.log.Error("unreadable schedules", "pipeline", pr.PipelineID, "err", err)
			continue
		}
		for i, s := range rules.Schedules {
			spec, err := Parse(s.Cron)
			if err != nil {
				continue // the refresh reported it as a diagnostic on this schedule only (KTD15)
			}
			key := Key(s, i)
			for m := from; !m.After(to); m = m.Add(time.Minute) {
				if !spec.Matches(m) {
					continue
				}
				_, err := store.QueueEvent(ctx, r.db, store.NewEvent{Kind: "schedule", PipelineID: pr.PipelineID,
					Payload:  Event{Key: key, Minute: m, Schedule: s},
					DedupKey: fmt.Sprintf("schedule:%d:%s:%s", pr.PipelineID, key, m.Format(time.RFC3339))})
				if errors.Is(err, store.ErrConflict) {
					continue // queued by an earlier pass or another leader
				}
				if err != nil {
					return err
				}
				n++
			}
		}
	}
	if n > 0 {
		r.log.Info("schedules queued", "count", n)
	}
	r.last = to
	return nil
}
