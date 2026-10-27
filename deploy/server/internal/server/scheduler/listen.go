// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"strconv"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// listen listens for ci_run notifications on its own connection until ctx ends (KTD3 step 1).
// After each (re)connect it asks for a sweep of every active run, because notifications sent while
// it was disconnected are lost; the first connect is the sweep of a new leader term. A connection
// that fails, or fails a ping after a quiet spell, is replaced after a back-off of 1 s doubling to
// 30 s.
func (s *Scheduler) listen(ctx context.Context) {
	connect := func(ctx context.Context) (*pgx.Conn, error) {
		return pgx.ConnectConfig(ctx, s.db.Config().ConnConfig.Copy())
	}
	(&store.Listener{Channel: "ci_run", Name: "scheduler listener", Connect: connect, Log: s.log,
		Connected: func() { s.notify(0, true) }, Notify: func(payload string) {
			if id, err := strconv.ParseInt(payload, 10, 64); err == nil {
				s.notify(id, false)
			}
		}}).Run(ctx)
}
