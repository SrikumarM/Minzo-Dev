// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// Personal notifications (ADR 0049): a user's own destinations, each with the events it gets of the
// runs that user queued. They go through the project channels' queue, retries and history.

// personalEvents are the events a personal channel may get: those of a run, not of a project.
// shortcut: approval.waiting goes to the run's requester, not its approvers, whom the check resolves only at
// decision time; resolve them at enqueue time when approvers ask for it (TD-281)
var personalEvents = []string{store.EventRunFailed, store.EventRunSucceeded, store.EventApprovalWaiting}

// maxPersonalChannels bounds the destinations of one user.
const maxPersonalChannels = 10

func (s *Server) myNotificationRoutes() []route {
	r := func(method, pattern string, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: rbac.Authenticated}, h: h}
	}
	return []route{
		r("GET", "/api/me/notifications", s.myNotifications),
		r("POST", "/api/me/notifications", s.createMyNotification),
		r("PATCH", "/api/me/notifications/{id}", s.updateMyNotification),
		r("DELETE", "/api/me/notifications/{id}", s.deleteMyNotification),
		r("POST", "/api/me/notifications/{id}/test", s.testMyNotification),
	}
}

// checkPersonalEvents returns events in catalogue order when each is a personal event.
func checkPersonalEvents(events []string) ([]string, error) {
	var out []string
	for _, e := range personalEvents {
		if slices.Contains(events, e) {
			out = append(out, e)
		}
	}
	if len(out) == 0 || len(out) != len(slices.Compact(slices.Sorted(slices.Values(events)))) {
		return nil, badRequest("events must name one or more of %s", strings.Join(personalEvents, ", "))
	}
	return out, nil
}

func (s *Server) myNotifications(c *call) error {
	cs, err := store.ListUserChannels(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	events, err := store.UserChannelEvents(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	items := make([]channelJSON, len(cs))
	for i, ch := range cs {
		items[i] = toChannel(ch)
		items[i].Events = nonNilStrings(events[ch.ID])
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": items, "emailConfigured": s.opts.Notifier.EmailConfigured(c.ctx()),
		"events": personalEvents})
	return nil
}

func (s *Server) createMyNotification(c *call) error {
	var b struct {
		Kind   string
		Events []string
		channelFields
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	// A generic webhook is left out: any user may add a personal destination, and a webhook may
	// name any host of the server's network (TD-248).
	if b.Kind == notify.KindWebhook || !slices.Contains(notify.Kinds, b.Kind) {
		return badRequest("kind must be one of email, slack, teams, discord, googlechat, telegram")
	}
	events, err := checkPersonalEvents(b.Events)
	if err != nil {
		return err
	}
	cs, err := store.ListUserChannels(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	if len(cs) >= maxPersonalChannels {
		return badRequest("a user has at most %d notification destinations", maxPersonalChannels)
	}
	ch := store.NotificationChannel{UserID: &c.p.User.ID, Kind: b.Kind, Enabled: true, CreatedBy: &c.p.User.ID}
	data, err := s.applyChannel(&ch, b.channelFields)
	if err != nil {
		return err
	}
	delete(data, "project")
	data["personal"], data["kind"], data["name"], data["events"] = true, ch.Kind, ch.Name, events
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if ch, err = store.CreateChannel(c.ctx(), tx, ch); errors.Is(err, store.ErrConflict) {
			return conflictErr("you already have a destination named %q", ch.Name)
		} else if err != nil {
			return err
		}
		if err := store.SetChannelEvents(c.ctx(), tx, ch.ID, events); err != nil {
			return err
		}
		return c.audit(tx, "notification.channel.create", "notification_channel", itoa(ch.ID), data)
	})
	if err != nil {
		return err
	}
	out := toChannel(ch)
	out.Events = events
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// pathMyChannel loads the {id} channel and checks that it is a personal channel of the caller.
func (s *Server) pathMyChannel(c *call) (store.NotificationChannel, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.NotificationChannel{}, notFound("destination")
	}
	ch, err := store.ChannelByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && (ch.UserID == nil || *ch.UserID != c.p.User.ID) {
		return ch, notFound("destination")
	}
	return ch, err
}

func (s *Server) updateMyNotification(c *call) error {
	var b struct {
		Events *[]string
		channelFields
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	ch, err := s.pathMyChannel(c)
	if err != nil {
		return err
	}
	old := channelView(ch)
	data, err := s.applyChannel(&ch, b.channelFields)
	if err != nil {
		return err
	}
	delete(data, "project")
	data["personal"], data["name"] = true, ch.Name
	now := channelView(ch)
	var events []string
	if b.Events != nil {
		if events, err = checkPersonalEvents(*b.Events); err != nil {
			return err
		}
		data["events"] = events
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.UpdateChannel(c.ctx(), tx, ch); err != nil {
			return err
		}
		if events != nil {
			was, err := store.UserChannelEvents(c.ctx(), tx, c.p.User.ID)
			if err != nil {
				return err
			}
			slices.Sort(was[ch.ID])
			old["events"], now["events"] = was[ch.ID], slices.Sorted(slices.Values(events))
			if err := store.SetChannelEvents(c.ctx(), tx, ch.ID, events); err != nil {
				return err
			}
		}
		return c.audit(tx, "notification.channel.update", "notification_channel", itoa(ch.ID), changed(data, old, now))
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFound("destination")
	case errors.Is(err, store.ErrConflict):
		return conflictErr("you already have a destination named %q", ch.Name)
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) deleteMyNotification(c *call) error {
	ch, err := s.pathMyChannel(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteChannel(c.ctx(), tx, ch.ID); err != nil {
			return err
		}
		return c.audit(tx, "notification.channel.delete", "notification_channel", itoa(ch.ID),
			map[string]any{"personal": true, "name": ch.Name, "kind": ch.Kind})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("destination")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) testMyNotification(c *call) error {
	ch, err := s.pathMyChannel(c)
	if err != nil {
		return err
	}
	return s.sendTest(c, ch)
}
