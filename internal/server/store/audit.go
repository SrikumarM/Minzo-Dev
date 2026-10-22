// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// Event is one audit_log row. Actor is the acting user's username, or "" for the system.
type Event struct {
	ID         int64
	At         time.Time
	ActorID    int64
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Data       map[string]any
}

// secretKeys are the data keys whose values Audit replaces with "***", whole: an object under
// one such as a connection's auth is not kept either. Later milestones add the keys of the
// secrets they handle.
var secretKeys = map[string]bool{
	"password": true, "currentPassword": true, "newPassword": true, "oneTimePassword": true,
	"token": true, "secret": true, "registrationToken": true, "agentSecret": true, "jobToken": true,
	"auth": true, "webhookSecret": true,
}

// Audit writes one audit row. Run it on the transaction of the action it records, so the row
// commits with the action or not at all. e.ActorID 0 records a system action; e.Actor and
// e.At are ignored.
func Audit(ctx context.Context, db DB, e Event) error {
	data := redact(e.Data) // never nil: a nil map comes back empty
	var actor *int64
	if e.ActorID != 0 {
		actor = &e.ActorID
	}
	_, err := db.Exec(ctx, `INSERT INTO audit_log (actor_user_id, action, target_type, target_id, data)
		VALUES ($1, $2, $3, $4, $5)`, actor, e.Action, e.TargetType, e.TargetID, data)
	return err
}

// redact returns v with the value of every secret key replaced, at any depth.
func redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			if secretKeys[k] {
				out[k] = "***"
			} else {
				out[k] = redact(x)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = redact(x)
		}
		return out
	}
	return v
}

// AuditFilter selects audit rows. Zero fields do not filter. TargetID applies only with
// TargetType. Since is inclusive and Until exclusive. Before is the id cursor: only rows with a
// smaller id are returned.
type AuditFilter struct {
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Since      time.Time
	Until      time.Time
	Before     int64
	Limit      int
}

// ListAudit returns audit rows newest first.
func ListAudit(ctx context.Context, db DB, f AuditFilter) ([]Event, error) {
	var since, until *time.Time
	if !f.Since.IsZero() {
		since = &f.Since
	}
	if !f.Until.IsZero() {
		until = &f.Until
	}
	rows, err := db.Query(ctx, `SELECT a.id, a.at, coalesce(a.actor_user_id, 0), coalesce(u.username, ''),
			a.action, a.target_type, a.target_id, a.data
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id
		WHERE ($1 = '' OR lower(u.username) = lower($1))
			AND ($2 = '' OR a.action = $2)
			AND ($3 = '' OR a.target_type = $3)
			AND ($4 = '' OR a.target_id = $4)
			AND ($5::timestamptz IS NULL OR a.at >= $5)
			AND ($6::timestamptz IS NULL OR a.at < $6)
			AND ($7::bigint = 0 OR a.id < $7)
		ORDER BY a.id DESC LIMIT $8`,
		f.Actor, f.Action, f.TargetType, f.TargetID, since, until, f.Before, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var es []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Actor, &e.Action, &e.TargetType, &e.TargetID, &e.Data); err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, rows.Err()
}
