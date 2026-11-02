// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// preferences is a user's own settings (ADR 0045). A field the stored document or a PUT leaves
// out keeps its default, so a new field needs no migration.
type preferences struct {
	Theme            string `json:"theme"`       // system, light or dark
	Motion           string `json:"motion"`      // system, reduce (animation off) or full (animation on)
	TimeZone         string `json:"timeZone"`    // "": the browser's, else an IANA name
	TimeFormat       string `json:"timeFormat"`  // auto, 12h or 24h
	Timestamps       string `json:"timestamps"`  // relative or absolute
	DateFormat       string `json:"dateFormat"`  // medium (15 Oct 2026), iso, dmy or mdy
	LandingPage      string `json:"landingPage"` // dashboard, pipelines or overview
	DefaultProject   string `json:"defaultProject"`
	LogWrap          bool   `json:"logWrap"`
	LogTimestamps    bool   `json:"logTimestamps"`
	LogFontSize      string `json:"logFontSize"` // small, normal or large
	SidebarCollapsed bool   `json:"sidebarCollapsed"`
	PageSize         int    `json:"pageSize"` // 25, 50 or 100
	// shortcut: the three notify fields are stored but nothing sends to a user, notifications are project channels, add a per-requester delivery (TD-271)
	// shortcut: the three notify fields are stored but nothing sends to a user, notifications are project channels, add a per-requester delivery (TD-271)
	NotifyRunFailed    bool   `json:"notifyRunFailed"`
	NotifyRunSucceeded bool   `json:"notifyRunSucceeded"`
	NotifyEmail        string `json:"notifyEmail"`
}

func defaultPreferences() preferences {
	return preferences{Theme: "system", Motion: "system", TimeFormat: "auto", Timestamps: "relative", DateFormat: "medium",
		LandingPage: "dashboard", LogWrap: true, LogFontSize: "normal", PageSize: 50}
}

// ianaZone is the shape of a zone name; the browser's Intl judges whether it exists, since the
// server image carries no zone database.
var ianaZone = regexp.MustCompile(`^(UTC|[A-Za-z][A-Za-z_]*(/[A-Za-z0-9_+-]+){1,2})$`)

func (p preferences) check() error {
	enum := map[string]struct {
		got  string
		want []string
	}{
		"theme": {p.Theme, []string{"system", "light", "dark"}}, "motion": {p.Motion, []string{"system", "reduce", "full"}},
		"timeFormat": {p.TimeFormat, []string{"auto", "12h", "24h"}}, "timestamps": {p.Timestamps, []string{"relative", "absolute"}},
		"dateFormat": {p.DateFormat, []string{"medium", "iso", "dmy", "mdy"}}, "landingPage": {p.LandingPage, []string{"dashboard", "pipelines", "overview"}},
		"logFontSize": {p.LogFontSize, []string{"small", "normal", "large"}},
	}
	for name, e := range enum {
		if !slices.Contains(e.want, e.got) {
			return badRequest("%s must be one of %v", name, e.want)
		}
	}
	if !slices.Contains([]int{25, 50, 100}, p.PageSize) {
		return badRequest("pageSize must be 25, 50 or 100")
	}
	if p.TimeZone != "" && !ianaZone.MatchString(p.TimeZone) {
		return badRequest("timeZone must be empty or a zone name such as Asia/Jakarta")
	}
	if utf8.RuneCountInString(p.DefaultProject) > 100 {
		return badRequest("defaultProject is over 100 characters")
	}
	if p.NotifyEmail != "" {
		if a, err := mail.ParseAddress(p.NotifyEmail); err != nil || a.Address != p.NotifyEmail || len(p.NotifyEmail) > 254 {
			return badRequest("notifyEmail must be an email address")
		}
	}
	return nil
}

// myPreferences returns the caller's preferences with the defaults under what is stored.
func (s *Server) myPreferences(c *call) error {
	p := defaultPreferences()
	raw, err := store.UserPreferences(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	if raw != nil {
		_ = json.Unmarshal(raw, &p) // a document this server wrote; a field it no longer knows is dropped
	}
	writeJSON(c.w, http.StatusOK, p)
	return nil
}

// setMyPreferences replaces the caller's preferences. Only the caller's own row is reachable: the
// route takes no user id.
func (s *Server) setMyPreferences(c *call) error {
	p := defaultPreferences()
	if err := decode(c, &p); err != nil {
		return err
	}
	if err := p.check(); err != nil {
		return err
	}
	raw, _ := json.Marshal(p)
	id := c.p.User.ID
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		if err := store.SetUserPreferences(c.ctx(), tx, id, raw); err != nil {
			return err
		}
		return c.audit(tx, "user.preferences_update", "user", strconv.FormatInt(id, 10), nil)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, p)
	return nil
}
