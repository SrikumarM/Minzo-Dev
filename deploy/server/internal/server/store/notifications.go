// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The notification events (ADR 0036).
const (
	EventRunFailed          = "run.failed"
	EventRunSucceeded       = "run.succeeded"
	EventApprovalWaiting    = "approval.waiting"
	EventDeploymentFinished = "deployment.finished"
	EventAgentOffline       = "agent.offline"
)

// NotificationEvents lists every event a subscription may name, in the order the screen shows them.
var NotificationEvents = []string{EventRunFailed, EventRunSucceeded, EventApprovalWaiting, EventDeploymentFinished, EventAgentOffline}

// NotificationChannel is a place to send notifications to: an email channel's Recipients, or the
// sealed URL of a webhook or chat channel, in its kind's JSON. A project channel has a ProjectID; a
// personal one a UserID, and gets the events of the runs that user queued (ADR 0049). Pending to
// LastErrorAt describe its deliveries and are filled by ListChannels and ListUserChannels only.
type NotificationChannel struct {
	ID          int64
	ProjectID   *int64 // nil for a personal channel
	Project     string // "" for a personal channel
	UserID      *int64 // the owner of a personal channel
	Name        string
	Kind        string // email, webhook, slack, teams, discord, googlechat or telegram
	URLEnc      []byte // the sealed URL; nil for email
	ChatID      string // the chat a telegram channel posts to; "" for other kinds
	Recipients  []string
	Enabled     bool
	CreatedBy   *int64
	CreatedAt   time.Time
	Pending     int        // deliveries waiting to be sent or retried
	LastOK      *bool      // whether the newest finished delivery succeeded; nil: none yet
	LastAt      *time.Time // when it finished
	LastError   string     // why it was given up; "" when it succeeded
	LastErrorAt *time.Time
}

const channelCols = `c.id, c.project_id, coalesce(p.name, ''), c.user_id, c.name, c.kind, c.url_enc, coalesce(c.chat_id, ''),
	c.recipients, c.enabled, c.created_by_user_id, c.created_at`

// channelDest lists where the channelCols of a row are scanned into.
func channelDest(c *NotificationChannel) []any {
	return []any{&c.ID, &c.ProjectID, &c.Project, &c.UserID, &c.Name, &c.Kind, &c.URLEnc, &c.ChatID, &c.Recipients, &c.Enabled,
		&c.CreatedBy, &c.CreatedAt}
}

// ListChannels returns the channels of project in id order, each with the state of its deliveries.
func ListChannels(ctx context.Context, db DB, project string) ([]NotificationChannel, error) {
	return listChannels(ctx, db, "p.name = $1", project)
}

// ListUserChannels returns the personal channels of user in id order, each with the state of its
// deliveries.
func ListUserChannels(ctx context.Context, db DB, user int64) ([]NotificationChannel, error) {
	return listChannels(ctx, db, "c.user_id = $1", user)
}

func listChannels(ctx context.Context, db DB, where string, arg any) ([]NotificationChannel, error) {
	rows, err := db.Query(ctx, "SELECT "+channelCols+`, (SELECT count(*) FROM notification_deliveries d
			WHERE d.channel_id = c.id AND d.delivered_at IS NULL AND d.stopped_at IS NULL),
			l.ok, l.at, coalesce(l.err, ''), l.err_at
		FROM notification_channels c LEFT JOIN projects p ON p.id = c.project_id
		LEFT JOIN LATERAL (SELECT d.delivered_at IS NOT NULL AS ok, coalesce(d.delivered_at, d.stopped_at) AS at,
				CASE WHEN d.stopped_at IS NOT NULL THEN d.last_error END AS err, d.last_error_at AS err_at
			FROM notification_deliveries d WHERE d.channel_id = c.id AND (d.delivered_at IS NOT NULL OR d.stopped_at IS NOT NULL)
			ORDER BY coalesce(d.delivered_at, d.stopped_at) DESC, d.id DESC LIMIT 1) l ON true
		WHERE `+where+` ORDER BY c.id`, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (c NotificationChannel, err error) {
		err = row.Scan(append(channelDest(&c), &c.Pending, &c.LastOK, &c.LastAt, &c.LastError, &c.LastErrorAt)...)
		return c, err
	})
}

// ChannelByID returns channel id.
func ChannelByID(ctx context.Context, db DB, id int64) (NotificationChannel, error) {
	var c NotificationChannel
	err := db.QueryRow(ctx, "SELECT "+channelCols+` FROM notification_channels c
		LEFT JOIN projects p ON p.id = c.project_id WHERE c.id = $1`, id).Scan(channelDest(&c)...)
	return c, one(err)
}

// LockChannel is ChannelByID with the channel locked, for an update that keeps what it does not name.
func LockChannel(ctx context.Context, tx pgx.Tx, id int64) (NotificationChannel, error) {
	if err := affected(tx.Exec(ctx, "SELECT FROM notification_channels WHERE id = $1 FOR UPDATE", id)); err != nil {
		return NotificationChannel{}, err
	}
	return ChannelByID(ctx, tx, id)
}

// CreateChannel inserts c in its project, or for its user when c.UserID is set, and returns it with
// its id. ErrNotFound: no such project; ErrConflict: the project or user has a channel of that name
// in any case.
func CreateChannel(ctx context.Context, db DB, c NotificationChannel) (NotificationChannel, error) {
	err := db.QueryRow(ctx, `INSERT INTO notification_channels (project_id, user_id, name, kind, url_enc, chat_id, recipients,
			enabled, created_by_user_id)
		SELECT (SELECT id FROM projects WHERE name = $1), $2, $3, $4, $5, nullif($6, ''), $7, $8, $9
		WHERE $2::bigint IS NOT NULL OR EXISTS (SELECT FROM projects WHERE name = $1)
		RETURNING id, project_id, created_at`,
		c.Project, c.UserID, c.Name, c.Kind, c.URLEnc, c.ChatID, nonNil(c.Recipients), c.Enabled, c.CreatedBy).
		Scan(&c.ID, &c.ProjectID, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, conflict(err)
}

// UpdateChannel writes the name, URL, chat, recipients and enabled flag of c.
func UpdateChannel(ctx context.Context, db DB, c NotificationChannel) error {
	return conflict(affected(db.Exec(ctx, `UPDATE notification_channels SET name = $2, url_enc = $3, chat_id = nullif($4, ''),
			recipients = $5, enabled = $6 WHERE id = $1`, c.ID, c.Name, c.URLEnc, c.ChatID, nonNil(c.Recipients), c.Enabled)))
}

// DeleteChannel deletes channel id with its subscriptions and queued deliveries.
func DeleteChannel(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM notification_channels WHERE id = $1", id))
}

// Subscription says a channel gets Events, of the project or of one pipeline of it.
type Subscription struct {
	ID         int64
	ChannelID  int64
	PipelineID *int64
	Pipeline   string // "" for the whole project
	Events     []string
	CreatedAt  time.Time
}

// ListSubscriptions returns the subscriptions of the channels of project in id order.
func ListSubscriptions(ctx context.Context, db DB, project string) ([]Subscription, error) {
	rows, err := db.Query(ctx, `SELECT s.id, s.channel_id, s.pipeline_id, coalesce(pl.name, ''), s.events, s.created_at
		FROM notification_subscriptions s JOIN notification_channels c ON c.id = s.channel_id
		JOIN projects p ON p.id = c.project_id LEFT JOIN pipelines pl ON pl.id = s.pipeline_id
		WHERE p.name = $1 ORDER BY s.id`, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Subscription])
}

// SubscriptionByID returns subscription id with the project of its channel.
func SubscriptionByID(ctx context.Context, db DB, id int64) (Subscription, string, error) {
	var s Subscription
	var project string
	err := db.QueryRow(ctx, `SELECT s.id, s.channel_id, s.pipeline_id, coalesce(pl.name, ''), s.events, s.created_at, p.name
		FROM notification_subscriptions s JOIN notification_channels c ON c.id = s.channel_id
		JOIN projects p ON p.id = c.project_id LEFT JOIN pipelines pl ON pl.id = s.pipeline_id WHERE s.id = $1`, id).
		Scan(&s.ID, &s.ChannelID, &s.PipelineID, &s.Pipeline, &s.Events, &s.CreatedAt, &project)
	return s, project, one(err)
}

// CreateSubscription inserts s. ErrConflict: the channel already has a subscription of that scope.
func CreateSubscription(ctx context.Context, db DB, s Subscription) (Subscription, error) {
	err := db.QueryRow(ctx, `INSERT INTO notification_subscriptions (channel_id, pipeline_id, events) VALUES ($1, $2, $3)
		RETURNING id, created_at`, s.ChannelID, s.PipelineID, s.Events).Scan(&s.ID, &s.CreatedAt)
	return s, conflict(err)
}

// UpdateSubscription replaces the events of subscription id.
func UpdateSubscription(ctx context.Context, db DB, id int64, events []string) error {
	return affected(db.Exec(ctx, "UPDATE notification_subscriptions SET events = $2 WHERE id = $1", id, events))
}

// SetChannelEvents makes the whole-scope subscription of channel get events: a personal channel's
// one subscription (ADR 0049).
func SetChannelEvents(ctx context.Context, db DB, channel int64, events []string) error {
	_, err := db.Exec(ctx, `INSERT INTO notification_subscriptions (channel_id, events) VALUES ($1, $2)
		ON CONFLICT (channel_id, coalesce(pipeline_id, 0)) DO UPDATE SET events = excluded.events`, channel, events)
	return err
}

// UserChannelEvents returns the events of each personal channel of user.
func UserChannelEvents(ctx context.Context, db DB, user int64) (map[int64][]string, error) {
	rows, err := db.Query(ctx, `SELECT s.channel_id, s.events FROM notification_subscriptions s
		JOIN notification_channels c ON c.id = s.channel_id WHERE c.user_id = $1 AND s.pipeline_id IS NULL`, user)
	if err != nil {
		return nil, err
	}
	out := map[int64][]string{}
	var id int64
	var events []string
	_, err = pgx.ForEachRow(rows, []any{&id, &events}, func() error { out[id] = append([]string(nil), events...); return nil })
	return out, err
}

// DeleteSubscription deletes subscription id.
func DeleteSubscription(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM notification_subscriptions WHERE id = $1", id))
}

// EnqueueRunEvent queues event for every enabled channel of the project of run, that subscribes to
// it for the project or for the run's pipeline, and for every enabled personal channel of the user
// who queued run that subscribes to it (ADR 0049): one cheap statement, so a scheduler transaction
// pays one round trip (ADR 0036). ref is the approval or job instance the event is about, 0: none;
// data is JSON or nil.
func EnqueueRunEvent(ctx context.Context, db DB, event string, run, ref int64, data []byte) error {
	if data == nil {
		data = []byte("{}")
	}
	_, err := db.Exec(ctx, `INSERT INTO notification_deliveries (channel_id, event, run_id, ref_id, data)
		SELECT DISTINCT c.id, $2, r.id, nullif($3::bigint, 0), $4::jsonb
		FROM runs r JOIN pipelines p ON p.id = r.pipeline_id
		JOIN notification_channels c ON c.project_id = p.project_id AND c.enabled
		JOIN notification_subscriptions s ON s.channel_id = c.id AND (s.pipeline_id IS NULL OR s.pipeline_id = p.id)
			AND $2 = ANY(s.events)
		WHERE r.id = $1
		UNION
		SELECT c.id, $2, r.id, nullif($3::bigint, 0), $4::jsonb
		FROM runs r JOIN notification_channels c ON c.user_id = r.requested_by_user_id AND c.enabled
		JOIN notification_subscriptions s ON s.channel_id = c.id AND $2 = ANY(s.events)
		WHERE r.id = $1`, run, event, ref, data)
	return err
}

// EnqueueAgentOffline queues agent.offline for the whole-project subscriptions of every project
// whose environments list one of agents as a resource, itself or through its pool (ADR 0067).
func EnqueueAgentOffline(ctx context.Context, db DB, agents []int64) error {
	_, err := db.Exec(ctx, `INSERT INTO notification_deliveries (channel_id, event, agent_id)
		SELECT DISTINCT c.id, 'agent.offline', a.id FROM unnest($1::bigint[]) AS a(id)
		JOIN environment_resources er ON er.agent_id = a.id OR er.pool_id = (SELECT pool_id FROM agents WHERE id = a.id)
		JOIN environments e ON e.id = er.environment_id
		JOIN notification_channels c ON c.project_id = e.project_id AND c.enabled
		JOIN notification_subscriptions s ON s.channel_id = c.id AND s.pipeline_id IS NULL AND 'agent.offline' = ANY(s.events)`, agents)
	return err
}

// Delivery is a claimed queue row with the channel it goes to.
type Delivery struct {
	ID       int64
	Event    string
	RunID    int64 // 0: none
	AgentID  int64 // 0: none
	RefID    int64 // 0: none
	Data     []byte
	Attempts int // claims so far, this one included
	Channel  NotificationChannel
}

// ClaimDelivery claims the due, unfinished delivery that waited longest and that no worker holds,
// until lease, and counts the attempt. ErrNotFound: none.
func ClaimDelivery(ctx context.Context, db DB, lease time.Duration) (Delivery, error) {
	var d Delivery
	var run, agent, ref *int64
	err := db.QueryRow(ctx, `WITH next AS (
			SELECT id FROM notification_deliveries
			WHERE delivered_at IS NULL AND stopped_at IS NULL AND due_at <= now()
				AND (claimed_until IS NULL OR claimed_until < now())
			ORDER BY due_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		UPDATE notification_deliveries d SET claimed_until = now() + make_interval(secs => $1), attempts = d.attempts + 1
		FROM next, notification_channels c LEFT JOIN projects p ON p.id = c.project_id
		WHERE d.id = next.id AND c.id = d.channel_id
		RETURNING d.id, d.event, d.run_id, d.agent_id, d.ref_id, d.data, d.attempts, `+channelCols, lease.Seconds()).
		Scan(append([]any{&d.ID, &d.Event, &run, &agent, &ref, &d.Data, &d.Attempts}, channelDest(&d.Channel)...)...)
	d.RunID, d.AgentID, d.RefID = zero(run), zero(agent), zero(ref)
	return d, one(err)
}

// zero returns *p, 0 for nil.
func zero(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// FinishDelivery marks delivery id as sent.
func FinishDelivery(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "UPDATE notification_deliveries SET delivered_at = now(), claimed_until = NULL WHERE id = $1", id))
}

// RetryDelivery releases delivery id after a failed send with error msg; it is due again after
// after.
func RetryDelivery(ctx context.Context, db DB, id int64, after time.Duration, msg string) error {
	return affected(db.Exec(ctx, `UPDATE notification_deliveries SET claimed_until = NULL, due_at = now() + make_interval(secs => $2),
		last_error = $3, last_error_at = now() WHERE id = $1`, id, after.Seconds(), msg))
}

// StopDelivery gives up delivery id with error msg.
func StopDelivery(ctx context.Context, db DB, id int64, msg string) error {
	return affected(db.Exec(ctx, `UPDATE notification_deliveries SET claimed_until = NULL, stopped_at = now(),
		last_error = $2, last_error_at = now() WHERE id = $1`, id, msg))
}

// PruneDeliveries deletes the deliveries that finished or were given up more than age ago, and
// returns how many.
func PruneDeliveries(ctx context.Context, db DB, age time.Duration) (int64, error) {
	tag, err := db.Exec(ctx, `DELETE FROM notification_deliveries
		WHERE coalesce(delivered_at, stopped_at) < now() - make_interval(secs => $1)`, age.Seconds())
	return tag.RowsAffected(), err
}

// MarkStaleOfflineIDs marks offline every online agent whose last heartbeat is older than timeout
// and returns their ids.
func MarkStaleOfflineIDs(ctx context.Context, db DB, timeout time.Duration) ([]int64, error) {
	rows, err := db.Query(ctx, `UPDATE agents SET online = false, offline_at = now()
		WHERE online AND last_heartbeat_at < now() - make_interval(secs => $1) RETURNING id`, timeout.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
