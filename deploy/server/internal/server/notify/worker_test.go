// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

type rig struct {
	t       *testing.T
	pool    *pgxpool.Pool
	w       *Worker
	channel store.NotificationChannel
	run     store.Run
	mu      sync.Mutex
	status  int
	bodies  []string
}

// newRig has a failed-run subscription of a webhook channel in project platform, a run to talk
// about, and a receiver that answers with r.status.
func newRig(t *testing.T) *rig {
	t.Helper()
	pool := storetest.New(t)
	r := &rig{t: t, pool: pool, status: 200}
	sealer, err := secrets.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.bodies = append(r.bodies, string(b))
		w.WriteHeader(r.status)
	}))
	t.Cleanup(srv.Close)
	s := NewSender(sealer, SMTP{})
	s.UseClient(&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}}})
	r.w = NewWorker(pool, s, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{PublicURL: "https://ci.example.internal/"})

	store.CreateProject(ctx, pool, "platform")
	c, err := store.CreateConnection(ctx, pool, store.Connection{Project: "platform", Name: "repos", Kind: "generic-git", URL: "https://git.example",
		Auth: []byte("a"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, pool, c.ID, "platform/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID, DefaultBranch: "main",
		YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, p.ID); err != nil {
			return err
		}
		r.run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, BuildNumber: "20261101.1", Reason: "Manual",
			SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	r.channel, err = store.CreateChannel(ctx, pool, store.NotificationChannel{Project: "platform", Name: "chat", Kind: "webhook", Format: "slack",
		URLEnc: sealer.Seal(secrets.NotificationURLPurpose, []byte("https://hooks.example.test/services/abc-secret")), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSubscription(ctx, pool, store.Subscription{ChannelID: r.channel.ID, Events: []string{store.EventRunFailed}}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueRunEvent(ctx, pool, store.EventRunFailed, r.run.ID, 0, nil); err != nil {
		t.Fatal(err)
	}
	return r
}

type row struct {
	attempts           int
	delivered, stopped bool
	err                string
	due                time.Duration
}

func (r *rig) row() row {
	r.t.Helper()
	var x row
	var sec float64
	err := r.pool.QueryRow(ctx, `SELECT attempts, delivered_at IS NOT NULL, stopped_at IS NOT NULL, last_error,
		extract(epoch FROM due_at - now()) FROM notification_deliveries`).Scan(&x.attempts, &x.delivered, &x.stopped, &x.err, &sec)
	if err != nil {
		r.t.Fatal(err)
	}
	x.due = time.Duration(sec * float64(time.Second))
	return x
}

func (r *rig) once() {
	r.t.Helper()
	if worked, err := r.w.once(ctx); err != nil || !worked {
		r.t.Fatalf("once: worked %v, %v", worked, err)
	}
}

func TestWorkerDelivers(t *testing.T) {
	r := newRig(t)
	r.once()
	if x := r.row(); !x.delivered || x.attempts != 1 || x.err != "" {
		t.Fatalf("row %+v", x)
	}
	if len(r.bodies) != 1 || !strings.Contains(r.bodies[0], "Run failed: app #20261101.1 on refs/heads/main") ||
		!strings.Contains(r.bodies[0], "https://ci.example.internal/runs/") {
		t.Errorf("receiver got %v", r.bodies)
	}
	if worked, _ := r.w.once(ctx); worked {
		t.Error("a delivered row was sent again")
	}
}

func TestWorkerRetriesThenGivesUp(t *testing.T) {
	r := newRig(t)
	r.status = http.StatusBadGateway
	r.once()
	x := r.row()
	if x.delivered || x.stopped || x.attempts != 1 || !strings.Contains(x.err, "answered 502") || x.due < 5*time.Second || x.due > 11*time.Second {
		t.Fatalf("after one failure: %+v", x)
	}
	if worked, _ := r.w.once(ctx); worked {
		t.Fatal("a row waiting for its retry was sent early")
	}
	// The last attempt gives up instead of waiting again.
	if _, err := r.pool.Exec(ctx, "UPDATE notification_deliveries SET attempts = $1, due_at = now()", maxAttempts-1); err != nil {
		t.Fatal(err)
	}
	r.once()
	if x := r.row(); !x.stopped || x.delivered || x.attempts != maxAttempts {
		t.Fatalf("after %d failures: %+v", maxAttempts, x)
	}
	if strings.Contains(r.row().err, "abc-secret") {
		t.Error("the stored error shows the webhook URL")
	}
	// The receiver recovers, but a given-up delivery stays given up.
	r.status = 200
	if worked, _ := r.w.once(ctx); worked {
		t.Error("a given-up delivery was sent again")
	}
}

func TestWorkerStopsAtOnceOnRefusal(t *testing.T) {
	r := newRig(t)
	r.status = http.StatusNotFound
	r.once()
	if x := r.row(); !x.stopped || x.attempts != 1 || !strings.Contains(x.err, "answered 404") {
		t.Fatalf("row %+v", x)
	}
}

func TestWorkerSkipsDisabledChannel(t *testing.T) {
	r := newRig(t)
	r.channel.Enabled = false
	if err := store.UpdateChannel(ctx, r.pool, r.channel); err != nil {
		t.Fatal(err)
	}
	r.once()
	if x := r.row(); !x.stopped || !strings.Contains(x.err, "disabled") || len(r.bodies) != 0 {
		t.Fatalf("row %+v, bodies %v", x, r.bodies)
	}
}

func TestWorkerRunLoopStopsWithContext(t *testing.T) {
	r := newRig(t)
	r.w.o.Idle = 10 * time.Millisecond
	c, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { r.w.Run(c); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for !r.row().delivered && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
	if !r.row().delivered {
		t.Error("the run loop did not deliver")
	}
}

// TestEmitNeverFailsTheTransaction: a queue that cannot be written is logged and rolled back to a
// savepoint; the caller's transaction goes on.
func TestEmitNeverFailsTheTransaction(t *testing.T) {
	r := newRig(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := store.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "ALTER TABLE notification_deliveries RENAME TO gone"); err != nil {
			return err
		}
		Emit(ctx, tx, log, store.EventRunFailed, r.run.ID, 0, map[string]string{"k": "v"})
		var one int
		return tx.QueryRow(ctx, "SELECT 1").Scan(&one) // an aborted transaction would refuse this
	})
	if err != nil {
		t.Fatalf("the transaction failed with the notification: %v", err)
	}
	// A canceled context neither blocks nor panics.
	c, cancel := context.WithCancel(ctx)
	cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	Emit(c, tx, log, store.EventRunFailed, r.run.ID, 0, nil)
}

// TestEmitQueuesInTheCallersTransaction: the notification commits and rolls back with the event.
func TestEmitQueuesInTheCallersTransaction(t *testing.T) {
	r := newRig(t)
	count := func() (n int) {
		r.pool.QueryRow(ctx, "SELECT count(*) FROM notification_deliveries").Scan(&n)
		return n
	}
	before := count()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tx, _ := r.pool.Begin(ctx)
	Emit(ctx, tx, log, store.EventRunFailed, r.run.ID, 0, nil)
	tx.Rollback(ctx)
	if count() != before {
		t.Error("a rolled back event left a notification")
	}
	store.InTx(ctx, r.pool, func(tx pgx.Tx) error { Emit(ctx, tx, log, store.EventRunFailed, r.run.ID, 0, nil); return nil })
	if count() != before+1 {
		t.Errorf("%d deliveries, want %d", count(), before+1)
	}
}
