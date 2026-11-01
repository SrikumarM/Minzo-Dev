// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Webhook formats (ADR 0036).
const (
	FormatTeams = "teams"
	FormatSlack = "slack"
	FormatJSON  = "json"
)

// maxField bounds each text a message carries, so a long branch or pipeline name cannot make a
// body the receiver refuses.
const maxField = 300

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxField {
		return s
	}
	return string([]rune(s)[:maxField-1]) + "…"
}

// clean returns e with every text clipped.
func clean(e Event) Event {
	for _, p := range []*string{&e.Project, &e.Pipeline, &e.BuildNumber, &e.Branch, &e.Result, &e.Stage, &e.Environment, &e.Job,
		&e.Agent, &e.Pool, &e.URL} {
		*p = clip(*p)
	}
	return e
}

// facts are the lines under a message's title.
func facts(e Event) [][2]string {
	var out [][2]string
	for _, f := range [][2]string{{"Project", e.Project}, {"Pipeline", e.Pipeline}, {"Branch", e.Branch}, {"Stage", e.Stage},
		{"Environment", e.Environment}, {"Job", e.Job}, {"Result", e.Result}, {"Agent", e.Agent}, {"Pool", e.Pool}} {
		if f[1] != "" {
			out = append(out, f)
		}
	}
	return out
}

// Webhook returns the JSON body of event e in format, which is teams (a Microsoft Teams incoming
// webhook or Workflows message with an Adaptive Card), slack (an incoming webhook message) or json
// (the event itself).
func Webhook(format string, e Event) ([]byte, error) {
	e = clean(e)
	title := clip(e.Title())
	var v any
	switch format {
	case FormatJSON:
		v = struct {
			Event
			Text string `json:"text"`
		}{e, title}
	case FormatSlack:
		var b strings.Builder
		b.WriteString("*" + slackEscape(title) + "*")
		for _, f := range facts(e) {
			fmt.Fprintf(&b, "\n%s: %s", f[0], slackEscape(f[1]))
		}
		if e.URL != "" {
			fmt.Fprintf(&b, "\n<%s|Open in AgentHall>", e.URL)
		}
		v = map[string]string{"text": b.String()}
	case FormatTeams:
		body := []any{map[string]any{"type": "TextBlock", "text": title, "weight": "Bolder", "size": "Medium", "wrap": true}}
		var set []any
		for _, f := range facts(e) {
			set = append(set, map[string]string{"title": f[0], "value": f[1]})
		}
		if set != nil {
			body = append(body, map[string]any{"type": "FactSet", "facts": set})
		}
		card := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard",
			"version": "1.4", "body": body}
		if e.URL != "" {
			card["actions"] = []any{map[string]string{"type": "Action.OpenUrl", "title": "Open in AgentHall", "url": e.URL}}
		}
		v = map[string]any{"type": "message", "attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card}}}
	default:
		return nil, fmt.Errorf("unknown webhook format %q", format)
	}
	return json.Marshal(v)
}

// slackEscape escapes the three characters Slack's message markup reads.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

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
	return "[AgentHall] " + clip(strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Title())), b.String()
}
