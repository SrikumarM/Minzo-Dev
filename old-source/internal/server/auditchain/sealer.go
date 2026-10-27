// SPDX-License-Identifier: Apache-2.0

package auditchain

import (
	"context"
	"encoding/hex"
	"log/slog"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options are the sealer's settings. The zero values take the defaults in brackets.
type Options struct {
	// Tick is the time between passes [1 s].
	Tick time.Duration
	// Batch is how many rows one transaction seals [1,000].
	Batch int
	// HeadEvery is how often the head goes to the log [1 h]; it also goes there at the start.
	HeadEvery time.Duration
}

// Sealer chains committed unsealed audit rows (plan R42, R43).
type Sealer struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	o    Options
}

// NewSealer returns a sealer over pool.
func NewSealer(pool *pgxpool.Pool, log *slog.Logger, o Options) *Sealer {
	if o.Tick == 0 {
		o.Tick = time.Second
	}
	if o.Batch == 0 {
		o.Batch = 1000
	}
	if o.HeadEvery == 0 {
		o.HeadEvery = time.Hour
	}
	return &Sealer{pool: pool, log: log, o: o}
}

// Run passes at once, then every tick, until ctx ends. After the first pass of the term, and then
// every HeadEvery, it logs the head: the anchor an operator keeps outside the database (plan R46).
func (s *Sealer) Run(ctx context.Context) {
	t := time.NewTicker(s.o.Tick)
	defer t.Stop()
	var logged time.Time
	for {
		if _, err := s.Pass(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("audit seal pass", "err", err)
		} else if time.Since(logged) >= s.o.HeadEvery {
			if h, err := store.AuditHead(ctx, s.pool); err != nil && ctx.Err() == nil {
				s.log.Error("audit head", "err", err)
			} else if err == nil {
				s.log.Info("audit head", "seq", h.Seq, "hash", hex.EncodeToString(h.Hash), "at", h.At)
				logged = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass seals every committed unsealed row, Batch rows per transaction, and returns how many it
// sealed. Each transaction holds store.LockAuditChain, so a replica that has lost the leader lock
// but not yet noticed cannot read the same head as the new leader (ADR 0022); rows get the next
// sequences in id order, which also seals rows written before M14b on the first pass (plan R43).
func (s *Sealer) Pass(ctx context.Context) (int, error) {
	total := 0
	for {
		var rows []store.ChainRow
		err := store.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			if err := store.XactLock(ctx, tx, store.LockAuditChain); err != nil {
				return err
			}
			head, err := store.AuditHead(ctx, tx)
			if err != nil {
				return err
			}
			if rows, err = store.UnsealedAudit(ctx, tx, s.o.Batch); err != nil {
				return err
			}
			prev := head.Hash
			if head.Seq == 0 {
				prev = zero
			}
			for i := range rows {
				rows[i].Seq, rows[i].PrevHash = head.Seq+int64(i)+1, prev
				if rows[i].Hash, err = hash(prev, rows[i]); err != nil {
					return err
				}
				prev = rows[i].Hash
			}
			return store.SealAudit(ctx, tx, rows)
		})
		if err != nil {
			return total, err
		}
		total += len(rows)
		if len(rows) < s.o.Batch {
			return total, nil
		}
	}
}
