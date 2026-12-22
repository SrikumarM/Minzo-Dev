// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"minzo.dev/minzo/internal/server/store"
)

// Channel kinds (ADR 0036, ADR 0049). Every kind but email posts JSON to a sealed URL.
const (
	KindEmail      = "email"
	KindWebhook    = "webhook" // the event itself as JSON, for any receiver
	KindSlack      = "slack"
	KindTeams      = "teams"
	KindDiscord    = "discord"
	KindGoogleChat = "googlechat"
	KindTelegram   = "telegram"
)

// Kinds lists every channel kind, in the order the screens show them.
var Kinds = []string{KindEmail, KindSlack, KindTeams, KindDiscord, KindGoogleChat, KindTelegram, KindWebhook}

// maxField bounds each text a message carries, so a long branch or pipeline name cannot make a
// body the receiver refuses. Discord's embed title, the shortest limit of the kinds, is 256.
const maxField = 250

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxField {
		return s
	}
	return string([]rune(s)[:maxField-1]) + "…"
}

// clean returns e with every text clipped.
func clean(e Event) Event {
	for _, p := range []*string{&e.Project, &e.Pipeline, &e.BuildNumber, &e.RunName, &e.Branch, &e.Result, &e.Stage, &e.Environment,
		&e.SecureFile, &e.Job, &e.Agent, &e.Pool, &e.QueuedBy, &e.Duration, &e.URL} {
		*p = clip(*p)
	}
	return e
}

// facts are the lines under a message's title.
func facts(e Event) [][2]string {
	var out [][2]string
	for _, f := range [][2]string{{"Project", e.Project}, {"Pipeline", e.Pipeline}, {"Run", e.RunName}, {"Branch", e.Branch},
		{"Stage", e.Stage}, {"Environment", e.Environment}, {"Secure file", e.SecureFile}, {"Job", e.Job}, {"Result", e.Result}, {"Queued by", e.QueuedBy},
		{"Duration", e.Duration}, {"Agent", e.Agent}, {"Pool", e.Pool}} {
		if f[1] != "" {
			out = append(out, f)
		}
	}
	return out
}

// tone is how an event looks where a platform shows colour: good, bad, wait or info.
func tone(e Event) string {
	switch e.Kind {
	case store.EventRunSucceeded:
		return "good"
	case store.EventRunFailed, store.EventAgentOffline:
		return "bad"
	case store.EventApprovalWaiting:
		return "wait"
	case store.EventDeploymentFinished:
		if strings.HasPrefix(strings.ToLower(e.Result), "succeeded") {
			return "good"
		}
		return "bad"
	}
	return "info"
}

// The colour, emoji and Adaptive Card colour of each tone.
var (
	toneRGB   = map[string]int{"good": 0x2e7d32, "bad": 0xc62828, "wait": 0xef8f00, "info": 0x1565c0}
	toneEmoji = map[string]string{"good": "✅", "bad": "❌", "wait": "⏳", "info": "ℹ️"}
	toneCard  = map[string]string{"good": "Good", "bad": "Attention", "wait": "Warning", "info": "Accent"}
)

const openLabel = "Open in Minzo Dev"

// Message returns the JSON body of event e for a channel of kind; chat is the chat id of a
// telegram channel. webhook is the event itself; the chat kinds are each platform's own message:
// a Slack attachment with fields, an Adaptive Card in a Teams message, a Discord embed, Google
// Chat text and Telegram HTML text.
func Message(kind, chat string, e Event) ([]byte, error) {
	e = clean(e)
	title := clip(e.Title())
	t := tone(e)
	var v any
	switch kind {
	case KindWebhook:
		v = struct {
			Event
			Text string `json:"text"`
		}{e, title}
	case KindSlack:
		var fields []any
		for _, f := range facts(e) {
			fields = append(fields, map[string]any{"title": f[0], "value": slackEscape(f[1]), "short": true})
		}
		att := map[string]any{"color": fmt.Sprintf("#%06x", toneRGB[t]), "title": slackEscape(title), "fields": fields,
			"footer": "Minzo Dev", "fallback": slackEscape(title)}
		if e.URL != "" {
			att["title_link"] = e.URL
		}
		v = map[string]any{"text": toneEmoji[t] + " " + slackEscape(title), "attachments": []any{att}}
	case KindTeams:
		body := []any{map[string]any{"type": "TextBlock", "text": toneEmoji[t] + " " + mdEscape(title), "weight": "Bolder", "size": "Medium",
			"color": toneCard[t], "wrap": true}}
		var set []any
		for _, f := range facts(e) {
			set = append(set, map[string]string{"title": f[0], "value": mdEscape(f[1])})
		}
		if set != nil {
			body = append(body, map[string]any{"type": "FactSet", "facts": set})
		}
		card := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard",
			"version": "1.4", "body": body}
		if e.URL != "" {
			card["actions"] = []any{map[string]string{"type": "Action.OpenUrl", "title": openLabel, "url": e.URL}}
		}
		v = map[string]any{"type": "message", "attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card}}}
	case KindDiscord:
		var fields []any
		for _, f := range facts(e) {
			fields = append(fields, map[string]any{"name": f[0], "value": mdEscape(f[1]), "inline": true})
		}
		embed := map[string]any{"title": mdEscape(title), "color": toneRGB[t], "fields": fields, "footer": map[string]string{"text": "Minzo Dev"}}
		if e.URL != "" {
			embed["url"] = e.URL
		}
		if !e.Time.IsZero() {
			embed["timestamp"] = e.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		// No mentions: a pipeline or branch name must not ping anyone.
		v = map[string]any{"username": "Minzo Dev", "embeds": []any{embed}, "allowed_mentions": map[string]any{"parse": []string{}}}
	case KindGoogleChat:
		var b strings.Builder
		b.WriteString(toneEmoji[t] + " *" + slackEscape(title) + "*")
		for _, f := range facts(e) {
			fmt.Fprintf(&b, "\n%s: %s", f[0], slackEscape(f[1]))
		}
		if e.URL != "" {
			fmt.Fprintf(&b, "\n<%s|%s>", e.URL, openLabel)
		}
		v = map[string]string{"text": b.String()}
	case KindTelegram:
		var b strings.Builder
		b.WriteString(toneEmoji[t] + " <b>" + TelegramEscape(title) + "</b>")
		for _, f := range facts(e) {
			fmt.Fprintf(&b, "\n%s: %s", f[0], TelegramEscape(f[1]))
		}
		if e.URL != "" {
			fmt.Fprintf(&b, "\n<a href=\"%s\">%s</a>", TelegramEscape(e.URL), openLabel)
		}
		v = map[string]any{"chat_id": chat, "text": b.String(), "parse_mode": "HTML", "disable_web_page_preview": true}
	default:
		return nil, fmt.Errorf("unknown channel kind %q", kind)
	}
	return json.Marshal(v)
}

// slackEscape escapes the three characters the markup of Slack and Google Chat reads.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// mdEscape backslash-escapes the Markdown-significant characters that Discord embeds and Teams
// adaptive cards render, so untrusted text such as a commit subject cannot plant a masked link
// ([text](url)) or other markup in a notification (F27).
func mdEscape(s string) string {
	return strings.NewReplacer(
		`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "~", `\~`, "|", `\|`,
		"[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`,
	).Replace(s)
}

// TelegramEscape escapes text for Telegram's HTML parse mode, which refuses a message with a bare
// <, > or &; quotes are escaped too, for the link's href.
func TelegramEscape(s string) string { return html.EscapeString(s) }

// Mail returns the subject and plain-text body of event e.
func Mail(e Event) (subject, body string) {
	e = clean(e)
	var b strings.Builder
	b.WriteString(e.Title() + "\n\n")
	for _, f := range facts(e) {
		fmt.Fprintf(&b, "%s: %s\n", f[0], f[1])
	}
	if e.URL != "" {
		b.WriteString("\n" + e.URL + "\n")
	}
	return "[Minzo] " + clip(strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Title())), b.String()
}
