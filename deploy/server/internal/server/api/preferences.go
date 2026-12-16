// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
)

// preferences is a user's own settings (ADR 0045). A field the stored document or a PUT leaves
// out keeps its default, so a new field needs no migration. Theme, font and landingPage take the
// sentinel "org" to mean "follow the organization default" (rebrand R2); the effective value is
// resolved against the org defaults and locks on the read path.
type preferences struct {
	Theme            string `json:"theme"`       // org, system, light or dark
	Font             string `json:"font"`        // org, geist, montserrat or system
	TextSize         string `json:"textSize"`    // org, xsmall, small, compact, default or large
	Motion           string `json:"motion"`      // system, reduce (animation off) or full (animation on)
	TimeZone         string `json:"timeZone"`    // "": follow org, else an IANA name
	TimeFormat       string `json:"timeFormat"`  // auto, 12h or 24h
	Timestamps       string `json:"timestamps"`  // relative or absolute
	DateFormat       string `json:"dateFormat"`  // medium (15 Oct 2026), iso, dmy or mdy
	LandingPage      string `json:"landingPage"` // org, dashboard, pipelines or overview
	DefaultProject   string `json:"defaultProject"`
	LogWrap          bool   `json:"logWrap"`
	LogTimestamps    bool   `json:"logTimestamps"`
	LogFontSize      string `json:"logFontSize"` // small, normal or large
	SidebarCollapsed bool   `json:"sidebarCollapsed"`
	PageSize         int    `json:"pageSize"` // 0 (follow org), 10, 50 or 100
	// Notifications for the runs a user queued are personal channels (/api/me/notifications, ADR 0049).
}

func defaultPreferences() preferences {
	// PageSize 0 is the "follow the organization default" sentinel, like "org" for the string fields.
	return preferences{Theme: "org", Font: "org", TextSize: "org", Motion: "system", TimeFormat: "auto", Timestamps: "relative", DateFormat: "medium",
		LandingPage: "org", LogWrap: true, LogFontSize: "normal", PageSize: 0}
}

// orgDefaults is the appearance and regional defaults document stored on org_settings; a missing
// field falls back to the shipped default.
type orgDefaults struct {
	Theme       string `json:"theme"`
	Font        string `json:"font"`
	TextSize    string `json:"textSize"`
	LandingPage string `json:"landingPage"`
	TimeZone    string `json:"timeZone"`
	TimeFormat  string `json:"timeFormat"`
	DateFormat  string `json:"dateFormat"`
	Timestamps  string `json:"timestamps"`
	PageSize    int    `json:"pageSize"`
}

// overridable are the fields a user may set for themselves when the org leaves them unlocked; the
// rest of the appearance/regional set is org-only. Each maps to its "follow org" sentinel.
var overridable = map[string]string{"theme": "org", "font": "org", "textSize": "org", "landingPage": "org"}

// resolve returns the effective preferences (org defaults under the user's own overrides, honouring
// the locks) and the lock map the account screen shows. Locked fields always take the org value.
func resolve(user preferences, def orgDefaults, locks map[string]bool) (preferences, map[string]bool) {
	eff := user
	pick := func(field, userVal, orgVal, sentinel string) string {
		if locks[field] || userVal == sentinel {
			return orgVal
		}
		return userVal
	}
	eff.Theme = pick("theme", user.Theme, orDefault(def.Theme, "system"), "org")
	eff.Font = pick("font", user.Font, orDefault(def.Font, "org"), "org")
	eff.TextSize = pick("textSize", user.TextSize, orDefault(def.TextSize, "default"), "org")
	eff.LandingPage = pick("landingPage", user.LandingPage, orDefault(def.LandingPage, "dashboard"), "org")
	eff.TimeZone = pick("timeZone", user.TimeZone, def.TimeZone, "")
	eff.TimeFormat = pick("timeFormat", user.TimeFormat, orDefault(def.TimeFormat, "auto"), "")
	eff.DateFormat = pick("dateFormat", user.DateFormat, orDefault(def.DateFormat, "medium"), "")
	eff.Timestamps = pick("timestamps", user.Timestamps, orDefault(def.Timestamps, "relative"), "")
	// PageSize is an int: 0 (or a locked field) follows the org default, which itself falls back to 10.
	if locks["pageSize"] || user.PageSize == 0 {
		eff.PageSize = orDefaultInt(def.PageSize, 10)
	} else {
		eff.PageSize = user.PageSize
	}
	lockMap := map[string]bool{}
	for _, f := range []string{"theme", "font", "textSize", "landingPage", "timeZone", "timeFormat", "dateFormat", "timestamps", "pageSize"} {
		lockMap[f] = locks[f]
	}
	return eff, lockMap
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func orDefaultInt(v, d int) int {
	if v == 0 {
		return d
	}
	return v
}

// orgPrefContext reads the org appearance/regional defaults and their locks; a brand-new install
// with no settings row falls back to the shipped defaults with timezone and format locked.
func (s *Server) orgPrefContext(c *call) (orgDefaults, map[string]bool, error) {
	var def orgDefaults
	locks := map[string]bool{"timeZone": true, "timeFormat": true, "dateFormat": true, "timestamps": true}
	set, err := store.GetOrgSettings(c.ctx(), s.pool)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return def, locks, nil
		}
		return def, nil, err
	}
	_ = json.Unmarshal(set.Defaults, &def)
	parsed := map[string]bool{}
	if json.Unmarshal(set.Locks, &parsed) == nil {
		locks = parsed
	}
	return def, locks, nil
}

// ianaZone is the shape of a zone name; the browser's Intl judges whether it exists, since the
// server image carries no zone database.
var ianaZone = regexp.MustCompile(`^(UTC|[A-Za-z][A-Za-z_]*(/[A-Za-z0-9_+-]+){1,2})$`)

func (p preferences) check() error {
	enum := map[string]struct {
		got  string
		want []string
	}{
		"theme": {p.Theme, []string{"org", "system", "light", "dark"}}, "font": {p.Font, []string{"org", "geist", "montserrat", "system"}},
		"textSize":   {p.TextSize, []string{"org", "xsmall", "small", "compact", "default", "large"}},
		"motion":     {p.Motion, []string{"system", "reduce", "full"}},
		"timeFormat": {p.TimeFormat, []string{"auto", "12h", "24h"}}, "timestamps": {p.Timestamps, []string{"relative", "absolute"}},
		"dateFormat": {p.DateFormat, []string{"medium", "iso", "dmy", "mdy"}}, "landingPage": {p.LandingPage, []string{"org", "dashboard", "pipelines", "overview"}},
		"logFontSize": {p.LogFontSize, []string{"small", "normal", "large"}},
	}
	for name, e := range enum {
		if !slices.Contains(e.want, e.got) {
			return badRequest("%s must be one of %v", name, e.want)
		}
	}
	// 0 follows the organization default; otherwise one of the offered sizes.
	if !slices.Contains([]int{0, 10, 50, 100}, p.PageSize) {
		return badRequest("pageSize must be 0 (organization default), 10, 50 or 100")
	}
	if p.TimeZone != "" && !ianaZone.MatchString(p.TimeZone) {
		return badRequest("timeZone must be empty or a zone name such as Asia/Jakarta")
	}
	if utf8.RuneCountInString(p.DefaultProject) > 100 {
		return badRequest("defaultProject is over 100 characters")
	}
	return nil
}

// prefsResponse is the read shape (rebrand R2): the flat fields are the effective values the whole
// SPA reads; overrides is the user's own stored choices (with the "org" sentinel) for the account
// editor; locked says which appearance/regional fields the organization locks.
type prefsResponse struct {
	preferences
	Overrides preferences     `json:"overrides"`
	Locked    map[string]bool `json:"locked"`
}

// myPreferences returns the caller's effective preferences (org defaults under their own
// overrides), their raw overrides and the org lock map.
func (s *Server) myPreferences(c *call) error {
	stored := defaultPreferences()
	raw, err := store.UserPreferences(c.ctx(), s.pool, c.p.User.ID)
	if err != nil {
		return err
	}
	if raw != nil {
		_ = json.Unmarshal(raw, &stored) // a document this server wrote; a field it no longer knows is dropped
	}
	def, locks, err := s.orgPrefContext(c)
	if err != nil {
		return err
	}
	eff, lockMap := resolve(stored, def, locks)
	writeJSON(c.w, http.StatusOK, prefsResponse{preferences: eff, Overrides: stored, Locked: lockMap})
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
	// A locked field cannot be made a personal override: force it back to its sentinel so a save
	// never freezes the current org value as the user's own (the account screen hides these anyway).
	_, locks, err := s.orgPrefContext(c)
	if err != nil {
		return err
	}
	for field, sentinel := range overridable {
		if locks[field] {
			switch field {
			case "theme":
				p.Theme = sentinel
			case "font":
				p.Font = sentinel
			case "textSize":
				p.TextSize = sentinel
			case "landingPage":
				p.LandingPage = sentinel
			}
		}
	}
	if locks["timeZone"] {
		p.TimeZone = ""
	}
	raw, _ := json.Marshal(p)
	id := c.p.User.ID
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		old, err := store.UserPreferences(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := store.SetUserPreferences(c.ctx(), tx, id, raw); err != nil {
			return err
		}
		return c.audit(tx, "user.preferences_update", "user", strconv.FormatInt(id, 10), changed(map[string]any{}, old, p))
	})
	if err != nil {
		return err
	}
	def, _, err := s.orgPrefContext(c)
	if err != nil {
		return err
	}
	eff, lockMap := resolve(p, def, locks)
	writeJSON(c.w, http.StatusOK, prefsResponse{preferences: eff, Overrides: p, Locked: lockMap})
	return nil
}
