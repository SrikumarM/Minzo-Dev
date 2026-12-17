// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// notificationRoutes declares the notification routes of a project (ADR 0036, docs/api/rest.md).
func (s *Server) notificationRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Project}, h: h}
	}
	const base = "/api/projects/{p}/notifications/"
	return []route{
		r("GET", base+"channels", rbac.NotificationsView, s.notificationChannels),
		critical("notification.save", r("POST", base+"channels", rbac.NotificationsEdit, s.createNotificationChannel)),
		critical("notification.save", r("PATCH", base+"channels/{id}", rbac.NotificationsEdit, s.updateNotificationChannel)),
		critical("notification.delete", r("DELETE", base+"channels/{id}", rbac.NotificationsEdit, s.deleteNotificationChannel)),
		r("POST", base+"channels/{id}/test", rbac.NotificationsEdit, s.testNotificationChannel),
		r("GET", base+"subscriptions", rbac.NotificationsView, s.notificationSubscriptions),
		critical("notification.save", r("POST", base+"subscriptions", rbac.NotificationsEdit, s.createNotificationSubscription)),
		critical("notification.save", r("PATCH", base+"subscriptions/{id}", rbac.NotificationsEdit, s.updateNotificationSubscription)),
		critical("notification.delete", r("DELETE", base+"subscriptions/{id}", rbac.NotificationsEdit, s.deleteNotificationSubscription)),
	}
}

type deliveryStateJSON struct {
	Pending int     `json:"pending"`   // deliveries waiting to be sent or retried
	LastOK  *bool   `json:"lastOk"`    // whether the newest finished delivery was sent; null: none yet
	LastAt  *string `json:"lastAt"`    // when it finished
	Error   *string `json:"lastError"` // why it was given up
	ErrorAt *string `json:"lastErrorAt,omitempty"`
}

// channelJSON is a channel without its webhook URL, which is write-only: urlSet says it is stored.
type channelJSON struct {
	ID         int64             `json:"id"`
	Project    string            `json:"project"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	URLSet     *bool             `json:"urlSet,omitempty"`
	ChatID     string            `json:"chatId,omitempty"`
	Recipients []string          `json:"recipients,omitempty"`
	Events     []string          `json:"events,omitempty"` // a personal channel's events
	Enabled    bool              `json:"enabled"`
	CreatedAt  string            `json:"createdAt"`
	Delivery   deliveryStateJSON `json:"delivery"`
}

func toChannel(c store.NotificationChannel) channelJSON {
	out := channelJSON{ID: c.ID, Project: c.Project, Name: c.Name, Kind: c.Kind, ChatID: c.ChatID, Recipients: c.Recipients,
		Enabled: c.Enabled, CreatedAt: ts(c.CreatedAt)}
	if c.Kind != notify.KindEmail {
		set := true
		out.URLSet = &set
	}
	out.Delivery = deliveryStateJSON{Pending: c.Pending, LastOK: c.LastOK, LastAt: optTS(c.LastAt), ErrorAt: optTS(c.LastErrorAt)}
	if c.LastError != "" {
		out.Delivery.Error = &c.LastError
	}
	return out
}

// notificationChannels lists the channels of the project.
func (s *Server) notificationChannels(c *call) error {
	cs, err := store.ListChannels(c.ctx(), s.pool, c.r.PathValue("p"))
	if err != nil {
		return err
	}
	items := make([]channelJSON, len(cs))
	for i, ch := range cs {
		items[i] = toChannel(ch)
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": items, "emailConfigured": s.opts.Notifier.EmailConfigured(c.ctx())})
	return nil
}

// channelFields are what a create sets and an edit may change. An omitted field keeps its value;
// url and botToken are write-only.
type channelFields struct {
	Name       *string
	URL        *string
	BotToken   *string
	ChatID     *string
	Recipients *[]string
	Enabled    *bool
}

// apply checks b against ch and writes it over ch, sealing the URL. It returns the audit data;
// the URL and the bot token are audited as "***".
func (s *Server) applyChannel(ch *store.NotificationChannel, b channelFields) (map[string]any, error) {
	data := map[string]any{"project": ch.Project}
	if b.Name != nil {
		ch.Name, data["name"] = *b.Name, *b.Name
	}
	if n := utf8.RuneCountInString(ch.Name); n < 1 || n > 100 {
		return nil, badRequest("name must be 1 to 100 characters")
	}
	if b.Enabled != nil {
		ch.Enabled, data["enabled"] = *b.Enabled, *b.Enabled
	}
	if ch.Kind == notify.KindEmail {
		if b.URL != nil || b.BotToken != nil || b.ChatID != nil {
			return nil, badRequest("url, botToken and chatId do not exist on email channels")
		}
		if b.Recipients != nil {
			rs, err := checkRecipients(*b.Recipients)
			if err != nil {
				return nil, err
			}
			ch.Recipients, data["recipients"] = rs, rs
		}
		if len(ch.Recipients) == 0 {
			return nil, badRequest("recipients needs 1 to 20 email addresses")
		}
		return data, nil
	}
	if b.Recipients != nil {
		return nil, badRequest("recipients exist on email channels only")
	}
	if ch.Kind == notify.KindTelegram {
		if b.URL != nil {
			return nil, badRequest("a telegram channel takes botToken and chatId, not url")
		}
		if b.ChatID != nil {
			if err := notify.CheckChatID(*b.ChatID); err != nil {
				return nil, badRequest("%v", err)
			}
			ch.ChatID, data["chatId"] = *b.ChatID, *b.ChatID
		}
		if b.BotToken != nil {
			u, err := notify.TelegramURL(*b.BotToken)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			ch.URLEnc, data["botToken"] = s.opts.Sealer.Seal(secrets.NotificationURLPurpose, []byte(u)), "***"
		}
		switch {
		case ch.ChatID == "":
			return nil, badRequest("chatId is required")
		case len(ch.URLEnc) == 0:
			return nil, badRequest("botToken is required")
		}
		return data, nil
	}
	if b.BotToken != nil || b.ChatID != nil {
		return nil, badRequest("botToken and chatId exist on telegram channels only")
	}
	if b.URL != nil {
		if _, err := notify.CheckChannelURL(ch.Kind, *b.URL); err != nil {
			return nil, badRequest("%v", err)
		}
		ch.URLEnc, data["url"] = s.opts.Sealer.Seal(secrets.NotificationURLPurpose, []byte(*b.URL)), "***"
	}
	if len(ch.URLEnc) == 0 {
		return nil, badRequest("url is required")
	}
	return data, nil
}

// checkRecipients returns rs trimmed and without repeats; each must be a plain address.
func checkRecipients(rs []string) ([]string, error) {
	var out []string
	for _, r := range rs {
		r = strings.TrimSpace(r)
		a, err := mail.ParseAddress(r)
		if err != nil || a.Address != r || len(r) > 254 {
			return nil, badRequest("%q is not an email address", r)
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, r) }) {
			out = append(out, r)
		}
	}
	if len(out) < 1 || len(out) > 20 {
		return nil, badRequest("recipients needs 1 to 20 email addresses")
	}
	return out, nil
}

func (s *Server) createNotificationChannel(c *call) error {
	var b struct {
		Kind string
		channelFields
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if !slices.Contains(notify.Kinds, b.Kind) {
		return badRequest("kind must be one of %s", strings.Join(notify.Kinds, ", "))
	}
	ch := store.NotificationChannel{Project: c.r.PathValue("p"), Kind: b.Kind, Enabled: true, CreatedBy: &c.p.User.ID}
	data, err := s.applyChannel(&ch, b.channelFields)
	if err != nil {
		return err
	}
	data["kind"], data["name"] = ch.Kind, ch.Name
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		ch, err = store.CreateChannel(c.ctx(), tx, ch)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("channel %q exists in project %q", ch.Name, ch.Project)
		case err != nil:
			return err
		}
		return c.audit(tx, "notification.channel.create", "notification_channel", itoa(ch.ID), data)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toChannel(ch))
	return nil
}

// pathChannel loads the {id} channel and checks that it belongs to the {p} project.
func (s *Server) pathChannel(c *call) (store.NotificationChannel, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.NotificationChannel{}, notFound("channel")
	}
	ch, err := store.ChannelByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && ch.Project != c.r.PathValue("p") {
		return ch, notFound("channel")
	}
	return ch, err
}

// channelView is what the audit log compares of a channel; its address is sealed and stays out.
func channelView(ch store.NotificationChannel) map[string]any {
	return map[string]any{"name": ch.Name, "enabled": ch.Enabled, "recipients": ch.Recipients, "chatId": ch.ChatID}
}

func (s *Server) updateNotificationChannel(c *call) error {
	var b channelFields
	if err := decode(c, &b); err != nil {
		return err
	}
	ch, err := s.pathChannel(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		var err error
		if ch, err = store.LockChannel(c.ctx(), tx, ch.ID); err != nil {
			return err
		}
		old := channelView(ch)
		data, err := s.applyChannel(&ch, b)
		if err != nil {
			return err
		}
		data["name"] = ch.Name
		if err := store.UpdateChannel(c.ctx(), tx, ch); err != nil {
			return err
		}
		return c.audit(tx, "notification.channel.update", "notification_channel", itoa(ch.ID), changed(data, old, channelView(ch)))
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFound("channel")
	case errors.Is(err, store.ErrConflict):
		return conflictErr("channel %q exists in project %q", ch.Name, ch.Project)
	case err != nil:
		return err
	}
	cs, err := store.ListChannels(c.ctx(), s.pool, ch.Project)
	if err != nil {
		return err
	}
	for _, x := range cs {
		if x.ID == ch.ID {
			writeJSON(c.w, http.StatusOK, toChannel(x))
			return nil
		}
	}
	return notFound("channel")
}

func (s *Server) deleteNotificationChannel(c *call) error {
	ch, err := s.pathChannel(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteChannel(c.ctx(), tx, ch.ID); err != nil {
			return err
		}
		return c.audit(tx, "notification.channel.delete", "notification_channel", itoa(ch.ID),
			map[string]any{"project": ch.Project, "name": ch.Name, "kind": ch.Kind})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("channel")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// testsPerMinute bounds the test sends of one user, so the endpoint is not a way to flood a receiver.
const testsPerMinute = 10

// testNotificationChannel sends a test message to the channel now and answers with the result:
// 200 {"ok": true} or {"ok": false, "error": why}.
func (s *Server) testNotificationChannel(c *call) error {
	ch, err := s.pathChannel(c)
	if err != nil {
		return err
	}
	return s.sendTest(c, ch)
}

// sendTest sends a test message to ch now and answers with the result.
func (s *Server) sendTest(c *call, ch store.NotificationChannel) error {
	if n, err := store.RecordAttempt(c.ctx(), s.pool, "notifytest:"+itoa(c.p.User.ID)); err != nil {
		return err
	} else if n > testsPerMinute {
		return errRateLimited
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 30*time.Second)
	defer cancel()
	e := notify.Event{Kind: notify.EventTest, Time: time.Now().UTC(), Project: ch.Project, URL: strings.TrimSuffix(s.opts.PublicURL, "/")}
	sendErr := s.opts.Notifier.Send(ctx, ch, e)
	out := map[string]any{"ok": sendErr == nil}
	data := map[string]any{"project": ch.Project, "name": ch.Name, "ok": sendErr == nil}
	if sendErr != nil {
		var se *notify.SendError
		if errors.As(sendErr, &se) {
			out["error"] = se.Msg
		} else {
			out["error"] = "the test message could not be sent"
		}
		data["error"] = out["error"]
	}
	if err := c.audit(s.pool, "notification.channel.test", "notification_channel", itoa(ch.ID), data); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// subscriptionJSON is a subscription: PipelineID null is the whole project.
type subscriptionJSON struct {
	ID         int64    `json:"id"`
	ChannelID  int64    `json:"channelId"`
	PipelineID *int64   `json:"pipelineId"`
	Pipeline   string   `json:"pipeline,omitempty"`
	Events     []string `json:"events"`
	CreatedAt  string   `json:"createdAt"`
}

func toSubscription(s store.Subscription) subscriptionJSON {
	return subscriptionJSON{ID: s.ID, ChannelID: s.ChannelID, PipelineID: s.PipelineID, Pipeline: s.Pipeline, Events: s.Events,
		CreatedAt: ts(s.CreatedAt)}
}

func (s *Server) notificationSubscriptions(c *call) error {
	subs, err := store.ListSubscriptions(c.ctx(), s.pool, c.r.PathValue("p"))
	if err != nil {
		return err
	}
	items := make([]subscriptionJSON, len(subs))
	for i, x := range subs {
		items[i] = toSubscription(x)
	}
	writeJSON(c.w, http.StatusOK, list{Items: items})
	return nil
}

// checkEvents returns events without repeats, in the order of known, when each is one of known.
func checkEvents(events, known []string) ([]string, error) {
	var out []string
	for _, e := range known {
		if slices.Contains(events, e) {
			out = append(out, e)
		}
	}
	if len(out) == 0 || len(out) != len(slices.Compact(slices.Sorted(slices.Values(events)))) {
		return nil, badRequest("events must name one or more of %s", strings.Join(known, ", "))
	}
	return out, nil
}

// checkSubscription is checkEvents for a subscription, of one pipeline or of the whole project.
func checkSubscription(events []string, pipeline bool) ([]string, error) {
	out, err := checkEvents(events, store.NotificationEvents)
	if err == nil && pipeline && slices.Contains(out, store.EventAgentOffline) {
		return nil, badRequest("agent.offline applies to the whole project, not to one pipeline")
	}
	return out, err
}

func (s *Server) createNotificationSubscription(c *call) error {
	var b struct {
		ChannelID  int64
		PipelineID *int64
		Events     []string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	project := c.r.PathValue("p")
	events, err := checkSubscription(b.Events, b.PipelineID != nil)
	if err != nil {
		return err
	}
	ch, err := store.ChannelByID(c.ctx(), s.pool, b.ChannelID)
	if errors.Is(err, store.ErrNotFound) || err == nil && ch.Project != project {
		return unprocessable(nil, "channelId names no channel of project %q", project)
	}
	if err != nil {
		return err
	}
	sub := store.Subscription{ChannelID: ch.ID, PipelineID: b.PipelineID, Events: events}
	if b.PipelineID != nil {
		p, err := store.PipelineByID(c.ctx(), s.pool, *b.PipelineID)
		if errors.Is(err, store.ErrNotFound) || err == nil && p.Project != project {
			return unprocessable(nil, "pipelineId names no pipeline of project %q", project)
		}
		if err != nil {
			return err
		}
		sub.Pipeline = p.Name
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		var err error
		if sub, err = store.CreateSubscription(c.ctx(), tx, sub); errors.Is(err, store.ErrConflict) {
			return conflictErr("channel %q already has a subscription for that scope; change its events instead", ch.Name)
		} else if err != nil {
			return err
		}
		return c.audit(tx, "notification.subscription.create", "notification_subscription", itoa(sub.ID),
			map[string]any{"project": project, "channel": ch.Name, "pipeline": sub.Pipeline, "events": events})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, toSubscription(sub))
	return nil
}

// pathSubscription loads the {id} subscription and checks that it belongs to the {p} project.
func (s *Server) pathSubscription(c *call) (store.Subscription, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Subscription{}, notFound("subscription")
	}
	sub, project, err := store.SubscriptionByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && project != c.r.PathValue("p") {
		return sub, notFound("subscription")
	}
	return sub, err
}

func (s *Server) updateNotificationSubscription(c *call) error {
	var b struct{ Events []string }
	if err := decode(c, &b); err != nil {
		return err
	}
	sub, err := s.pathSubscription(c)
	if err != nil {
		return err
	}
	events, err := checkSubscription(b.Events, sub.PipelineID != nil)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.UpdateSubscription(c.ctx(), tx, sub.ID, events); err != nil {
			return err
		}
		return c.audit(tx, "notification.subscription.update", "notification_subscription", itoa(sub.ID),
			changed(map[string]any{"project": c.r.PathValue("p"), "events": events}, map[string]any{"events": sub.Events}, map[string]any{"events": events}))
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("subscription")
	}
	if err != nil {
		return err
	}
	sub.Events = events
	writeJSON(c.w, http.StatusOK, toSubscription(sub))
	return nil
}

func (s *Server) deleteNotificationSubscription(c *call) error {
	sub, err := s.pathSubscription(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteSubscription(c.ctx(), tx, sub.ID); err != nil {
			return err
		}
		return c.audit(tx, "notification.subscription.delete", "notification_subscription", itoa(sub.ID),
			map[string]any{"project": c.r.PathValue("p"), "pipeline": sub.Pipeline, "events": sub.Events})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("subscription")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
