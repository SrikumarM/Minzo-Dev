// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func mustChannel(t *testing.T, db store.DB, project, name string) store.NotificationChannel {
	t.Helper()
	c, err := store.CreateChannel(ctx, db, store.NotificationChannel{Project: project, Name: name, Kind: "slack",
		URLEnc: []byte("sealed"), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustSubscribe(t *testing.T, db store.DB, channel int64, pipeline *int64, events ...string) store.Subscription {
	t.Helper()
	s, err := store.CreateSubscription(ctx, db, store.Subscription{ChannelID: channel, PipelineID: pipeline, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func queued(t *testing.T, db store.DB) int {
	t.Helper()
	return count(t, db, "notification_deliveries")
}

func notifyRun(t *testing.T, pool *pgxpool.Pool) (store.Pipeline, store.Run) {
	t.Helper()
	p := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "a"})
	if err != nil {
		t.Fatal(err)
	}
	return p, run
}

func TestChannelRules(t *testing.T) {
	pool := storetest.New(t)
	notifyRun(t, pool)
	a := mustChannel(t, pool, "platform", "Chat")
	if _, err := store.CreateChannel(ctx, pool, store.NotificationChannel{Project: "platform", Name: "chat", Kind: "webhook",
		URLEnc: []byte("x"), Enabled: true}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a name taken in another case: %v", err)
	}
	if _, err := store.CreateChannel(ctx, pool, store.NotificationChannel{Project: "nope", Name: "c", Kind: "webhook",
		URLEnc: []byte("x")}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown project: %v", err)
	}
	// The table refuses shapes the API never builds.
	for _, bad := range []store.NotificationChannel{
		{Project: "platform", Name: "e1", Kind: "email"},
		{Project: "platform", Name: "e2", Kind: "webhook"},
		{Project: "platform", Name: "e3", Kind: "email", Recipients: []string{"a@example.com"}, URLEnc: []byte("x")},
		{Project: "platform", Name: "e4", Kind: "pager", URLEnc: []byte("x")},
		{Project: "platform", Name: "e5", Kind: "telegram", URLEnc: []byte("x")},
		{Project: "platform", Name: "e6", Kind: "slack", ChatID: "1", URLEnc: []byte("x")},
	} {
		if _, err := store.CreateChannel(ctx, pool, bad); err == nil {
			t.Errorf("channel %+v was accepted", bad)
		}
	}
	mail, err := store.CreateChannel(ctx, pool, store.NotificationChannel{Project: "platform", Name: "mail", Kind: "email",
		Recipients: []string{"dev@example.com"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := store.ListChannels(ctx, pool, "platform")
	if err != nil || len(cs) != 2 || cs[0].ID != a.ID || cs[1].ID != mail.ID || cs[1].Recipients[0] != "dev@example.com" || cs[0].LastOK != nil {
		t.Fatalf("channels %+v, %v", cs, err)
	}

	s := mustSubscribe(t, pool, a.ID, nil, store.EventRunFailed)
	if _, err := store.CreateSubscription(ctx, pool, store.Subscription{ChannelID: a.ID, Events: []string{store.EventRunSucceeded}}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second whole-project subscription of one channel: %v", err)
	}
	if _, err := store.CreateSubscription(ctx, pool, store.Subscription{ChannelID: a.ID, Events: []string{"run.exploded"}}); err == nil {
		t.Error("an unknown event was accepted")
	}
	if err := store.UpdateSubscription(ctx, pool, s.ID, []string{store.EventRunFailed, store.EventApprovalWaiting}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteChannel(ctx, pool, a.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "notification_subscriptions"); n != 0 {
		t.Errorf("%d subscriptions outlive their channel", n)
	}
}

// TestEnqueueRunEvent covers who gets an event: enabled channels of the run's project that
// subscribe to it, for the project or the run's pipeline, once each.
func TestEnqueueRunEvent(t *testing.T) {
	pool := storetest.New(t)
	p, run := notifyRun(t, pool)
	mustProject(t, pool, "other")
	other, err := store.CreatePipeline(ctx, pool, store.NewPipeline{Project: "platform", Name: "other", RepositoryID: p.RepositoryID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "other"})
	if err != nil {
		t.Fatal(err)
	}

	all := mustChannel(t, pool, "platform", "all")
	mustSubscribe(t, pool, all.ID, nil, store.EventRunFailed)
	both := mustChannel(t, pool, "platform", "both") // a project and a pipeline subscription must queue one delivery
	mustSubscribe(t, pool, both.ID, nil, store.EventRunFailed)
	mustSubscribe(t, pool, both.ID, &p.ID, store.EventRunFailed, store.EventRunSucceeded)
	narrow := mustChannel(t, pool, "platform", "narrow")
	mustSubscribe(t, pool, narrow.ID, &other.ID, store.EventRunFailed) // another pipeline
	succeeded := mustChannel(t, pool, "platform", "succeeded")
	mustSubscribe(t, pool, succeeded.ID, nil, store.EventRunSucceeded) // another event
	off := mustChannel(t, pool, "platform", "off")
	mustSubscribe(t, pool, off.ID, nil, store.EventRunFailed)
	off.Enabled = false
	if err := store.UpdateChannel(ctx, pool, off); err != nil {
		t.Fatal(err)
	}
	foreign := mustChannel(t, pool, "other", "foreign")
	mustSubscribe(t, pool, foreign.ID, nil, store.EventRunFailed)

	if err := store.EnqueueRunEvent(ctx, pool, store.EventRunFailed, run.ID, 0, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, "SELECT channel_id FROM notification_deliveries ORDER BY channel_id")
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		got = append(got, id)
	}
	rows.Close()
	if len(got) != 2 || got[0] != all.ID || got[1] != both.ID {
		t.Errorf("run.failed went to channels %v, want [%d %d]", got, all.ID, both.ID)
	}
}

func TestEnqueueAgentOffline(t *testing.T) {
	pool := storetest.New(t)
	prod := mustEnvironment(t, pool, "platform", "production")
	staging := mustEnvironment(t, pool, "platform", "staging")
	mustEnvironment(t, pool, "payments", "production")
	mustPool(t, pool, "linux")
	web := mustPool(t, pool, "web")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"linux"}, AllowedEnvironments: []string{"platform/production"}})
	reg, _ := mustRegister(t, pool, tok, "web-01", "linux", env("platform/production"))
	loose, _ := mustRegister(t, pool, mustRegToken(t, pool, store.RegToken{Name: "t2", AllowedPools: []string{"linux"}}), "build-01", "linux")
	// An agent reached through a pool resource notifies too, once although two environments of the
	// project hold its pool.
	pooled, _ := mustRegister(t, pool, mustRegToken(t, pool, store.RegToken{Name: "t3", AllowedPools: []string{"web"}}), "w-1", "web")
	for _, e := range []int64{prod.ID, staging.ID} {
		if _, err := addPoolResource(pool, e, web.ID); err != nil {
			t.Fatal(err)
		}
	}

	in := mustChannel(t, pool, "platform", "ops")
	mustSubscribe(t, pool, in.ID, nil, store.EventAgentOffline)
	notIn := mustChannel(t, pool, "payments", "ops")
	mustSubscribe(t, pool, notIn.ID, nil, store.EventAgentOffline)
	other := mustChannel(t, pool, "platform", "runs")
	mustSubscribe(t, pool, other.ID, nil, store.EventRunFailed)

	if err := store.EnqueueAgentOffline(ctx, pool, []int64{reg.AgentID, loose.AgentID, pooled.AgentID}); err != nil {
		t.Fatal(err)
	}
	var channel, agent int64
	if n := queued(t, pool); n != 2 {
		t.Fatalf("%d deliveries, want 2: only the project whose environment lists the agent, and only the channel that wants it", n)
	}
	rows, err := pool.Query(ctx, "SELECT channel_id, agent_id FROM notification_deliveries ORDER BY agent_id")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{reg.AgentID, pooled.AgentID} {
		if !rows.Next() || rows.Scan(&channel, &agent) != nil || channel != in.ID || agent != want {
			t.Errorf("delivery to channel %d for agent %d, want agent %d", channel, agent, want)
		}
	}
	rows.Close()
	if err := store.EnqueueAgentOffline(ctx, pool, nil); err != nil {
		t.Errorf("no agents: %v", err)
	}

	ids, err := store.MarkStaleOfflineIDs(ctx, pool, 0)
	if err != nil || len(ids) != 0 {
		t.Errorf("marked %v, %v: no agent has heartbeat yet", ids, err)
	}
}

// TestDeliveryQueue covers the claim, the lease, retry, give-up and pruning, as the git status
// outbox does.
func TestDeliveryQueue(t *testing.T) {
	pool := storetest.New(t)
	_, run := notifyRun(t, pool)
	c := mustChannel(t, pool, "platform", "chat")
	mustSubscribe(t, pool, c.ID, nil, store.EventRunFailed)
	for range 3 {
		if err := store.EnqueueRunEvent(ctx, pool, store.EventRunFailed, run.ID, 0, []byte(`{"job":"x"}`)); err != nil {
			t.Fatal(err)
		}
	}

	d1, err := store.ClaimDelivery(ctx, pool, time.Minute)
	if err != nil || d1.Attempts != 1 || d1.Event != store.EventRunFailed || d1.RunID != run.ID || d1.RefID != 0 || d1.Channel.Project != "platform" ||
		string(d1.Channel.URLEnc) != "sealed" || string(d1.Data) != `{"job": "x"}` {
		t.Fatalf("claim: %+v, %v", d1, err)
	}
	// Two workers never hold one delivery: the next claim skips the leased row.
	d2, err := store.ClaimDelivery(ctx, pool, time.Minute)
	if err != nil || d2.ID == d1.ID {
		t.Fatalf("second claim %+v, %v", d2, err)
	}
	d3, err := store.ClaimDelivery(ctx, pool, time.Minute)
	if err != nil || d3.ID == d1.ID || d3.ID == d2.ID {
		t.Fatalf("third claim %+v, %v", d3, err)
	}
	if _, err := store.ClaimDelivery(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("all three are leased: %v", err)
	}

	if err := store.FinishDelivery(ctx, pool, d1.ID); err != nil {
		t.Fatal(err)
	}
	// A retry releases the lease and waits.
	if err := store.RetryDelivery(ctx, pool, d2.ID, time.Hour, "the webhook answered 502"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimDelivery(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a delivery waiting for its retry was claimed: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE notification_deliveries SET due_at = now() - interval '1 second' WHERE id = $1", d2.ID); err != nil {
		t.Fatal(err)
	}
	again, err := store.ClaimDelivery(ctx, pool, time.Minute)
	if err != nil || again.ID != d2.ID || again.Attempts != 2 {
		t.Fatalf("retry claim %+v, %v", again, err)
	}
	// An expired lease frees a delivery whose worker died.
	if _, err := pool.Exec(ctx, "UPDATE notification_deliveries SET claimed_until = now() - interval '1 second' WHERE id = $1", d3.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ClaimDelivery(ctx, pool, time.Minute); err != nil || got.ID != d3.ID || got.Attempts != 2 {
		t.Fatalf("claim after a lost lease %+v, %v", got, err)
	}

	if err := store.StopDelivery(ctx, pool, d2.ID, "the webhook answered 404"); err != nil {
		t.Fatal(err)
	}
	cs, err := store.ListChannels(ctx, pool, "platform")
	if err != nil || len(cs) != 1 || cs[0].Pending != 1 || cs[0].LastOK == nil || *cs[0].LastOK || cs[0].LastError != "the webhook answered 404" {
		t.Fatalf("channel state %+v, %v", cs, err)
	}
	if err := store.FinishDelivery(ctx, pool, d3.ID); err != nil {
		t.Fatal(err)
	}
	if cs, _ = store.ListChannels(ctx, pool, "platform"); cs[0].Pending != 0 || cs[0].LastOK == nil || !*cs[0].LastOK || cs[0].LastError != "" {
		t.Errorf("the newest finished delivery was sent, but the channel shows %+v", cs[0])
	}

	if n, err := store.PruneDeliveries(ctx, pool, time.Hour); err != nil || n != 0 {
		t.Errorf("pruned %d fresh deliveries, %v", n, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE notification_deliveries SET delivered_at = now() - interval '2 hours', stopped_at = NULL WHERE delivered_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if n, err := store.PruneDeliveries(ctx, pool, time.Hour); err != nil || n != 2 {
		t.Errorf("pruned %d old deliveries, %v; want 2", n, err)
	}
}

// TestDeliveriesFollowTheirSubjects: a deleted channel takes its queue with it.
func TestDeliveriesFollowChannel(t *testing.T) {
	pool := storetest.New(t)
	_, run := notifyRun(t, pool)
	c := mustChannel(t, pool, "platform", "chat")
	mustSubscribe(t, pool, c.ID, nil, store.EventRunFailed)
	if err := store.EnqueueRunEvent(ctx, pool, store.EventRunFailed, run.ID, 0, nil); err != nil || queued(t, pool) != 1 {
		t.Fatal(err)
	}
	if err := store.DeleteChannel(ctx, pool, c.ID); err != nil || queued(t, pool) != 0 {
		t.Errorf("%d deliveries left, %v", queued(t, pool), err)
	}
	if err := store.DeleteChannel(ctx, pool, c.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
}

// TestPersonalChannels covers ADR 0049: a personal channel gets the events of the runs its owner
// queued, and no one else's; it is claimed like a project channel, with no project.
func TestPersonalChannels(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	alice, bob := mustUser(t, pool, "alice"), mustUser(t, pool, "bob")
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "a",
		RequestedByUserID: alice.ID, RequestedFor: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	personal := func(u store.User, name string, enabled bool, events ...string) store.NotificationChannel {
		c, err := store.CreateChannel(ctx, pool, store.NotificationChannel{UserID: &u.ID, Name: name, Kind: "telegram", ChatID: "42",
			URLEnc: []byte("sealed"), Enabled: enabled})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SetChannelEvents(ctx, pool, c.ID, events); err != nil {
			t.Fatal(err)
		}
		return c
	}
	mine := personal(alice, "phone", true, store.EventRunFailed)
	personal(alice, "quiet", true, store.EventRunSucceeded)
	personal(alice, "off", false, store.EventRunFailed)
	personal(bob, "phone", true, store.EventRunFailed) // not bob's run
	if _, err := store.CreateChannel(ctx, pool, store.NotificationChannel{UserID: &alice.ID, Name: "PHONE", Kind: "telegram",
		ChatID: "1", URLEnc: []byte("x")}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a personal name taken in another case: %v", err)
	}
	if err := store.SetChannelEvents(ctx, pool, mine.ID, []string{store.EventRunFailed, store.EventApprovalWaiting}); err != nil {
		t.Fatal(err) // the second set replaces the subscription's events
	}
	if ev, err := store.UserChannelEvents(ctx, pool, alice.ID); err != nil || len(ev[mine.ID]) != 2 || len(ev) != 3 {
		t.Errorf("alice's events %v, %v", ev, err)
	}

	if err := store.EnqueueRunEvent(ctx, pool, store.EventRunFailed, run.ID, 0, nil); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, pool); n != 1 {
		t.Fatalf("%d deliveries, want 1: only alice's enabled channel that wants run.failed", n)
	}
	d, err := store.ClaimDelivery(ctx, pool, time.Minute)
	if err != nil || d.Channel.ID != mine.ID || d.Channel.Project != "" || d.Channel.ChatID != "42" || *d.Channel.UserID != alice.ID {
		t.Fatalf("claimed %+v, %v", d, err)
	}
	if cs, err := store.ListUserChannels(ctx, pool, bob.ID); err != nil || len(cs) != 1 || cs[0].Name != "phone" {
		t.Errorf("bob's channels %+v, %v", cs, err)
	}
	if cs, err := store.ListChannels(ctx, pool, "platform"); err != nil || len(cs) != 0 {
		t.Errorf("personal channels listed with the project: %+v, %v", cs, err)
	}
}
