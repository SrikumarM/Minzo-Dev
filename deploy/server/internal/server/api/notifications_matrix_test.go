// SPDX-License-Identifier: Apache-2.0

package api

import (
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// channel creates a webhook channel of project matrix whose URL the sender refuses to dial, so a
// test send answers at once and sends nothing.
func (f *fixtures) channel() store.NotificationChannel {
	f.agent() // creates project matrix
	c, err := store.CreateChannel(ctx, f.e.pool, store.NotificationChannel{Project: "matrix", Name: "n" + f.next(), Kind: "webhook",
		Format: "json", URLEnc: f.g.sealer.Seal(secrets.NotificationURLPurpose, []byte("https://localhost:9/hook")), Enabled: true})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return c
}

func (f *fixtures) subscription() store.Subscription {
	s, err := store.CreateSubscription(ctx, f.e.pool, store.Subscription{ChannelID: f.channel().ID, Events: []string{store.EventRunFailed}})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return s
}

const matrixNotif = "/api/projects/matrix/notifications/"

// notificationMatrixRows: notifications.view is held wherever connections.view is, notifications.edit
// by the admin only; both are judged in the {p} project.
func notificationMatrixRows() []matrixRow {
	return []matrixRow{
		{"GET", "/api/projects/{p}/notifications/channels", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			return matrixNotif + "channels", nil
		}},
		{"POST", "/api/projects/{p}/notifications/channels", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			return matrixNotif + "channels", map[string]any{"kind": "email", "name": "e" + f.next(), "recipients": []string{"dev@example.com"}}
		}},
		{"PATCH", "/api/projects/{p}/notifications/channels/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "channels/" + itoa(f.channel().ID), map[string]any{"enabled": false}
		}},
		{"DELETE", "/api/projects/{p}/notifications/channels/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "channels/" + itoa(f.channel().ID), nil
		}},
		{"POST", "/api/projects/{p}/notifications/channels/{id}/test", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "channels/" + itoa(f.channel().ID) + "/test", nil
		}},
		{"GET", "/api/projects/{p}/notifications/subscriptions", "yyyynnyn", func(f *fixtures, _ store.User) (string, any) {
			f.agent()
			return matrixNotif + "subscriptions", nil
		}},
		{"POST", "/api/projects/{p}/notifications/subscriptions", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "subscriptions", map[string]any{"channelId": f.channel().ID, "events": []string{"run.failed"}}
		}},
		{"PATCH", "/api/projects/{p}/notifications/subscriptions/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "subscriptions/" + itoa(f.subscription().ID), map[string]any{"events": []string{"run.succeeded"}}
		}},
		{"DELETE", "/api/projects/{p}/notifications/subscriptions/{id}", "ynnnnnnn", func(f *fixtures, _ store.User) (string, any) {
			return matrixNotif + "subscriptions/" + itoa(f.subscription().ID), nil
		}},
	}
}
