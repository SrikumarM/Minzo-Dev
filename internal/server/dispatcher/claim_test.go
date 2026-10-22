// SPDX-License-Identifier: Apache-2.0

package dispatcher_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/dispatcher"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fleet is a pool with registered, online agents.
type fleet struct {
	t      *testing.T
	db     *pgxpool.Pool
	poolID int64
	token  string
}

func newFleet(t *testing.T) *fleet {
	db := storetest.New(t)
	p, err := store.CreatePool(ctx, db, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	v, h := auth.NewRegToken()
	if _, err := store.CreateRegToken(ctx, db, store.RegToken{Name: "t", AllowedPools: []string{"linux"},
		AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, h); err != nil {
		t.Fatal(err)
	}
	return &fleet{t: t, db: db, poolID: p.ID, token: v}
}

type agent struct {
	key    store.AgentKey
	secret string
}

// agent registers an online agent with the given system capabilities.
func (f *fleet) agent(name string, caps map[string]string) agent {
	f.t.Helper()
	secret, h := auth.NewAgentSecret()
	err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		_, err := store.Register(ctx, tx, store.Registration{TokenHash: auth.Hash(f.token), Name: name, Pool: "linux",
			Capabilities: caps, SecretHash: h})
		if err != nil {
			return err
		}
		_, err = store.Heartbeat(ctx, tx, store.Beat{SecretHash: h, Status: protocol.StatusIdle, LostAfter: 30 * time.Second})
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return agent{key: f.key(secret), secret: secret}
}

func (f *fleet) key(secret string) store.AgentKey {
	k, err := store.AgentBySecret(ctx, f.db, auth.Hash(secret))
	if err != nil {
		f.t.Fatal(err)
	}
	return k
}

func (f *fleet) dispatch(d store.NewDispatch) int64 {
	f.t.Helper()
	d.PoolID = f.poolID
	id, err := store.CreateDispatch(ctx, f.db, d)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func claimed(t *testing.T, msg json.RawMessage) protocol.JobMessage {
	t.Helper()
	var m protocol.JobMessage
	if msg == nil {
		return m
	}
	if err := json.Unmarshal(msg, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestClaimDemands covers AE4.
func TestClaimDemands(t *testing.T) {
	f := newFleet(t)
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, nil)
	plain := f.agent("plain", map[string]string{"Agent.OS": "Linux"})
	dockerA := f.agent("docker-a", map[string]string{"Agent.OS": "Linux", "docker": "/usr/bin/docker"})
	dockerB := f.agent("docker-b", map[string]string{"Agent.OS": "Linux", "docker": "/usr/bin/docker"})
	id := f.dispatch(store.NewDispatch{Demands: []string{"docker", "Agent.OS -equals linux"}})

	if msg, err := d.Claim(ctx, plain.key, auth.Hash(plain.secret)); msg != nil || err != nil {
		t.Fatalf("agent without docker claimed %s, %v", msg, err)
	}
	var wg sync.WaitGroup
	got := make([]protocol.JobMessage, 2)
	for i, a := range []agent{dockerA, dockerB} {
		wg.Go(func() {
			msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
			if err != nil {
				t.Error(err)
			}
			got[i] = claimed(t, msg)
		})
	}
	wg.Wait()
	if (got[0].DispatchID == id) == (got[1].DispatchID == id) {
		t.Fatalf("claims %+v; want the dispatch claimed exactly once", got)
	}
}

// TestClaimRace: many agents racing for fewer dispatches claim each exactly once.
func TestClaimRace(t *testing.T) {
	f := newFleet(t)
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, nil)
	var agents []agent
	for i := range 20 {
		agents = append(agents, f.agent(fmt.Sprint("a", i), nil))
	}
	for range 10 {
		f.dispatch(store.NewDispatch{})
	}
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Go(func() {
			msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
			if err != nil {
				t.Error(err)
				return
			}
			if msg != nil {
				mu.Lock()
				seen[claimed(t, msg).DispatchID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(seen) != 10 {
		t.Fatalf("claimed %v; want all 10 dispatches", seen)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("dispatch %d claimed %d times", id, n)
		}
	}
}

func TestClaimPinnedAndRefusals(t *testing.T) {
	f := newFleet(t)
	d := dispatcher.New(f.db, dispatcher.NewHub(quiet), quiet, nil)
	a := f.agent("a", nil)
	b := f.agent("b", nil)
	pinned := f.dispatch(store.NewDispatch{PinnedAgentID: &a.key.ID, Message: map[string]any{"jobToken": "forged", "job": "x"}})

	if msg, _ := d.Claim(ctx, b.key, auth.Hash(b.secret)); msg != nil {
		t.Fatalf("b claimed a's pinned dispatch: %s", msg)
	}

	// AE5: disabled, offline or re-keyed agents claim nothing, even what is pinned to them.
	for _, c := range []struct{ name, set, undo string }{
		{"disabled", "enabled = false", "enabled = true"},
		{"offline", "online = false", "online = true"},
	} {
		f.db.Exec(ctx, "UPDATE agents SET "+c.set+" WHERE id = $1", a.key.ID)
		if msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret)); msg != nil || err != nil {
			t.Fatalf("%s agent claimed %s, %v", c.name, msg, err)
		}
		f.db.Exec(ctx, "UPDATE agents SET "+c.undo+" WHERE id = $1", a.key.ID)
	}
	if msg, _ := d.Claim(ctx, a.key, auth.Hash("cas_old")); msg != nil {
		t.Fatalf("claim with a replaced secret: %s", msg)
	}

	msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret))
	m := claimed(t, msg)
	if err != nil || m.DispatchID != pinned || m.Protocol != "v1" || m.TimeoutInMinutes != 60 || m.CancelTimeoutInMinutes != 5 {
		t.Fatalf("claimed %s, %v", msg, err)
	}
	var raw map[string]any
	json.Unmarshal(msg, &raw)
	if m.JobToken == "forged" || len(m.JobToken) != 3+43 || raw["job"] != "x" {
		t.Fatalf("message %s; want the stored message with the envelope over it", msg)
	}
	row, _ := store.DispatchByID(ctx, f.db, pinned)
	if row.Status != "running" || *row.AgentID != a.key.ID || row.TimeoutAt == nil {
		t.Fatalf("dispatch %+v", row)
	}

	// AS6: one running dispatch per agent.
	f.dispatch(store.NewDispatch{})
	if msg, err := d.Claim(ctx, a.key, auth.Hash(a.secret)); msg != nil || err != nil {
		t.Fatalf("second claim while running: %s, %v", msg, err)
	}
}

// TestNextWakes: a dispatch queued while a poll waits reaches it within 2 s (R11).
func TestNextWakes(t *testing.T) {
	f := newFleet(t)
	hub := dispatcher.NewHub(quiet)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go hub.Run(run, func(ctx context.Context) (*pgx.Conn, error) { return pgx.Connect(ctx, f.db.Config().ConnString()) })
	d := dispatcher.New(f.db, hub, quiet, nil)
	a := f.agent("a", nil)
	time.Sleep(200 * time.Millisecond) // let the listener connect

	go func() {
		time.Sleep(300 * time.Millisecond)
		f.dispatch(store.NewDispatch{})
	}()
	start := time.Now()
	msg, err := d.Next(ctx, ctx, a.key, auth.Hash(a.secret), 10*time.Second)
	if err != nil || msg == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("Next = %s, %v after %v", msg, err, time.Since(start))
	}

	// A stopped server ends a held poll at once.
	ended, end := context.WithCancel(ctx)
	end()
	start = time.Now()
	if msg, err := d.Next(ctx, ended, a.key, auth.Hash(a.secret), 10*time.Second); msg != nil || err != nil || time.Since(start) > time.Second {
		t.Fatalf("Next after stop = %s, %v after %v", msg, err, time.Since(start))
	}
}
