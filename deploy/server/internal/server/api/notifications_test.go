// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/server/notify"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

const (
	hookURL   = "https://hooks.example.test/services/T0/B0/xoxb-very-secret"
	notifBase = "/api/projects/platform/notifications/"
)

// notifEnv is a gitEnv with project platform, pipeline app, and a project other with its own.
func notifEnv(t *testing.T) (*gitEnv, store.Pipeline) {
	t.Helper()
	e := newGitEnv(t, "")
	c := e.connection("repos", "generic-git", nil)
	repo, err := store.UpsertRepository(ctx, e.pool, int64(c["id"].(float64)), "team/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	store.CreateProject(ctx, e.pool, "other")
	return e, p
}

func (e *gitEnv) webhook(name string, extra map[string]any) map[string]any {
	e.t.Helper()
	b := map[string]any{"kind": "webhook", "name": name, "url": hookURL}
	for k, v := range extra {
		b[k] = v
	}
	return e.call("POST", notifBase+"channels", b).want(http.StatusCreated).json()
}

// TestNotificationSecretsNeverReturned: the webhook URL is sealed, shown as urlSet only, audited as ***.
func TestNotificationSecretsNeverReturned(t *testing.T) {
	e, _ := notifEnv(t)
	got := e.webhook("Chat", nil)
	id := int64(got["id"].(float64))
	if got["urlSet"] != true || got["url"] != nil || got["kind"] != "webhook" || got["enabled"] != true || got["project"] != "platform" {
		t.Fatalf("channel %v", got)
	}
	patched := e.call("PATCH", notifBase+"channels/"+itoa(id), map[string]any{"name": "Chat2"}).want(http.StatusOK)
	list := e.call("GET", notifBase+"channels", nil).want(http.StatusOK)
	for _, body := range []string{patched.Body.String(), list.Body.String()} {
		for _, leak := range []string{"xoxb-very-secret", "hooks.example.test", `"url"`} {
			if strings.Contains(body, leak) {
				t.Errorf("response shows %s: %s", leak, body)
			}
		}
	}
	if items := list.json()["items"].([]any); len(items) != 1 || items[0].(map[string]any)["name"] != "Chat2" || list.json()["emailConfigured"] != false {
		t.Errorf("list %s", list.Body.String())
	}
	ch, err := store.ChannelByID(ctx, e.pool, id)
	if err != nil || strings.Contains(string(ch.URLEnc), "xoxb") {
		t.Fatalf("the URL is stored in plain text: %v", err)
	}
	if u, err := e.sealer.Open(secrets.NotificationURLPurpose, ch.URLEnc); err != nil || string(u) != hookURL {
		t.Fatalf("stored URL %q, %v", u, err)
	}
	// An edit that does not name the URL keeps it; one that does replaces it.
	e.call("PATCH", notifBase+"channels/"+itoa(id), map[string]any{"url": "https://hooks.example.test/other"}).want(http.StatusOK)
	ch, _ = store.ChannelByID(ctx, e.pool, id)
	if u, _ := e.sealer.Open(secrets.NotificationURLPurpose, ch.URLEnc); string(u) != "https://hooks.example.test/other" {
		t.Errorf("replaced URL %q", u)
	}
	for _, action := range []string{"notification.channel.create", "notification.channel.update"} {
		a := e.audits(action)
		if len(a) == 0 {
			t.Fatalf("no %s audit row", action)
		}
		for _, row := range a {
			if strings.Contains(strings.ToLower(toJSON(row.Data)), "xoxb") || strings.Contains(toJSON(row.Data), "hooks.example") {
				t.Errorf("%s audit shows the URL: %v", action, row.Data)
			}
		}
	}
	if a := e.audits("notification.channel.create"); a[0].Data["url"] != "***" {
		t.Errorf("create audit %v", a[0].Data)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestNotificationChannelRules(t *testing.T) {
	e, _ := notifEnv(t)
	e.webhook("Chat", nil)
	post := func(b map[string]any) resp { return e.call("POST", notifBase+"channels", b) }
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"same name in another case": {map[string]any{"kind": "webhook", "name": "chat", "url": hookURL}, 409},
		"no kind":                   {map[string]any{"name": "x", "url": hookURL}, 400},
		"http url":                  {map[string]any{"kind": "webhook", "name": "x", "url": "http://hooks.example.test/x"}, 400},
		"url with user info":        {map[string]any{"kind": "webhook", "name": "x", "url": "https://u:p@hooks.example.test/x"}, 400},
		"loopback url":              {map[string]any{"kind": "webhook", "name": "x", "url": "https://127.0.0.1/x"}, 400},
		"metadata url":              {map[string]any{"kind": "webhook", "name": "x", "url": "https://169.254.169.254/latest"}, 400},
		"no url":                    {map[string]any{"kind": "webhook", "name": "x"}, 400},
		"unknown kind":              {map[string]any{"kind": "pager", "name": "x", "url": hookURL}, 400},
		"slack on another host":     {map[string]any{"kind": "slack", "name": "x", "url": hookURL}, 400},
		"teams look-alike host":     {map[string]any{"kind": "teams", "name": "x", "url": "https://evilwebhook.office.com/x"}, 400},
		"discord on another host":   {map[string]any{"kind": "discord", "name": "x", "url": "https://discord.gg/x"}, 400},
		"google chat elsewhere":     {map[string]any{"kind": "googlechat", "name": "x", "url": "https://chat.example.test/x"}, 400},
		"telegram with a url":       {map[string]any{"kind": "telegram", "name": "x", "url": hookURL, "chatId": "1"}, 400},
		"telegram bad token":        {map[string]any{"kind": "telegram", "name": "x", "botToken": "1:abc/../x", "chatId": "1"}, 400},
		"telegram without chat":     {map[string]any{"kind": "telegram", "name": "x", "botToken": tgToken}, 400},
		"chat id on slack":          {map[string]any{"kind": "slack", "name": "x", "url": "https://hooks.slack.com/services/a", "chatId": "1"}, 400},
		"ok slack":                  {map[string]any{"kind": "slack", "name": "Slack", "url": "https://hooks.slack.com/services/T0/B0/x"}, 201},
		"ok teams":                  {map[string]any{"kind": "teams", "name": "Teams", "url": "https://contoso.webhook.office.com/webhookb2/x"}, 201},
		"ok discord":                {map[string]any{"kind": "discord", "name": "Discord", "url": "https://discord.com/api/webhooks/1/x"}, 201},
		"ok google chat":            {map[string]any{"kind": "googlechat", "name": "GChat", "url": "https://chat.googleapis.com/v1/spaces/A/messages?key=k"}, 201},
		"ok telegram":               {map[string]any{"kind": "telegram", "name": "Telegram", "botToken": tgToken, "chatId": "-100123"}, 201},
		"recipients on a webhook":   {map[string]any{"kind": "webhook", "name": "x", "url": hookURL, "recipients": []string{"a@example.com"}}, 400},
		"unknown field":             {map[string]any{"kind": "webhook", "name": "x", "url": hookURL, "token": "t"}, 400},
		"long name":                 {map[string]any{"kind": "webhook", "name": strings.Repeat("n", 101), "url": hookURL}, 400},
		"email without recipients":  {map[string]any{"kind": "email", "name": "x"}, 400},
		"email with a url":          {map[string]any{"kind": "email", "name": "x", "recipients": []string{"a@example.com"}, "url": hookURL}, 400},
		"email with a chat id":      {map[string]any{"kind": "email", "name": "x", "recipients": []string{"a@example.com"}, "chatId": "1"}, 400},
		"not an address":            {map[string]any{"kind": "email", "name": "x", "recipients": []string{"not-an-address"}}, 400},
		"a name and address":        {map[string]any{"kind": "email", "name": "x", "recipients": []string{"Dev <dev@example.com>"}}, 400},
		"an address with a newline": {map[string]any{"kind": "email", "name": "x", "recipients": []string{"a@example.com\r\nBcc: b@example.com"}}, 400},
		"ok email":                  {map[string]any{"kind": "email", "name": "Mail", "recipients": []string{"dev@example.com", "DEV@example.com", "ops@example.com"}}, 201},
	} {
		if got := post(c.body); got.Code != c.want {
			t.Errorf("%s: status %d, want %d: %s", name, got.Code, c.want, got.Body.String())
		}
	}
	var mail map[string]any
	for _, it := range e.call("GET", notifBase+"channels", nil).json()["items"].([]any) {
		if m := it.(map[string]any); m["name"] == "Mail" {
			mail = m
		}
		if m := it.(map[string]any); m["name"] == "Telegram" && (m["chatId"] != "-100123" || m["urlSet"] != true || strings.Contains(toJSON(m), "AAE")) {
			t.Errorf("telegram channel %v", m)
		}
	}
	if r := mail["recipients"].([]any); len(r) != 2 || mail["urlSet"] != nil {
		t.Errorf("email channel %v: recipients are kept once, in order, and shown", mail)
	}
	id := itoa(int64(mail["id"].(float64)))
	for _, b := range []map[string]any{{"url": hookURL}, {"botToken": "1:x"}, {"recipients": []string{}}} {
		if got := e.call("PATCH", notifBase+"channels/"+id, b); got.Code != http.StatusBadRequest {
			t.Errorf("PATCH email channel with %v: %d", b, got.Code)
		}
	}
	e.call("PATCH", notifBase+"channels/"+id, map[string]any{"enabled": false, "recipients": []string{"ops@example.com"}}).want(http.StatusOK)
	e.call("PATCH", notifBase+"channels/999", map[string]any{"enabled": false}).want(http.StatusNotFound)
	e.call("DELETE", notifBase+"channels/"+id, nil).want(http.StatusNoContent)
	e.call("DELETE", notifBase+"channels/"+id, nil).want(http.StatusNotFound)
	if a := e.audits("notification.channel.delete"); len(a) != 1 || a[0].Data["name"] != "Mail" {
		t.Errorf("delete audit %+v", a)
	}
}

// TestNotificationScopedToProject: a channel is reached through its own project's path only.
func TestNotificationScopedToProject(t *testing.T) {
	e, _ := notifEnv(t)
	other := e.call("POST", "/api/projects/other/notifications/channels",
		map[string]any{"kind": "webhook", "name": "Chat", "url": hookURL}).want(http.StatusCreated).json()
	id := itoa(int64(other["id"].(float64)))
	e.call("GET", notifBase+"channels", nil).want(http.StatusOK)
	if items := e.call("GET", notifBase+"channels", nil).json()["items"].([]any); len(items) != 0 {
		t.Errorf("project platform lists %v", items)
	}
	for _, c := range []struct{ method, path string }{{"PATCH", "channels/" + id}, {"DELETE", "channels/" + id}, {"POST", "channels/" + id + "/test"}} {
		if got := e.call(c.method, notifBase+c.path, map[string]any{}); got.Code != http.StatusNotFound {
			t.Errorf("%s %s through project platform: %d", c.method, c.path, got.Code)
		}
	}
	e.call("POST", notifBase+"subscriptions", map[string]any{"channelId": other["id"], "events": []string{"run.failed"}}).want(http.StatusUnprocessableEntity)
}

func TestNotificationSubscriptions(t *testing.T) {
	e, p := notifEnv(t)
	ch := e.webhook("Chat", nil)
	cid := ch["id"]
	sub := func(b map[string]any) resp { return e.call("POST", notifBase+"subscriptions", b) }
	got := sub(map[string]any{"channelId": cid, "events": []string{"run.succeeded", "run.failed", "agent.offline", "run.failed"}}).want(http.StatusCreated).json()
	if ev := got["events"].([]any); len(ev) != 3 || ev[0] != "run.failed" || ev[1] != "run.succeeded" || ev[2] != "agent.offline" || got["pipelineId"] != nil {
		t.Fatalf("subscription %v", got)
	}
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"same scope again":   {map[string]any{"channelId": cid, "events": []string{"run.failed"}}, 409},
		"no events":          {map[string]any{"channelId": cid, "pipelineId": p.ID, "events": []string{}}, 400},
		"unknown event":      {map[string]any{"channelId": cid, "pipelineId": p.ID, "events": []string{"run.exploded"}}, 400},
		"agent on pipeline":  {map[string]any{"channelId": cid, "pipelineId": p.ID, "events": []string{"agent.offline"}}, 400},
		"unknown channel":    {map[string]any{"channelId": 999, "events": []string{"run.failed"}}, 422},
		"unknown pipeline":   {map[string]any{"channelId": cid, "pipelineId": 999, "events": []string{"run.failed"}}, 422},
		"pipeline scoped ok": {map[string]any{"channelId": cid, "pipelineId": p.ID, "events": []string{"run.failed", "approval.waiting", "deployment.finished"}}, 201},
	} {
		if r := sub(c.body); r.Code != c.want {
			t.Errorf("%s: status %d, want %d: %s", name, r.Code, c.want, r.Body.String())
		}
	}
	items := e.call("GET", notifBase+"subscriptions", nil).want(http.StatusOK).json()["items"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["pipeline"] != "app" {
		t.Fatalf("subscriptions %v", items)
	}
	id := itoa(int64(items[1].(map[string]any)["id"].(float64)))
	e.call("PATCH", notifBase+"subscriptions/"+id, map[string]any{"events": []string{"agent.offline"}}).want(http.StatusBadRequest)
	e.call("PATCH", notifBase+"subscriptions/"+id, map[string]any{"events": []string{"run.succeeded"}}).want(http.StatusOK)
	e.call("DELETE", notifBase+"subscriptions/"+id, nil).want(http.StatusNoContent)
	e.call("DELETE", notifBase+"subscriptions/"+id, nil).want(http.StatusNotFound)
	for _, a := range []string{"notification.subscription.create", "notification.subscription.update", "notification.subscription.delete"} {
		if len(e.audits(a)) == 0 {
			t.Errorf("no %s audit row", a)
		}
	}
	// The channel's delete takes its subscriptions along.
	e.call("DELETE", notifBase+"channels/"+itoa(int64(cid.(float64))), nil).want(http.StatusNoContent)
	if items := e.call("GET", notifBase+"subscriptions", nil).json()["items"].([]any); len(items) != 0 {
		t.Errorf("subscriptions %v outlive their channel", items)
	}
}

// receiver is a webhook receiver the API's sender reaches whatever host a URL names.
func receiver(t *testing.T, e *gitEnv, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}}}
	n := notify.NewSender(e.sealer, notify.SMTP{})
	n.UseClient(hc)
	e.s.opts.Notifier = n
}

func TestNotificationTestSend(t *testing.T) {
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
		if strings.Contains(r.URL.Path, "refuse") {
			http.Error(w, "invalid_payload for "+r.URL.Path, http.StatusBadRequest)
		}
	})
	ok := e.webhook("Chat", nil)
	got := e.call("POST", notifBase+"channels/"+itoa(int64(ok["id"].(float64)))+"/test", nil).want(http.StatusOK).json()
	if got["ok"] != true || got["error"] != nil {
		t.Fatalf("test send %v", got)
	}
	seen.Lock()
	if !strings.Contains(seen.body, "Test notification from AgentHall for project platform") || !strings.Contains(seen.body, "https://ci.example.internal") {
		t.Errorf("the receiver got %q", seen.body)
	}
	seen.Unlock()

	bad := e.webhook("Refused", map[string]any{"url": "https://hooks.example.test/refuse-this-path-secret"})
	got = e.call("POST", notifBase+"channels/"+itoa(int64(bad["id"].(float64)))+"/test", nil).want(http.StatusOK).json()
	msg, _ := got["error"].(string)
	if got["ok"] != false || !strings.Contains(msg, "answered 400") || strings.Contains(msg, "refuse-this-path-secret") || strings.Contains(msg, "hooks.example.test") {
		t.Errorf("a refused test send: %v", got)
	}

	mail := e.call("POST", notifBase+"channels", map[string]any{"kind": "email", "name": "Mail", "recipients": []string{"dev@example.com"}}).want(http.StatusCreated).json()
	got = e.call("POST", notifBase+"channels/"+itoa(int64(mail["id"].(float64)))+"/test", nil).want(http.StatusOK).json()
	if msg, _ := got["error"].(string); got["ok"] != false || !strings.Contains(msg, "CI_SMTP_HOST") {
		t.Errorf("an email test send without SMTP settings: %v", got)
	}
	a := e.audits("notification.channel.test")
	passed := 0
	for _, row := range a {
		if row.Data["ok"] == true {
			passed++
		}
	}
	if len(a) != 3 || passed != 1 {
		t.Errorf("test audit rows %+v", a)
	}

	// Ten a minute per user.
	for range 20 {
		if r := e.call("POST", notifBase+"channels/"+itoa(int64(ok["id"].(float64)))+"/test", nil); r.Code == http.StatusTooManyRequests {
			return
		}
	}
	t.Error("test sends are not rate limited")
}

// TestNotificationPermissions: view reads, edit changes; a viewer reads, a developer in another
// project does neither here.
func TestNotificationPermissions(t *testing.T) {
	e, _ := notifEnv(t)
	ch := e.webhook("Chat", nil)
	id := itoa(int64(ch["id"].(float64)))
	viewer := e.token(e.user("viewer", store.Assignment{Role: "viewer", Project: "platform"}))
	stranger := e.token(e.user("stranger", store.Assignment{Role: "admin", Project: "other"}))
	for _, c := range []struct {
		name, token, method, path string
		want                      int
	}{
		{"viewer reads channels", viewer, "GET", "channels", 200},
		{"viewer reads subscriptions", viewer, "GET", "subscriptions", 200},
		{"viewer cannot create", viewer, "POST", "channels", 403},
		{"viewer cannot edit", viewer, "PATCH", "channels/" + id, 403},
		{"viewer cannot delete", viewer, "DELETE", "channels/" + id, 403},
		{"viewer cannot test", viewer, "POST", "channels/" + id + "/test", 403},
		{"viewer cannot subscribe", viewer, "POST", "subscriptions", 403},
		{"another project's admin reads nothing", stranger, "GET", "channels", 403},
		{"another project's admin changes nothing", stranger, "DELETE", "channels/" + id, 403},
	} {
		if got := e.do(req{method: c.method, path: notifBase + c.path, bearer: c.token, body: map[string]any{}}); got.Code != c.want {
			t.Errorf("%s: status %d, want %d: %s", c.name, got.Code, c.want, got.Body.String())
		}
	}
	if a := e.audits("access.denied"); len(a) == 0 {
		t.Error("a refused change is not audited")
	}
}
