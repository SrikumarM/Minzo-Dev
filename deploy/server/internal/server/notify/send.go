// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
)

// SendError is a failed send. Permanent ones are not retried: the channel or the receiver refuses
// the message itself, so the same message would be refused again. Its text never holds a webhook URL
// or an SMTP password.
type SendError struct {
	Msg       string
	Permanent bool
}

func (e *SendError) Error() string { return e.Msg }

func permanent(format string, args ...any) error {
	return &SendError{Msg: fmt.Sprintf(format, args...), Permanent: true}
}

func transient(format string, args ...any) error {
	return &SendError{Msg: fmt.Sprintf(format, args...)}
}

const (
	// maxBody is the largest webhook body sent; the formatters stay far below it.
	maxBody = 64 << 10
	// maxURL is the longest webhook URL stored.
	maxURL = 2048
	// sendTimeout bounds one send, a webhook post or an SMTP conversation.
	sendTimeout = 20 * time.Second
)

// CheckWebhookURL checks a webhook URL a user typed: https, a host, no user info, no fragment. A
// query is allowed, since Teams Workflows URLs carry their signature in one. The same rules as the
// connections' URLs otherwise (gitprovider.CheckConnectionURL), which allow https only.
func CheckWebhookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURL || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("url must be an https URL of at most 2048 characters without user info or fragment")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("url has an invalid port")
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && forbidden(ip) {
		return nil, errors.New("url must not name a loopback, link-local, unspecified or multicast address")
	}
	return u, nil
}

// chatHosts are the hosts each chat kind's webhook URL may name: the host itself or a subdomain.
var chatHosts = map[string][]string{
	KindSlack:      {"hooks.slack.com"},
	KindTeams:      {"webhook.office.com", "logic.azure.com", "powerplatform.com"},
	KindDiscord:    {"discord.com", "discordapp.com"},
	KindGoogleChat: {"chat.googleapis.com"},
}

// CheckChannelURL checks the URL a user typed for a channel of kind: CheckWebhookURL, and for a
// chat kind a host of that platform (ADR 0049). It runs when a URL is set, not on every send, so a
// channel converted from a webhook keeps the URL it had.
func CheckChannelURL(kind, raw string) (*url.URL, error) {
	u, err := CheckWebhookURL(raw)
	if err != nil {
		return nil, err
	}
	hosts, ok := chatHosts[kind]
	if !ok {
		return u, nil
	}
	if p := u.Port(); p != "" && p != "443" {
		return nil, fmt.Errorf("a %s webhook URL has no port", kind)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, h := range hosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return u, nil
		}
	}
	return nil, fmt.Errorf("a %s webhook URL must be on %s", kind, strings.Join(hosts, ", "))
}

// telegramAPI is the base of the Telegram Bot API; tests do not change it, they swap the client.
const telegramAPI = "https://api.telegram.org"

var (
	telegramToken = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// TelegramURL returns the sendMessage URL of a bot token; it is the secret the channel seals. The
// token's shape is checked first, so it cannot change the URL's path or add a query.
func TelegramURL(token string) (string, error) {
	if !telegramToken.MatchString(token) {
		return "", errors.New("botToken must be a Telegram bot token, the digits:letters text BotFather gives")
	}
	return telegramAPI + "/bot" + token + "/sendMessage", nil
}

// CheckChatID checks a Telegram chat id: a number (negative for groups and channels) or @channelname.
func CheckChatID(id string) error {
	if !telegramChat.MatchString(id) {
		return errors.New("chatId must be a chat number such as -1001234567890 or a @channelname")
	}
	return nil
}

// forbidden reports whether a webhook may not be sent to ip: the host itself, the link-local range
// where cloud metadata services listen, and addresses nobody listens on. Private ranges stay
// allowed, since the server and its chat receivers often share an internal network.
func forbidden(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// guard refuses a connection to a forbidden address. It runs on the address the resolver returned,
// so a name that resolves to one is refused as well (DNS rebinding included).
func guard(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(host); err != nil || forbidden(ip) {
		return errors.New("the address is not allowed for notifications")
	}
	return nil
}

// NewClient returns the HTTP client of webhook posts: timeouts, no redirects (a redirect could lead
// to a host the user never named), and the guard on every connection.
// shortcut: private ranges are allowed and a proxy from HTTPS_PROXY is dialled in place of the receiver, so
// the guard does not judge its target; add an allowed-hosts setting and an explicit proxy setting if
// users who edit notifications are less trusted than the network (TD-248)
func NewClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: guard}
	return &http.Client{
		Timeout: sendTimeout,
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, MaxIdleConns: 4, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// post sends body as JSON to the webhook at raw, a checked URL, with hc. echoBody reflects the
// receiver's error body into the returned error; it must be false for the generic webhook kind,
// whose host is user-chosen and unrestricted, so the body cannot become an SSRF oracle (F4). It is
// true for the provider kinds, whose host is allowlisted, where the body is a useful diagnostic.
func post(ctx context.Context, hc *http.Client, raw string, body []byte, echoBody bool) error {
	if len(body) > maxBody {
		return permanent("the message is larger than %d bytes", maxBody)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return permanent("%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Minzo-notifications")
	resp, err := hc.Do(req)
	if err != nil {
		// A *url.Error holds the URL; keep only what went wrong.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return transient("the webhook could not be reached: %s", redact(err.Error(), raw))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	msg := fmt.Sprintf("the webhook answered %d", resp.StatusCode)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		msg += " (redirects are not followed)"
	}
	if echoBody {
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if s := strings.TrimSpace(redact(string(reply), raw)); s != "" && !strings.ContainsAny(s, "\r\n\x00") {
			msg += ": " + s
		}
	}
	// 408 and 429 and the server errors may pass; any other refusal will repeat.
	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return transient("%s", msg)
	}
	return permanent("%s", msg)
}

// redact hides the webhook URL raw, and its path and query, which hold the secret token, in s: a
// receiver may echo what it was called on.
func redact(s, raw string) string {
	pairs := []string{raw, "***"}
	if u, err := url.Parse(raw); err == nil {
		for _, part := range []string{u.RequestURI(), u.EscapedPath(), u.RawQuery} {
			if len(part) > 1 {
				pairs = append(pairs, part, "***")
			}
		}
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// SMTP is the mail server settings, loaded from the email_settings row (migration 0060). A zero
// Host means email is not configured.
type SMTP struct {
	Host, Username, Password, From string
	Port                           int
	// TLS is starttls (the connection upgrades before anything else is sent, and fails when the
	// server cannot), tls (the connection is encrypted from the start) or none.
	TLS string
}

// Configured reports whether the server can send email.
func (s SMTP) Configured() bool { return s.Host != "" }

// shortcut: PLAIN login only, a connection per message and plain text, and the TLS paths are tested against
// no TLS mail server; add an OAuth login, a TLS test server and message signing when a team needs them (TD-247)
// sendMail sends one message to the recipients through s.
func sendMail(ctx context.Context, s SMTP, to []string, subject, body string) error {
	if !s.Configured() {
		return permanent("email is not configured: set it in Organization preferences, Email")
	}
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return permanent("the email From address is not valid: set it in Organization preferences, Email")
	}
	var rcpt, header []string
	for _, r := range to {
		a, err := mail.ParseAddress(r)
		if err != nil || strings.ContainsAny(r, "\r\n") {
			return permanent("recipient %q is not an address", clip(r))
		}
		rcpt = append(rcpt, a.Address)
		header = append(header, a.String())
	}
	deadline := time.Now().Add(sendTimeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return transient("the mail server could not be reached: %v", unwrapOp(err))
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	cfg := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.TLS == "tls" {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return transient("the mail server did not greet: %v", err)
	}
	defer c.Close()
	if s.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return permanent("the mail server does not offer STARTTLS; set the encryption to None in Organization preferences, Email to send unencrypted")
		}
		if err := c.StartTLS(cfg); err != nil {
			return transient("STARTTLS failed: %v", err)
		}
	}
	if s.Username != "" {
		// PlainAuth refuses to send the password over an unencrypted connection to a remote host.
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return mailError("the mail server refused the login", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return mailError("the mail server refused the sender", err)
	}
	for _, r := range rcpt {
		if err := c.Rcpt(r); err != nil {
			return mailError("the mail server refused a recipient", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return mailError("the mail server refused the message", err)
	}
	if _, err := io.WriteString(w, message(from, header, subject, body)); err != nil {
		return transient("the mail connection failed: %v", err)
	}
	if err := w.Close(); err != nil {
		return mailError("the mail server refused the message", err)
	}
	_ = c.Quit() // the server has the mail; an error here would send it again
	return nil
}

// unwrapOp drops the local and remote addresses a net error repeats.
func unwrapOp(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) {
		return oe.Err
	}
	return err
}

// mailError classes an SMTP reply: 5xx will repeat, anything else may pass.
func mailError(what string, err error) error {
	msg := fmt.Sprintf("%s: %v", what, err)
	var te *textproto.Error
	if errors.As(err, &te) && te.Code >= 500 {
		return permanent("%s", msg)
	}
	return transient("%s", msg)
}

// message builds the RFC 5322 text: encoded subject, base64 body, so no header can be split and
// no line is too long.
func message(from *mail.Address, to []string, subject, body string) string {
	subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n", from.String(), strings.Join(to, ", "),
		mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z))
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.String()
}

// Sender sends a message to a channel. It is safe for concurrent use.
type Sender struct {
	sealer *secrets.Sealer
	hc     *http.Client
	db     store.DB
}

// NewSender returns a Sender that opens webhook URLs with s and reads the SMTP settings from db on
// each send. db may be nil for a sender that only posts webhooks (tests).
func NewSender(s *secrets.Sealer, db store.DB) *Sender {
	return &Sender{sealer: s, hc: NewClient(), db: db}
}

// smtpConfig loads the current SMTP settings from the database and opens the sealed password.
func (s *Sender) smtpConfig(ctx context.Context) (SMTP, error) {
	if s.db == nil {
		return SMTP{}, nil
	}
	es, err := store.GetEmailSettings(ctx, s.db)
	if err != nil {
		return SMTP{}, transient("the email settings could not be read: %v", err)
	}
	cfg := SMTP{Host: es.Host, Port: es.Port, From: es.From, Username: es.Username, TLS: es.TLS}
	if len(es.PasswordEnc) > 0 {
		pw, err := s.sealer.Open(secrets.SMTPPasswordPurpose, es.PasswordEnc)
		if err != nil {
			return SMTP{}, permanent("the stored mail password cannot be opened with this master key; set it again")
		}
		cfg.Password = string(pw)
	}
	return cfg, nil
}

// EmailConfigured reports whether channels of kind email can send.
func (s *Sender) EmailConfigured(ctx context.Context) bool {
	cfg, err := s.smtpConfig(ctx)
	return err == nil && cfg.Configured()
}

// SendTest sends a fixed test message to one address through the current SMTP settings.
func (s *Sender) SendTest(ctx context.Context, to string) error {
	cfg, err := s.smtpConfig(ctx)
	if err != nil {
		return err
	}
	return sendMail(ctx, cfg, []string{to}, "Minzo test email", "This is a test email from Minzo. Your outgoing-email settings work.")
}

// Send sends e to channel ch.
func (s *Sender) Send(ctx context.Context, ch store.NotificationChannel, e Event) error {
	if ch.Kind == KindEmail {
		cfg, err := s.smtpConfig(ctx)
		if err != nil {
			return err
		}
		subject, body := Mail(e)
		return sendMail(ctx, cfg, ch.Recipients, subject, body)
	}
	raw, err := s.sealer.Open(secrets.NotificationURLPurpose, ch.URLEnc)
	if err != nil {
		return permanent("the stored webhook URL cannot be opened with this master key; set the URL again")
	}
	body, err := Message(ch.Kind, ch.ChatID, e)
	if err != nil {
		return permanent("%v", err)
	}
	if _, err := CheckWebhookURL(string(raw)); err != nil {
		return permanent("%v", err)
	}
	return post(ctx, s.hc, string(raw), body, ch.Kind != KindWebhook)
}

// UseClient replaces the HTTP client of webhook posts. Tests point it at a test receiver; the
// server never calls it.
func (s *Sender) UseClient(hc *http.Client) { s.hc = hc }
