// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"strconv"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Sighting is one report of the state of a branch, tag or pull request: a webhook delivery's
// change, or a reading of the host by a poll or a check (KTD9).
type Sighting struct {
	Change
	// Since is zero for a webhook delivery. For a reading it is the database time (store.Now)
	// taken before the host was asked: the reading is dropped when the ref's row was updated after
	// it, so a webhook that landed meanwhile wins and a reading never moves a ref backwards.
	Since time.Time
	// Check marks a check's reading: dropped and different from the stored state, it queues
	// another check, so the stored state ends at the host's head.
	Check bool
	// Baseline stores the state without queuing an event: the first poll of a repository's
	// branches and tags, or the first full read of its pull requests (R19).
	Baseline bool
}

// Outcome is what Record did with a sighting.
type Outcome int

const (
	// Duplicate: the stored state already equals the sighting.
	Duplicate Outcome = iota
	// Recorded: the sighting is the stored state now, and a ref event is queued unless it is a
	// baseline.
	Recorded
	// Stale: a reading older than the stored state, dropped.
	Stale
	// Ambiguous: a webhook change that may be late, a force push or a recreate. A check event is
	// queued and nothing else changes.
	Ambiguous
)

// RefEvent is the payload of a ref event: a change Record stored in repo_refs.
type RefEvent struct {
	// Change is the new state. On a branch or tag, Before is the commit the ref held before: the
	// push's before for a webhook, the stored SHA for a reading; "" when the ref was new.
	Change Change
	// Old is the state stored before the change; Old.UpdatedAt is nil when there was none.
	Old store.Ref
}

// Record applies sighting s of repository repo in tx (KTD9, docs/git-hosts.md section 4). It locks
// the ref's repo_refs row, inserting it without a state when absent, then:
//   - drops a reading taken before the row was last updated (Stale); a check's reading that
//     differs from the stored state queues another check;
//   - ignores a state equal to the stored one (Duplicate);
//   - queues a check event, whose payload is s.Change, for a webhook change of a known ref that
//     may be late (Ambiguous): a branch or tag whose before is not the stored SHA, or a pull
//     request head that moves from a stored open head other than its before;
//   - otherwise stores the state and queues a ref event (Recorded). A new pull request head drops
//     the undelivered pull request status rows of the older commits.
func Record(ctx context.Context, tx pgx.Tx, repo int64, s Sighting) (Outcome, error) {
	next := store.Ref{RepositoryID: repo, Kind: s.Kind, Name: s.Ref, SHA: s.After, Deleted: s.Deleted}
	if s.Kind == ChangePull {
		next = store.Ref{RepositoryID: repo, Kind: s.Kind, Name: strconv.Itoa(s.Pull.Number), SHA: s.Pull.Head,
			Deleted: s.Closed, Draft: s.Pull.Draft, Target: s.Pull.Target}
	}
	old, err := store.LockRef(ctx, tx, repo, next.Kind, next.Name)
	if err != nil {
		return 0, err
	}
	known := old.UpdatedAt != nil
	same := known && old.SHA == next.SHA && old.Deleted == next.Deleted && old.Draft == next.Draft && old.Target == next.Target
	reading := !s.Since.IsZero()
	switch {
	case reading && known && old.UpdatedAt.After(s.Since):
		if s.Check && !same {
			return Stale, queueCheck(ctx, tx, repo, s.Change)
		}
		return Stale, nil
	case same:
		return Duplicate, nil
	case !reading && known && !inOrder(old, s.Change):
		return Ambiguous, queueCheck(ctx, tx, repo, s.Change)
	}
	if err := store.SetRef(ctx, tx, next); err != nil {
		return Recorded, err
	}
	if s.Kind == ChangePull && next.SHA != old.SHA {
		// A late status of an older head never lands on the pull request (docs/git-hosts.md
		// section 5.4 rule 4); the old commit's status is not recomputed.
		if _, err := store.DropDuePullStatuses(ctx, tx, repo, s.Pull.Number, next.SHA); err != nil {
			return Recorded, err
		}
	}
	if s.Baseline {
		return Recorded, nil
	}
	ev := RefEvent{Change: s.Change, Old: old}
	if reading {
		ev.Change.Before = ""
		if known && !old.Deleted && s.Kind != ChangePull {
			ev.Change.Before = old.SHA
		}
	}
	_, err = store.QueueEvent(ctx, tx, store.NewEvent{Kind: "ref", RepositoryID: repo, Payload: ev})
	return Recorded, err
}

// inOrder reports whether webhook change c follows the stored state old of a known ref. A deleted
// branch or tag stores no SHA, so a recreate with no before follows it.
func inOrder(old store.Ref, c Change) bool {
	if c.Kind != ChangePull {
		return c.Before == old.SHA
	}
	return c.Pull.Head == old.SHA || old.Deleted || c.Before == old.SHA
}

func queueCheck(ctx context.Context, tx pgx.Tx, repo int64, c Change) error {
	_, err := store.QueueEvent(ctx, tx, store.NewEvent{Kind: "check", RepositoryID: repo, Payload: c})
	return err
}

// Check resolves a check event of repository repo whose payload is c: it reads what the host holds
// now for c's branch, tag or pull request head through m, the repository's mirror, and records
// that reading in its own transaction. A pull request keeps c's draft flag, target and open state
// with the host's head; when the host no longer has the head ref, nothing is recorded (Stale).
func Check(ctx context.Context, pool *pgxpool.Pool, m *Mirror, repo int64, c Change) (Outcome, error) {
	since, err := store.Now(ctx, pool)
	if err != nil {
		return 0, err
	}
	ref := c.Ref
	if c.Kind == ChangePull {
		ref = PullHeadRef(m.remote.Kind, c.Pull.Number, c.Pull.Source)
	}
	refs, err := m.LsRemote(ctx, ref)
	if err != nil {
		return 0, err
	}
	r := Sighting{Change: c, Since: since, Check: true}
	if c.Kind == ChangePull {
		if refs[ref] == "" {
			// shortcut: a pull request whose head ref the host deleted keeps its stored state until a
			// poll misses it from the list, record the delivery as closed if hosts are seen deleting
			// head refs of pull requests that are still open (TD-44).
			return Stale, nil
		}
		r.Pull.Head = refs[ref]
	} else {
		r.After, r.Deleted = refs[ref], refs[ref] == ""
	}
	var o Outcome
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		o, err = Record(ctx, tx, repo, r)
		return err
	})
	return o, err
}
