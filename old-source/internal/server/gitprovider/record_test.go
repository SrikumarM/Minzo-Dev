// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// recordEnv is a database with one connection of kind and its repository team/app.
type recordEnv struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	sealer *secrets.Sealer
	conn   store.Connection
	repo   int64
}

func newRecordEnv(t *testing.T, kind, connURL string, auth Auth) *recordEnv {
	t.Helper()
	e := &recordEnv{t: t, ctx: context.Background(), pool: storetest.New(t)}
	var err error
	if e.sealer, err = secrets.New(bytes.Repeat([]byte{9}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject(e.ctx, e.pool, "p"); err != nil {
		t.Fatal(err)
	}
	e.conn, err = store.CreateConnection(e.ctx, e.pool, store.Connection{Project: "p", Name: "c", Kind: kind, URL: connURL,
		Auth: SealAuth(e.sealer, auth), TriggerMode: "both", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	e.repo = e.repository("team/app")
	return e
}

func (e *recordEnv) repository(path string) int64 {
	e.t.Helper()
	r, err := store.UpsertRepository(e.ctx, e.pool, e.conn.ID, path)
	if err != nil {
		e.t.Fatal(err)
	}
	return r.ID
}

// record records s in a transaction of its own.
func (e *recordEnv) record(s Sighting) Outcome {
	e.t.Helper()
	var o Outcome
	err := store.InTx(e.ctx, e.pool, func(tx pgx.Tx) (err error) {
		o, err = Record(e.ctx, tx, e.repo, s)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func (e *recordEnv) now() time.Time {
	e.t.Helper()
	t, err := store.Now(e.ctx, e.pool)
	if err != nil {
		e.t.Fatal(err)
	}
	return t
}

func (e *recordEnv) ref(kind, name string) store.Ref {
	e.t.Helper()
	r, err := store.RefByName(e.ctx, e.pool, e.repo, kind, name)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// refEvents returns the payloads of the queued ref events, oldest first.
func (e *recordEnv) refEvents() []RefEvent {
	e.t.Helper()
	var out []RefEvent
	for _, p := range e.payloads("ref") {
		var ev RefEvent
		if err := json.Unmarshal(p, &ev); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

// checks returns the payloads of the queued check events, oldest first.
func (e *recordEnv) checks() []Change {
	e.t.Helper()
	var out []Change
	for _, p := range e.payloads("check") {
		var c Change
		if err := json.Unmarshal(p, &c); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func (e *recordEnv) payloads(kind string) [][]byte {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, "SELECT payload FROM trigger_events WHERE kind = $1 AND repository_id = $2 ORDER BY id",
		kind, e.repo)
	if err != nil {
		e.t.Fatal(err)
	}
	var out [][]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func push(ref, before, after string) Sighting {
	return Sighting{Change: Change{Repository: "team/app", Kind: ChangeBranch, Ref: ref, Before: before, After: after}}
}

func reading(ref, sha string, since time.Time) Sighting {
	return Sighting{Change: Change{Kind: ChangeBranch, Ref: ref, After: sha, Deleted: sha == ""}, Since: since}
}

func pull(n int, before, head string, draft bool) Sighting {
	return Sighting{Change: Change{Repository: "team/app", Kind: ChangePull, Before: before,
		Pull: PullRequest{Number: n, Head: head, Source: "refs/heads/f", Target: "refs/heads/main", Draft: draft}}}
}

const mainRef = "refs/heads/main"

func TestRecordWebhookThenPoll(t *testing.T) {
	e := newRecordEnv(t, GenericGit, "https://git.example", Auth{})
	base := reading(mainRef, shaA, e.now())
	base.Baseline = true
	if o := e.record(base); o != Recorded {
		t.Fatalf("baseline: %v", o)
	}
	if o := e.record(push(mainRef, shaA, shaB)); o != Recorded {
		t.Fatalf("webhook A->B: %v", o)
	}
	if o := e.record(reading(mainRef, shaB, e.now())); o != Duplicate {
		t.Fatalf("poll seeing B: %v", o)
	}
	evs := e.refEvents()
	if len(evs) != 1 || evs[0].Change.After != shaB || evs[0].Change.Before != shaA || evs[0].Old.SHA != shaA {
		t.Fatalf("ref events %+v, want one of A->B", evs)
	}
}

// githubHost serves team/app from a github-kind host and returns a mirror of it.
func githubHost(t *testing.T, e *recordEnv) (*gittest.Repo, *Mirror) {
	t.Helper()
	srv := gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+testToken)))
	repo := srv.Repo(t, "team/app")
	remote, err := NewRemote(GitHub, srv.URL, "team/app", Auth{Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	return repo, (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(e.repo, remote)
}

func TestRecordReverseOrderAsksTheHost(t *testing.T) {
	e := newRecordEnv(t, GitHub, "https://git.example", Auth{Token: testToken})
	repo, m := githubHost(t, e)
	a := repo.Commit("main", "a", map[string]string{"f": "a"})
	b := repo.Commit("main", "b", map[string]string{"f": "b"})
	c := repo.Commit("main", "c", map[string]string{"f": "c"})
	base := reading(mainRef, a, e.now())
	base.Baseline = true
	e.record(base)

	// B->C arrives first: its before is not the stored A.
	if o := e.record(push(mainRef, b, c)); o != Ambiguous {
		t.Fatalf("webhook B->C: %v", o)
	}
	if got := e.ref("branch", mainRef); got.SHA != a {
		t.Fatalf("an ambiguous delivery moved main to %s", got.SHA)
	}
	if o, err := Check(e.ctx, e.pool, m, e.repo, e.checks()[0]); err != nil || o != Recorded {
		t.Fatalf("check of B->C: %v, %v", o, err)
	}
	// A->B arrives late: also ambiguous, and its check sees C again.
	if o := e.record(push(mainRef, a, b)); o != Ambiguous {
		t.Fatalf("webhook A->B: %v", o)
	}
	if o, err := Check(e.ctx, e.pool, m, e.repo, e.checks()[1]); err != nil || o != Duplicate {
		t.Fatalf("check of A->B: %v, %v", o, err)
	}
	evs := e.refEvents()
	if len(evs) != 1 || evs[0].Change.After != c || evs[0].Change.Before != a {
		t.Fatalf("ref events %+v, want one of A->C", evs)
	}
	if got := e.ref("branch", mainRef); got.SHA != c {
		t.Errorf("main at %s, want C", got.SHA)
	}
}

func TestRecordPollStartedBeforeWebhookIsDropped(t *testing.T) {
	e := newRecordEnv(t, GenericGit, "https://git.example", Auth{})
	base := reading(mainRef, shaB, e.now())
	base.Baseline = true
	e.record(base)
	since := e.now() // the poll starts and sees B
	if o := e.record(push(mainRef, shaB, shaC)); o != Recorded {
		t.Fatalf("webhook B->C: %v", o)
	}
	if o := e.record(reading(mainRef, shaB, since)); o != Stale {
		t.Fatalf("poll reading B: %v, want stale", o)
	}
	if got := e.ref("branch", mainRef); got.SHA != shaC {
		t.Errorf("main at %s, want C", got.SHA)
	}
	if evs := e.refEvents(); len(evs) != 1 || evs[0].Change.After != shaC {
		t.Errorf("ref events %+v, want one of C", evs)
	}
}

func TestRecordDroppedCheckQueuesAnother(t *testing.T) {
	e := newRecordEnv(t, GenericGit, "https://git.example", Auth{})
	base := reading(mainRef, shaA, e.now())
	base.Baseline = true
	e.record(base)
	if o := e.record(push(mainRef, shaB, shaC)); o != Ambiguous {
		t.Fatalf("webhook B->C: %v", o)
	}
	since := e.now() // the check's ls-remote starts and sees C
	if o := e.record(push(mainRef, shaA, shaB)); o != Recorded {
		t.Fatalf("webhook A->B: %v", o)
	}
	check := reading(mainRef, shaC, since)
	check.Check = true
	if o := e.record(check); o != Stale {
		t.Fatalf("check reading C: %v, want stale", o)
	}
	checks := e.checks()
	if len(checks) != 2 || checks[1].Ref != mainRef || checks[1].After != shaC {
		t.Fatalf("checks %+v, want a second check of C", checks)
	}
	again := reading(mainRef, shaC, e.now())
	again.Check = true
	if o := e.record(again); o != Recorded {
		t.Fatalf("second check reading C: %v", o)
	}
	evs := e.refEvents()
	if len(evs) != 2 || evs[0].Change.After != shaB || evs[1].Change.After != shaC || evs[1].Change.Before != shaB {
		t.Fatalf("ref events %+v, want B then B->C", evs)
	}
	if got := e.ref("branch", mainRef); got.SHA != shaC {
		t.Errorf("main at %s, want C", got.SHA)
	}
}

func TestRecordLateReadyForReviewKeepsTheHead(t *testing.T) {
	e := newRecordEnv(t, GitHub, "https://git.example", Auth{Token: testToken})
	repo, m := githubHost(t, e)
	b := repo.Commit("f", "b", map[string]string{"f": "b"})
	c := repo.Commit("f", "c", map[string]string{"f": "c"})
	repo.SetRef("refs/pull/7/head", c)

	if o := e.record(pull(7, "", b, true)); o != Recorded {
		t.Fatalf("opened at B: %v", o)
	}
	if o := e.record(pull(7, b, c, true)); o != Recorded {
		t.Fatalf("synchronize B->C: %v", o)
	}
	// ready_for_review carries the old head B and no before.
	if o := e.record(pull(7, "", b, false)); o != Ambiguous {
		t.Fatalf("late ready_for_review: %v", o)
	}
	if o, err := Check(e.ctx, e.pool, m, e.repo, e.checks()[0]); err != nil || o != Recorded {
		t.Fatalf("check: %v, %v", o, err)
	}
	if got := e.ref("pr", "7"); got.SHA != c || got.Draft || got.Deleted {
		t.Errorf("pull request 7 %+v, want ready at C", got)
	}
	evs := e.refEvents()
	if len(evs) != 3 || evs[2].Change.Pull.Head != c || evs[2].Change.Pull.Draft || !evs[2].Old.Draft {
		t.Errorf("ref events %+v, want opened, synchronized, then ready at C", evs)
	}
}

// TestRecordNewPullHeadDropsDueStatuses covers docs/git-hosts.md section 5.4 rule 4: a newer pull
// request head on ms-git-repos drops the due pull request row of the old commit and keeps its
// commit row.
func TestRecordNewPullHeadDropsDueStatuses(t *testing.T) {
	e := newStatusEnv(t, MSGit)
	e.record(pull(7, "", shaA, false))
	e.finish(e.pullRun(7, shaA, false), "Succeeded")
	e.recompute(shaA)
	if rows := e.outbox(shaA); len(rows) != 2 {
		t.Fatalf("rows %v before the push; want the commit and pull request rows", rows)
	}
	if o := e.record(pull(7, shaA, shaB, false)); o != Recorded {
		t.Fatalf("synchronize A->B: %v", o)
	}
	rows := e.outbox(shaA)
	if _, ok := rows[7]; ok || len(rows) != 1 {
		t.Errorf("rows %v after the push; want the commit row only", rows)
	}
}

func TestRecordWebhookRules(t *testing.T) {
	e := newRecordEnv(t, GenericGit, "https://git.example", Auth{})
	const tag = "refs/tags/v1"
	tagPush := func(before, after string) Sighting {
		s := push(tag, before, after)
		s.Kind, s.Deleted = ChangeTag, after == ""
		return s
	}
	steps := []struct {
		name string
		s    Sighting
		want Outcome
	}{
		{"first push of main", push(mainRef, shaA, shaB), Recorded},
		{"force push back to A", push(mainRef, shaB, shaA), Recorded},
		{"repeat of the force push", push(mainRef, shaB, shaA), Duplicate},
		{"tag created", tagPush("", shaC), Recorded},
		{"tag deleted", tagPush(shaC, ""), Recorded},
		{"tag pushed again at the same SHA", tagPush("", shaC), Recorded},
		{"pull request opened as draft", pull(3, "", shaC, true), Recorded},
		{"marked ready, same head", pull(3, "", shaC, false), Recorded},
		{"new head with a before that is not stored", pull(3, shaA, shaD, false), Ambiguous},
	}
	for _, st := range steps {
		if o := e.record(st.s); o != st.want {
			t.Errorf("%s: %v, want %v", st.name, o, st.want)
		}
	}
	if got := e.ref("branch", mainRef); got.SHA != shaA {
		t.Errorf("main at %s, want A", got.SHA)
	}
	if got := e.ref("tag", tag); got.SHA != shaC || got.Deleted {
		t.Errorf("tag %+v, want C", got)
	}
	if got := e.ref("pr", "3"); got.SHA != shaC || got.Draft {
		t.Errorf("pull request 3 %+v, want ready at C", got)
	}
	if n := len(e.refEvents()); n != 7 {
		t.Errorf("%d ref events, want 7", n)
	}
}
