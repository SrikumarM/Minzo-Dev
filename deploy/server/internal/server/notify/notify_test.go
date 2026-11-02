// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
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
		{Event{Kind: EventTest, Project: "web"}, "Test notification from AgentHall for project web"},
	} {
		if got := c.e.Title(); got != c.want {
			t.Errorf("%s: title %q, want %q", c.e.Kind, got, c.want)
		}
	}
}

func TestWebhookFormats(t *testing.T) {
	var j map[string]any
	body, err := Webhook(FormatJSON, sample)
	if err != nil || json.Unmarshal(body, &j) != nil {
		t.Fatalf("json: %s, %v", body, err)
	}
	if j["event"] != "run.failed" || j["project"] != "web" || j["runId"] != float64(7) || j["url"] != sample.URL || j["text"] != sample.Title() {
		t.Errorf("json body %v", j)
	}

	e := sample
	e.Pipeline = "a<b>&c"
	body, err = Webhook(FormatSlack, e)
	j = nil
	if err != nil || json.Unmarshal(body, &j) != nil || len(j) != 1 {
		t.Fatalf("slack: %s, %v", body, err)
	}
	text := j["text"].(string)
	for _, want := range []string{"*Run failed: a&lt;b&gt;&amp;c #20261101.1 on main*", "Branch: main", "<https://ci.example/runs/7|Open in AgentHall>"} {
		if !strings.Contains(text, want) {
			t.Errorf("slack text %q lacks %q", text, want)
		}
	}

	body, err = Webhook(FormatTeams, sample)
	j = nil
	if err != nil || json.Unmarshal(body, &j) != nil {
		t.Fatalf("teams: %s, %v", body, err)
	}
	att := j["attachments"].([]any)[0].(map[string]any)
	card := att["content"].(map[string]any)
	if j["type"] != "message" || att["contentType"] != "application/vnd.microsoft.card.adaptive" || card["type"] != "AdaptiveCard" {
		t.Errorf("teams envelope %s", body)
	}
	if card["actions"].([]any)[0].(map[string]any)["url"] != sample.URL || !strings.Contains(string(body), `"title":"Pipeline","value":"build"`) {
		t.Errorf("teams card %s", body)
	}

	if _, err := Webhook("pager", sample); err == nil {
		t.Error("an unknown format was accepted")
	}
}

func TestMessagesAreBounded(t *testing.T) {
	e := sample
	e.Branch = strings.Repeat("é", 5000)
	for _, f := range []string{FormatJSON, FormatSlack, FormatTeams} {
		body, err := Webhook(f, e)
		if err != nil || len(body) > maxBody/4 {
			t.Errorf("%s: %d bytes, %v", f, len(body), err)
		}
	}
	subject, _ := Mail(Event{Kind: store.EventRunFailed, Pipeline: "a\r\nBcc: x@example.com", BuildNumber: "1"})
	if strings.ContainsAny(subject, "\r\n") {
		t.Errorf("subject %q holds a line break", subject)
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
	body, _ := Webhook(FormatSlack, sample)
	if err := post(context.Background(), hc, url, body); err != nil {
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
	}{
		{"server error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 502) }, false, "answered 502: boom"},
		{"rate limited", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "slow down", 429) }, false, "answered 429"},
		{"bad request", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "invalid_payload", 400) }, true, "answered 400: invalid_payload"},
		{"gone", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no_service", 404) }, true, "answered 404"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://other.example/x", 302) }, true, "redirects are not followed"},
		// The receiver echoes the URL it was called on; the error must not repeat it.
		{"echo", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "bad path "+r.URL.String(), 400) }, true, "answered 400"},
	} {
		t.Run(c.name, func(t *testing.T) {
			url, hc := hook(t, c.handler)
			err := post(context.Background(), hc, url, []byte("{}"))
			var se *SendError
			if !errors.As(err, &se) || se.Permanent != c.permanent || !strings.Contains(se.Msg, c.want) {
				t.Fatalf("error %v, want permanent=%v containing %q", err, c.permanent, c.want)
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
	err := post(context.Background(), hc, url, []byte("{}"))
	var se *SendError
	if !errors.As(err, &se) || se.Permanent || !strings.Contains(se.Msg, "dial refused") || strings.Contains(se.Msg, "secret-token") {
		t.Errorf("error %v", err)
	}
	if err := post(context.Background(), hc, url, make([]byte, maxBody+1)); err == nil {
		t.Error("an oversize body was sent")
	}
}

// fakeSMTP is a one-message SMTP server; it records the dialogue and the message.
type fakeSMTP struct {
	addr string
	mu   sync.Mutex
	cmds []string
	data string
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
				w("221 bye")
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
	s := SMTP{Host: host, Port: p, From: "AgentHall <agenthall@example.internal>", TLS: "none"}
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
	for _, want := range []string{"MAIL FROM:<agenthall@example.internal>", "RCPT TO:<dev@example.com>", "RCPT TO:<ops@example.com>", "AUTH PLAIN"} {
		if !strings.Contains(joined, want) {
			t.Errorf("dialogue lacks %q:\n%s", want, joined)
		}
	}
	head, enc, _ := strings.Cut(f.data, "\r\n\r\n")
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(enc, "\r\n", ""))
	if err != nil || string(raw) != body {
		t.Errorf("body %q, %v; want %q", raw, err, body)
	}
	for _, want := range []string{"To: <dev@example.com>, <ops@example.com>", "Subject: [AgentHall] Run failed: build #20261101.1 on main", "Content-Transfer-Encoding: base64"} {
		if !strings.Contains(head, want) {
			t.Errorf("header lacks %q:\n%s", want, head)
		}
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
	if !errors.As(err, &se) || !se.Permanent || !strings.Contains(se.Msg, "CI_SMTP_HOST") {
		t.Errorf("no SMTP settings: %v", err)
	}
	err = sendMail(context.Background(), f.smtp(t, nil), []string{"a@example.com\r\nRCPT TO:<x@example.com>"}, "s", "b")
	if !errors.As(err, &se) || !se.Permanent {
		t.Errorf("a recipient with a line break: %v", err)
	}
}
