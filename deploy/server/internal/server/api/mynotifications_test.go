// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

const tgToken = "123456789:AAEhBOweik6ad9r_QvJXbqK5-fakeTOKEN0"

// TestPersonalNotifications (ADR 0049): a user's own destinations are theirs alone, keep their
// secrets sealed, take the run events only, and send a test like a project channel.
func TestPersonalNotifications(t *testing.T) {
	e, _ := notifEnv(t)
	var seen struct {
		sync.Mutex
		path, body string
	}
	receiver(t, e, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8192)
		n, _ := r.Body.Read(b)
		seen.Lock()
		seen.path, seen.body = r.URL.Path, string(b[:n])
		seen.Unlock()
	})
	alice := e.token(e.user("alice", store.Assignment{Role: "viewer", Project: "platform"}))
	bob := e.token(e.user("bob", store.Assignment{Role: "viewer", Project: "platform"}))
	call := func(tok, method, path string, body any) resp {
		return e.do(req{method: method, path: "/api/me/notifications" + path, bearer: tok, body: body})
	}

	for name, b := range map[string]map[string]any{
		"generic webhook": {"kind": "webhook", "name": "x", "url": hookURL, "events": []string{"run.failed"}},
		"project event":   {"kind": "telegram", "name": "x", "botToken": tgToken, "chatId": "1", "events": []string{"agent.offline"}},
		"no events":       {"kind": "telegram", "name": "x", "botToken": tgToken, "chatId": "1", "events": []string{}},
		"slack elsewhere": {"kind": "slack", "name": "x", "url": hookURL, "events": []string{"run.failed"}},
	} {
		if r := call(alice, "POST", "", b); r.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s", name, r.Code, r.Body.String())
		}
	}
	got := call(alice, "POST", "", map[string]any{"kind": "telegram", "name": "Phone", "botToken": tgToken, "chatId": "42",
		"events": []string{"approval.waiting", "run.failed"}}).want(http.StatusCreated).json()
	id := itoa(int64(got["id"].(float64)))
	if ev := got["events"].([]any); len(ev) != 2 || ev[0] != "run.failed" || got["project"] != "" && got["project"] != nil {
		t.Errorf("created %v", got)
	}
	call(alice, "POST", "", map[string]any{"kind": "telegram", "name": "PHONE", "botToken": tgToken, "chatId": "1",
		"events": []string{"run.failed"}}).want(http.StatusConflict)

	list := call(alice, "GET", "", nil).want(http.StatusOK)
	if strings.Contains(list.Body.String(), "fakeTOKEN") || strings.Contains(list.Body.String(), "api.telegram.org") {
		t.Errorf("the list shows the token: %s", list.Body.String())
	}
	if items := list.json()["items"].([]any); len(items) != 1 {
		t.Errorf("alice's list %v", items)
	}
	if items := call(bob, "GET", "", nil).want(http.StatusOK).json()["items"].([]any); len(items) != 0 {
		t.Errorf("bob sees %v", items)
	}
	for _, c := range []struct{ method, path string }{{"PATCH", "/" + id}, {"DELETE", "/" + id}, {"POST", "/" + id + "/test"}} {
		if r := call(bob, c.method, c.path, map[string]any{}); r.Code != http.StatusNotFound {
			t.Errorf("bob %s %s: %d", c.method, c.path, r.Code)
		}
	}
	// A personal channel is not a project's.
	if r := e.call("PATCH", notifBase+"channels/"+id, map[string]any{"enabled": false}); r.Code != http.StatusNotFound {
		t.Errorf("reached through a project: %d", r.Code)
	}

	call(alice, "PATCH", "/"+id, map[string]any{"events": []string{"run.succeeded"}, "chatId": "@team_alerts"}).want(http.StatusNoContent)
	ch, err := store.ChannelByID(ctx, e.pool, int64(got["id"].(float64)))
	if u, _ := e.sealer.Open(secrets.NotificationURLPurpose, ch.URLEnc); err != nil || ch.ChatID != "@team_alerts" ||
		string(u) != "https://api.telegram.org/bot"+tgToken+"/sendMessage" {
		t.Errorf("stored %+v %q, %v", ch, u, err)
	}
	if ev := call(alice, "GET", "", nil).json()["items"].([]any)[0].(map[string]any)["events"].([]any); len(ev) != 1 || ev[0] != "run.succeeded" {
		t.Errorf("events after PATCH %v", ev)
	}

	r := call(alice, "POST", "/"+id+"/test", nil).want(http.StatusOK).json()
	seen.Lock()
	if r["ok"] != true || seen.path != "/bot"+tgToken+"/sendMessage" || !strings.Contains(seen.body, `"chat_id":"@team_alerts"`) ||
		!strings.Contains(seen.body, "Test notification from AgentHall") {
		t.Errorf("test send %v to %s: %s", r, seen.path, seen.body)
	}
	seen.Unlock()
	for _, row := range e.audits("notification.channel.create") {
		if strings.Contains(toJSON(row.Data), "fakeTOKEN") {
			t.Errorf("audit shows the token: %v", row.Data)
		}
	}
	call(alice, "DELETE", "/"+id, nil).want(http.StatusNoContent)
	call(alice, "DELETE", "/"+id, nil).want(http.StatusNotFound)
}

// TestChatKindsTestSend: every chat kind posts its own message to its URL.
func TestChatKindsTestSend(t *testing.T) {
	e, _ := notifEnv(t)
	var seen struct {
		sync.Mutex
		body string
	}
	receiver(t, e, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8192)
		n, _ := r.Body.Read(b)
		seen.Lock()
		seen.body = string(b[:n])
		seen.Unlock()
	})
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"kind": "slack", "name": "s", "url": "https://hooks.slack.com/services/T/B/x"}, `"attachments"`},
		{map[string]any{"kind": "teams", "name": "t", "url": "https://contoso.webhook.office.com/x"}, `"AdaptiveCard"`},
		{map[string]any{"kind": "discord", "name": "d", "url": "https://discord.com/api/webhooks/1/x"}, `"embeds"`},
		{map[string]any{"kind": "googlechat", "name": "g", "url": "https://chat.googleapis.com/v1/spaces/A/messages"}, `"text":"ℹ️ *Test`},
		{map[string]any{"kind": "telegram", "name": "tg", "botToken": tgToken, "chatId": "5"}, `"parse_mode":"HTML"`},
	} {
		ch := e.call("POST", notifBase+"channels", c.body).want(http.StatusCreated).json()
		r := e.call("POST", notifBase+"channels/"+itoa(int64(ch["id"].(float64)))+"/test", nil).want(http.StatusOK).json()
		seen.Lock()
		if r["ok"] != true || !strings.Contains(seen.body, c.want) {
			t.Errorf("%s: %v, receiver got %s", c.body["kind"], r, seen.body)
		}
		seen.Unlock()
	}
}
