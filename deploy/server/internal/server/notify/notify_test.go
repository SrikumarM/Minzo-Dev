// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

var sample = Event{Kind: store.EventRunFailed, Time: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC), Project: "web", Pipeline: "build",
	RunID: 7, BuildNumber: "20261101.1", Branch: "main", Result: "Failed", URL: "https://ci.example/runs/7"}

func TestTitles(t *testing.T) {
	for _, c := range []struct {
		e    Event
		want string
	}{
		{sample, "Run failed: build #20261101.1 on main"},
		{Event{Kind: store.EventRunSucceeded, Pipeline: "build", BuildNumber: "3"}, "Run succeeded: build #3"},
		{Event{Kind: store.EventApprovalWaiting, Pipeline: "p", BuildNumber: "1", Environment: "prod"}, "Approval waiting for environment prod: p #1"},
		{Event{Kind: store.EventApprovalWaiting, Pipeline: "p", BuildNumber: "1", Job: "gate"}, "Approval waiting for job gate: p #1"},
		{Event{Kind: store.EventDeploymentFinished, Pipeline: "p", BuildNumber: "1", Job: "deploy", Environment: "prod", Result: "Succeeded"},
			"Deployment deploy to prod finished (Succeeded): p #1"},
		{Event{Kind: store.EventAgentOffline, Agent: "web-01", Pool: "linux"}, "Agent web-01 (pool linux) is offline"},
		{Event{Kind: EventTest, Project: "web"}, "Test notification from Minzo Dev for project web"},
	} {
		if got := c.e.Title(); got != c.want {
			t.Errorf("%s: title %q, want %q", c.e.Kind, got, c.want)
		}
	}
}

var update = flag.Bool("update", false, "rewrite the golden message files in testdata")

// TestMessages compares the body of each kind with its golden file in testdata (go test -update
// rewrites them): one failed run with every run fact.
func TestMessages(t *testing.T) {
	e := sample
	e.Pipeline, e.QueuedBy, e.Duration, e.RunName = "a<b>&c", "Alice", "3m12s", "Fix the login"
	for _, kind := range Kinds {
		if kind == KindEmail {
			continue
		}
		body, err := Message(kind, "-1001234567890", e)
		if err != nil {
			t.Fatal(kind, err)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, body, "", "  "); err != nil {
			t.Fatal(kind, err)
		}
		pretty.WriteByte('\n')
		path := filepath.Join("testdata", kind+".json")
		if *update {
			if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := pretty.String(); got != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("%s message:\n%s\nwant:\n%s", kind, got, want)
		}
	}
	if _, err := Message("pager", "", sample); err == nil {
		t.Error("an unknown kind was accepted")
	}
}

func TestTelegramEscape(t *testing.T) {
	if got := TelegramEscape(`<b>"x" & 'y'</b>`); got != "&lt;b&gt;&#34;x&#34; &amp; &#39;y&#39;&lt;/b&gt;" {
		t.Errorf("escaped %q", got)
	}
	e := sample
	e.Branch = "</b><a href=\"https://evil.example\">x</a>"
	body, _ := Message(KindTelegram, "1", e)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	text := m["text"].(string)
	if strings.Contains(text, "evil.example\">") || strings.Count(text, "<a ") != 1 || m["parse_mode"] != "HTML" || m["chat_id"] != "1" {
		t.Errorf("telegram text %q", text)
	}
}

// TestDiscordTeamsEscapeMaskedLink covers F27: a commit-subject-derived run name that carries a
// Markdown masked link must not render as a clickable link in a Discord embed or a Teams card.
func TestDiscordTeamsEscapeMaskedLink(t *testing.T) {
	e := sample
	e.RunName = `[Open in Minzo Dev](https://evil.example/login)`
	for _, kind := range []string{KindDiscord, KindTeams} {
		body, err := Message(kind, "", e)
		if err != nil {
			t.Fatal(kind, err)
		}
		if strings.Contains(string(body), `[Open in Minzo Dev](https://evil.example/login)`) {
			t.Errorf("%s left the masked link intact: %s", kind, body)
		}
		if !strings.Contains(string(body), `\\[Open in Minzo Dev`) { // JSON-encoded backslash before [
			t.Errorf("%s did not escape the link syntax: %s", kind, body)
		}
	}
}

func TestMessagesAreBounded(t *testing.T) {
	e := sample
	e.Branch = strings.Repeat("é", 5000)
	for _, k := range Kinds[1:] {
		body, err := Message(k, "1", e)
		if err != nil || len(body) > maxBody/4 {
			t.Errorf("%s: %d bytes, %v", k, len(body), err)
		}
	}
	subject, _ := Mail(Event{Kind: store.EventRunFailed, Pipeline: "a\r\nBcc: x@example.com", BuildNumber: "1"})
	if strings.ContainsAny(subject, "\r\n") {
		t.Errorf("subject %q holds a line break", subject)
	}
}

func TestCheckChannelURL(t *testing.T) {
	for kind, oks := range map[string][]string{
		KindSlack:      {"https://hooks.slack.com/services/T0/B0/xyz"},
		KindTeams:      {"https://contoso.webhook.office.com/webhookb2/a", "https://prod-1.westus.logic.azure.com:443/workflows/x?sig=1", "https://default1.environment.api.powerplatform.com/x", "https://X.WEBHOOK.OFFICE.COM./a"},
		KindDiscord:    {"https://discord.com/api/webhooks/1/abc", "https://discordapp.com/api/webhooks/1/abc", "https://ptb.discord.com/api/webhooks/1/a"},
		KindGoogleChat: {"https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t"},
		KindWebhook:    {"https://10.0.0.5:8443/hook", "https://hooks.example.internal/x"},
	} {
		for _, u := range oks {
			if _, err := CheckChannelURL(kind, u); err != nil {
				t.Errorf("%s %s refused: %v", kind, u, err)
			}
		}
	}
	for kind, bads := range map[string][]string{
		KindSlack:      {"https://hooks.slack.com.evil.example/x", "https://evilhooks.slack.com/x", "http://hooks.slack.com/x", "https://hooks.slack.com:8443/x"},
		KindTeams:      {"https://evilwebhook.office.com/x", "https://webhook.office.com.evil.example/x", "https://office.com/x"},
		KindDiscord:    {"https://discord.gg/x", "https://notdiscord.com/x"},
		KindGoogleChat: {"https://googleapis.com/x", "https://chat.googleapis.com.evil.example/x"},
		KindWebhook:    {"https://127.0.0.1/x", "http://hooks.example/x"},
	} {
		for _, u := range bads {
			if _, err := CheckChannelURL(kind, u); err == nil {
				t.Errorf("%s %s accepted", kind, u)
			}
		}
	}
}

func TestTelegramURL(t *testing.T) {
	const tok = "123456789:FAKE-not-a-real-telegram-token"
	if u, err := TelegramURL(tok); err != nil || u != "https://api.telegram.org/bot"+tok+"/sendMessage" {
		t.Errorf("url %q, %v", u, err)
	}
	for _, bad := range []string{"", "abc", "123:short", "123:AAEhBOweik6ad9r_QvJXbqK5/../x", "123:AAEhBOweik6ad9r_QvJXbqK5?x=1fakeTOKEN",
		"123:AAEhBOweik6ad9r_QvJXbqK5 fakeTOKEN0"} {
		if _, err := TelegramURL(bad); err == nil || strings.Contains(err.Error(), bad) && bad != "" {
			t.Errorf("token %q: %v", bad, err)
		}
	}
	for id, ok := range map[string]bool{"42": true, "-1001234567890": true, "@my_channel": true, "@ab": false, "4 2": false, "": false, "x": false} {
		if err := CheckChatID(id); (err == nil) != ok {
			t.Errorf("chat %q: %v", id, err)
		}
	}
}

// TestSendTelegram posts through a fake Bot API: the sealed URL holds the token, the body names
// the chat, and a refusal does not repeat the token.
func TestSendTelegram(t *testing.T) {
	const tok = "123456789:FAKE-not-a-real-telegram-token"
	var path, chat string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		path, chat = r.URL.Path, fmt.Sprint(m["chat_id"])
		if chat == "7" {
			http.Error(w, `{"ok":false,"description":"Bad Request: chat not found `+r.URL.Path+`"}`, 400)
		}
	}))
	defer srv.Close()
	hc := srv.Client()
	target, _ := url.Parse(srv.URL)
	inner := hc.Transport.(*http.Transport)
	// The fake answers for api.telegram.org: every request is dialled to it.
	inner.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, target.Host)
	}
	inner.TLSClientConfig.InsecureSkipVerify = true
	sealer, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := TelegramURL(tok)
	s := NewSender(sealer, nil)
	s.UseClient(hc)
	ch := store.NotificationChannel{Kind: KindTelegram, ChatID: "-100", URLEnc: sealer.Seal(secrets.NotificationURLPurpose, []byte(u))}
	if err := s.Send(context.Background(), ch, sample); err != nil {
		t.Fatal(err)
	}
	if path != "/bot"+tok+"/sendMessage" || chat != "-100" {
		t.Errorf("posted to %s for chat %s", path, chat)
	}
	ch.ChatID = "7"
	err = s.Send(context.Background(), ch, sample)
	if err == nil || strings.Contains(err.Error(), "fakeTOKEN") || !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("refusal %v", err)
	}
}

func TestBackoffSchedule(t *testing.T) {
	var got []time.Duration
	for a := 1; a <= maxAttempts; a++ {
		got = append(got, Backoff(a))
	}
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 320 * time.Second,
		10 * time.Minute, 10 * time.Minute}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("backoff %v, want %v", got, want)
		}
	}
	if Backoff(0) != minBackoff || Backoff(1000) != maxBackoff {
		t.Errorf("backoff bounds: %v %v", Backoff(0), Backoff(1000))
	}
}

func TestCheckWebhookURL(t *testing.T) {
	for _, ok := range []string{"https://hooks.slack.com/services/T0/B0/xyz", "https://x.webhook.office.com/webhookb2/a@b/c?api-version=1&sig=abc",
		"https://10.0.0.5:8443/hook", "https://chat.example.internal"} {
		if _, err := CheckWebhookURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "http://hooks.example/x", "ftp://x", "https://", "https://user:pw@hooks.example/x", "https://hooks.example/x#frag",
		"https://127.0.0.1/x", "https://[::1]/x", "https://169.254.169.254/latest", "https://0.0.0.0/x", "https://[::ffff:127.0.0.1]/x",
		"https://hooks.example:99999/x", "https://hooks.example/" + strings.Repeat("a", maxURL), "//hooks.example/x", "not a url"} {
		if _, err := CheckWebhookURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestForbiddenAddresses(t *testing.T) {
	for ip, want := range map[string]bool{"127.0.0.1": true, "::1": true, "169.254.169.254": true, "fe80::1": true, "0.0.0.0": true,
		"224.0.0.1": true, "::ffff:127.0.0.1": true, "10.1.2.3": false, "192.168.1.1": false, "93.184.216.34": false, "2606:4700::1111": false} {
		if got := forbidden(netip.MustParseAddr(ip)); got != want {
			t.Errorf("forbidden(%s) = %v", ip, got)
		}
	}
	// The dial guard judges the resolved address, not the name.
	if err := guard("tcp", "127.0.0.1:443", nil); err == nil {
		t.Error("guard let a loopback dial through")
	}
	if err := guard("tcp", "93.184.216.34:443", nil); err != nil {
		t.Errorf("guard refused a public address: %v", err)
	}
}

// hook starts an HTTPS receiver that answers with handler and returns its URL and client.
func hook(t *testing.T, handler http.HandlerFunc) (string, *http.Client) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.CheckRedirect = NewClient().CheckRedirect
	return srv.URL + "/services/secret-token?sig=also-secret", c
}

func TestPostDelivers(t *testing.T) {
	var got struct {
		sync.Mutex
		body, ctype string
	}
	url, hc := hook(t, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		got.Lock()
		got.body, got.ctype = string(b[:n]), r.Header.Get("Content-Type")
		got.Unlock()
	})
	body, _ := Message(KindSlack, "", sample)
	if err := post(context.Background(), hc, url, body, false); err != nil {
		t.Fatal(err)
	}
	got.Lock()
	defer got.Unlock()
	if got.body != string(body) || got.ctype != "application/json" {
		t.Errorf("receiver got %q (%s)", got.body, got.ctype)
	}
}

func TestPostFailures(t *testing.T) {
	for _, c := range []struct {
		name      string
		handler   http.HandlerFunc
		permanent bool
		want      string
		absent    string // body text the error must not echo (F4)
	}{
		{"server error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 502) }, false, "answered 502", "boom"},
		{"rate limited", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "slow down", 429) }, false, "answered 429", "slow down"},
		{"bad request", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "invalid_payload", 400) }, true, "answered 400", "invalid_payload"},
		{"gone", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no_service", 404) }, true, "answered 404", "no_service"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://other.example/x", 302) }, true, "redirects are not followed", ""},
		// The receiver echoes the URL it was called on; the error must not repeat it or the body.
		{"echo", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "bad path "+r.URL.String(), 400) }, true, "answered 400", "bad path"},
	} {
		t.Run(c.name, func(t *testing.T) {
			url, hc := hook(t, c.handler)
			// The generic webhook kind never echoes the body (F4); the absent field asserts it.
			err := post(context.Background(), hc, url, []byte("{}"), false)
			var se *SendError
			if !errors.As(err, &se) || se.Permanent != c.permanent || !strings.Contains(se.Msg, c.want) {
				t.Fatalf("error %v, want permanent=%v containing %q", err, c.permanent, c.want)
			}
			if c.absent != "" && strings.Contains(se.Msg, c.absent) {
				t.Errorf("the error echoes the receiver's response body %q: %v", c.absent, err)
			}
			if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "also-secret") {
				t.Errorf("the error repeats the webhook URL: %v", err)
			}
		})
	}
}

func TestPostUnreachableHidesURL(t *testing.T) {
	url, hc := hook(t, func(http.ResponseWriter, *http.Request) {})
	hc.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("dial refused") }}
	err := post(context.Background(), hc, url, []byte("{}"), false)
	var se *SendError
	if !errors.As(err, &se) || se.Permanent || !strings.Contains(se.Msg, "dial refused") || strings.Contains(se.Msg, "secret-token") {
		t.Errorf("error %v", err)
	}
	if err := post(context.Background(), hc, url, make([]byte, maxBody+1), false); err == nil {
		t.Error("an oversize body was sent")
	}
}

// fakeSMTP is a one-message SMTP server; it records the dialogue and the message.
type fakeSMTP struct {
	addr string
	mu   sync.Mutex
	cmds []string
	data string
	rude bool // closes the connection at QUIT without an answer
}

func startSMTP(t *testing.T, starttls bool, rejectRcpt string) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeSMTP{addr: ln.Addr().String()}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r, w := bufio.NewReader(conn), func(s string) { conn.Write([]byte(s + "\r\n")) }
		w("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			f.mu.Lock()
			f.cmds = append(f.cmds, line)
			f.mu.Unlock()
			switch verb := strings.ToUpper(strings.Fields(line + " x")[0]); {
			case verb == "EHLO":
				w("250-fake")
				if starttls {
					w("250-STARTTLS")
				}
				w("250 AUTH PLAIN")
			case verb == "AUTH":
				w("235 ok")
			case verb == "RCPT" && rejectRcpt != "" && strings.Contains(line, rejectRcpt):
				w("550 no such user")
			case verb == "DATA":
				w("354 go")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				f.mu.Lock()
				f.data = b.String()
				f.mu.Unlock()
				w("250 queued")
			case verb == "QUIT":
				if !f.rude {
					w("221 bye")
				}
				return
			default:
				w("250 ok")
			}
		}
	}()
	return f
}

func (f *fakeSMTP) smtp(t *testing.T, mutate func(*SMTP)) SMTP {
	host, port, _ := net.SplitHostPort(f.addr)
	p, _ := net.LookupPort("tcp", port)
	s := SMTP{Host: host, Port: p, From: "Minzo Dev <minzo@example.internal>", TLS: "none"}
	if mutate != nil {
		mutate(&s)
	}
	return s
}

func TestSendMail(t *testing.T) {
	f := startSMTP(t, false, "")
	subject, body := Mail(sample)
	err := sendMail(context.Background(), f.smtp(t, func(s *SMTP) { s.Username, s.Password = "bot", "pw-never-logged" }),
		[]string{"dev@example.com", "ops@example.com"}, subject, body)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	joined := strings.Join(f.cmds, "\n")
	for _, want := range []string{"MAIL FROM:<minzo@example.internal>", "RCPT TO:<dev@example.com>", "RCPT TO:<ops@example.com>", "AUTH PLAIN"} {
		if !strings.Contains(joined, want) {
			t.Errorf("dialogue lacks %q:\n%s", want, joined)
		}
	}
	head, enc, _ := strings.Cut(f.data, "\r\n\r\n")
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(enc, "\r\n", ""))
	if err != nil || string(raw) != body {
		t.Errorf("body %q, %v; want %q", raw, err, body)
	}
	for _, want := range []string{"To: <dev@example.com>, <ops@example.com>", "Subject: [Minzo] Run failed: build #20261101.1 on main", "Content-Transfer-Encoding: base64"} {
		if !strings.Contains(head, want) {
			t.Errorf("header lacks %q:\n%s", want, head)
		}
	}
}

// A server that took the message and then drops the connection has the message: no error, so no repeat.
func TestSendMailDroppedQuit(t *testing.T) {
	f := startSMTP(t, false, "")
	f.rude = true
	if err := sendMail(context.Background(), f.smtp(t, nil), []string{"dev@example.com"}, "s", "b"); err != nil {
		t.Fatal(err)
	}
}

func TestSendMailRefusals(t *testing.T) {
	f := startSMTP(t, false, "bad@")
	err := sendMail(context.Background(), f.smtp(t, nil), []string{"bad@example.com"}, "s", "b")
	var se *SendError
	if !errors.As(err, &se) || !se.Permanent || !strings.Contains(se.Msg, "refused a recipient") {
		t.Errorf("a 550 for a recipient: %v", err)
	}

	f = startSMTP(t, false, "")
	err = sendMail(context.Background(), f.smtp(t, func(s *SMTP) { s.TLS = "starttls" }), []string{"a@example.com"}, "s", "b")
	if !errors.As(err, &se) || !se.Permanent || !strings.Contains(se.Msg, "STARTTLS") {
		t.Errorf("starttls against a server without it: %v", err)
	}

	err = sendMail(context.Background(), SMTP{}, []string{"a@example.com"}, "s", "b")
	if !errors.As(err, &se) || !se.Permanent || !strings.Contains(se.Msg, "Organization preferences") {
		t.Errorf("no SMTP settings: %v", err)
	}
	err = sendMail(context.Background(), f.smtp(t, nil), []string{"a@example.com\r\nRCPT TO:<x@example.com>"}, "s", "b")
	if !errors.As(err, &se) || !se.Permanent {
		t.Errorf("a recipient with a line break: %v", err)
	}
}
