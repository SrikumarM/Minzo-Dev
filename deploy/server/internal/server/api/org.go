// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// orgRoutes declares the organization tier (rebrand R2–R4): a public identity endpoint the
// sign-in page and the browser tab read with no session, the logo served same-origin (the CSP's
// img-src allows only 'self'), and the settings and brandings an admin manages.
func (s *Server) orgRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Global}, h: h}
	}
	// img marks a public logo GET the browser loads as an <img>/favicon: exempt from the CSRF header.
	img := func(rt route) route { rt.image = true; return rt }
	return []route{
		r("GET", "/api/org/identity", rbac.Public, s.orgIdentity),
		img(r("GET", "/api/org/logo", rbac.Public, s.orgLogo)),
		r("GET", "/api/org/settings", rbac.OrgView, s.orgSettings),
		critical("org.settings", r("PUT", "/api/org/settings", rbac.OrgSettingsManage, s.setOrgSettings)),
		// Outgoing email (SMTP) settings, moved off the environment into the database (migration 0060).
		r("GET", "/api/org/smtp", rbac.OrgView, s.orgSMTP),
		critical("org.settings", r("PUT", "/api/org/smtp", rbac.OrgSettingsManage, s.setOrgSMTP)),
		r("POST", "/api/org/smtp/test", rbac.OrgSettingsManage, s.testOrgSMTP),
		// The MCP endpoint switch, moved off MZ_MCP_ENABLED into the database (migration 0063).
		r("GET", "/api/org/mcp", rbac.OrgView, s.orgMCP),
		critical("org.settings", r("PUT", "/api/org/mcp", rbac.OrgSettingsManage, s.setOrgMCP)),
		r("POST", "/api/org/logo", rbac.OrgSettingsManage, s.uploadOrgLogo),
		r("DELETE", "/api/org/logo", rbac.OrgSettingsManage, s.deleteOrgLogo),
		// Applying a branding and setting the organization default are branding actions, not
		// org-settings ones (rebrand): their own narrow routes under branding.manage, so a role can
		// manage brandings without the appearance and regional defaults.
		r("PUT", "/api/org/active-branding", rbac.BrandingManage, s.setActiveBranding),
		r("PUT", "/api/org/default-branding", rbac.BrandingManage, s.setDefaultBranding),
		r("GET", "/api/org/brandings", rbac.BrandingView, s.listBrandings),
		r("POST", "/api/org/brandings", rbac.BrandingManage, s.createBranding),
		r("PUT", "/api/org/brandings/{id}", rbac.BrandingManage, s.updateBranding),
		r("DELETE", "/api/org/brandings/{id}", rbac.BrandingManage, s.deleteBranding),
		// Each branding carries its own logo (served same-origin, like the org logo). The GET is
		// public so the active branding's mark paints on the sign-in page before any session.
		img(r("GET", "/api/org/brandings/{id}/logo", rbac.Public, s.brandingLogo)),
		r("POST", "/api/org/brandings/{id}/logo", rbac.BrandingManage, s.uploadBrandingLogo),
		r("DELETE", "/api/org/brandings/{id}/logo", rbac.BrandingManage, s.deleteBrandingLogo),
	}
}

const maxLogoBytes = 256 << 10 // 256 KiB; the logo rides in every /api/org/identity response path

var (
	radiusShape = regexp.MustCompile(`^[0-9]{1,2}px$`)
	fonts       = []string{"geist", "montserrat", "system"}
)

// identityJSON is the public shape: the name, the logo URL when one is set, and the active
// branding's tokens so the sign-in page and bootstrap paint the right look before any component
// renders. It never exposes counts, user lists or anything sensitive.
type identityJSON struct {
	AppName  string         `json:"appName"`
	Product  string         `json:"product"`
	LogoURL  *string        `json:"logoUrl"`
	Branding brandingTokens `json:"branding"`
}

type brandingTokens struct {
	Font   string          `json:"font"`
	Radius string          `json:"radius"`
	Light  json.RawMessage `json:"light"`
	Dark   json.RawMessage `json:"dark"`
}

func (s *Server) orgIdentity(c *call) error {
	set, err := store.GetOrgSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	b, err := store.GetBranding(c.ctx(), s.pool, set.ActiveBrandingID)
	if err != nil {
		return err
	}
	// The name and logo come from the active branding (each branding carries its own identity), so
	// switching the active branding switches the whole look, name and mark together.
	out := identityJSON{AppName: b.AppName, Product: productSlug(b.AppName), Branding: brandingTokens{Font: b.Font, Radius: b.Radius, Light: b.Light, Dark: b.Dark}}
	if b.HasLogo {
		u := "/api/org/brandings/" + strconv.FormatInt(b.ID, 10) + "/logo"
		out.LogoURL = &u
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

// productSlug is the agent's product name for an application name: what the install scripts name
// the agent's file (<slug>-client), and so its service, service account and folders. Lower case,
// letters, digits and single hyphens, starting with a letter, at most 20 characters; the shipped
// "Minzo Dev", or a name with no letter, is "minzo", which keeps an unbranded install unchanged.
func productSlug(appName string) string {
	if strings.EqualFold(strings.TrimSpace(appName), "Minzo Dev") {
		return "minzo"
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(appName) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9' && b.Len() > 0:
			if dash {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		case b.Len() > 0:
			dash = true
		}
		if b.Len() >= 20 {
			break
		}
	}
	s := strings.TrimRight(b.String()[:min(b.Len(), 20)], "-")
	if s == "" {
		return "minzo"
	}
	return s
}

func (s *Server) orgLogo(c *call) error {
	data, typ, err := store.Logo(c.ctx(), s.pool)
	if err != nil || data == nil {
		return notFound("logo")
	}
	return serveImage(c, data, typ)
}

// serveImage writes image bytes with a content hash ETag and no-cache revalidation, so a changed
// logo shows at once while an unchanged one answers 304.
func serveImage(c *call, data []byte, typ string) error {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	if match := c.r.Header.Get("If-None-Match"); match == etag {
		c.w.WriteHeader(http.StatusNotModified)
		return nil
	}
	c.w.Header().Set("Content-Type", typ)
	c.w.Header().Set("ETag", etag)
	c.w.Header().Set("Cache-Control", "no-cache")
	c.w.WriteHeader(http.StatusOK)
	_, _ = c.w.Write(data)
	return nil
}

func (s *Server) orgSettings(c *call) error {
	set, err := store.GetOrgSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, set)
	return nil
}

func (s *Server) setOrgSettings(c *call) error {
	var in store.OrgSettings
	if err := decode(c, &in); err != nil {
		return err
	}
	name := in.AppName
	if n := utf8.RuneCountInString(name); n < 1 || n > 60 {
		return badRequest("appName must be 1 to 60 characters")
	}
	if err := checkDefaults(in.Defaults); err != nil {
		return err
	}
	if !json.Valid(in.Locks) {
		return badRequest("locks must be an object")
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		old, err := store.GetOrgSettings(c.ctx(), tx)
		if err != nil {
			return err
		}
		if err := store.UpdateOrgSettings(c.ctx(), tx, in, c.p.User.ID); err != nil {
			return err
		}
		now, err := store.GetOrgSettings(c.ctx(), tx)
		if err != nil {
			return err
		}
		return c.audit(tx, "org.settings_update", "org", "settings", changed(map[string]any{"appName": name}, old, now))
	})
	if err != nil {
		if fkViolation(err) {
			return badRequest("activeBrandingId or defaultBrandingId is not a branding")
		}
		return err
	}
	return s.orgSettings(c)
}

type mcpJSON struct {
	// Enabled is a pointer so a PUT without it is refused, not read as false.
	Enabled *bool `json:"enabled"`
}

func (s *Server) orgMCP(c *call) error {
	on, err := store.MCPEnabled(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, mcpJSON{Enabled: &on})
	return nil
}

func (s *Server) setOrgMCP(c *call) error {
	var in mcpJSON
	if err := decode(c, &in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return badRequest("enabled must be true or false")
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		was, err := store.MCPEnabled(c.ctx(), tx)
		if err != nil {
			return err
		}
		if err := store.SetMCPEnabled(c.ctx(), tx, *in.Enabled, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "org.mcp_update", "org", "mcp", changed(map[string]any{"enabled": *in.Enabled}, mcpJSON{&was}, in))
	})
	if err != nil {
		return err
	}
	return s.orgMCP(c)
}

func (s *Server) uploadOrgLogo(c *call) error {
	data, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, maxLogoBytes+1))
	if err != nil {
		return badRequest("the logo is larger than 256 KB")
	}
	typ := sniffImage(data)
	if typ == "" {
		return badRequest("the logo must be a PNG, JPEG or WebP image")
	}
	if len(data) > maxLogoBytes {
		return badRequest("the logo is larger than 256 KB")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.SetLogo(c.ctx(), tx, data, typ, c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "org.logo_update", "org", "logo", map[string]any{"type": typ, "bytes": len(data)})
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"logoUrl": "/api/org/logo", "logoType": typ})
	return nil
}

func (s *Server) deleteOrgLogo(c *call) error {
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := store.SetLogo(c.ctx(), tx, nil, "", c.p.User.ID); err != nil {
			return err
		}
		return c.audit(tx, "org.logo_delete", "org", "logo", nil)
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// listBrandings carries the active and default branding ids beside the list, so the Branding tab
// marks the active and default rows and applies a branding with branding.view alone, never needing
// org.view to read the settings row (rebrand).
func (s *Server) listBrandings(c *call) error {
	list, err := store.ListBrandings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	set, err := store.GetOrgSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": list, "activeBrandingId": set.ActiveBrandingID, "defaultBrandingId": set.DefaultBrandingID})
	return nil
}

// setActiveBranding applies a branding, re-skinning every screen; setDefaultBranding sets the
// organization default. Both are branding.manage actions (rebrand): a narrow write of the one id,
// so applying a branding is not an org-settings change. An id that is not a branding trips the
// foreign key.
func (s *Server) setActiveBranding(c *call) error  { return s.setBrandingSelection(c, false) }
func (s *Server) setDefaultBranding(c *call) error { return s.setBrandingSelection(c, true) }

func (s *Server) setBrandingSelection(c *call, def bool) error {
	var b struct {
		BrandingID int64 `json:"brandingId,string"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	action, write := "org.active_branding_update", store.SetActiveBranding
	if def {
		action, write = "org.default_branding_update", store.SetDefaultBranding
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		if e := write(c.ctx(), tx, b.BrandingID, c.p.User.ID); e != nil {
			return e
		}
		return c.audit(tx, action, "org", "settings", map[string]any{"brandingId": b.BrandingID})
	})
	if fkViolation(err) {
		return badRequest("brandingId is not a branding")
	}
	if err != nil {
		return err
	}
	return s.orgSettings(c)
}

// brandingInput is what a create or edit sends: no id, is-seeded or timestamps, which the server owns.
type brandingInput struct {
	Name    string          `json:"name"`
	AppName string          `json:"appName"`
	Font    string          `json:"font"`
	Radius  string          `json:"radius"`
	Light   json.RawMessage `json:"light"`
	Dark    json.RawMessage `json:"dark"`
}

func (in brandingInput) check() (store.Branding, error) {
	b := store.Branding{Name: in.Name, AppName: in.AppName, Font: in.Font, Radius: in.Radius, Light: in.Light, Dark: in.Dark}
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > 60 {
		return b, badRequest("name must be 1 to 60 characters")
	}
	if n := utf8.RuneCountInString(in.AppName); n < 1 || n > 60 {
		return b, badRequest("appName must be 1 to 60 characters")
	}
	if !slices.Contains(fonts, in.Font) {
		return b, badRequest("font must be one of %v", fonts)
	}
	if !radiusShape.MatchString(in.Radius) {
		return b, badRequest("radius must be a pixel value such as 8px")
	}
	if err := checkTokens(in.Light); err != nil {
		return b, err
	}
	if err := checkTokens(in.Dark); err != nil {
		return b, err
	}
	return b, nil
}

// checkAppName holds a new or changed application name to what productSlug can keep: it names agents
// too, so it is never cut and never has two spaces or symbols in a row. lib/branding.js
// appNameProblem says the same in the form.
func checkAppName(name string) error {
	if utf8.RuneCountInString(name) > 20 {
		return badRequest("appName must be at most 20 characters, spaces and symbols included")
	}
	symbol := false
	for _, r := range name {
		was := symbol
		symbol = !unicode.In(r, unicode.L, unicode.M, unicode.N)
		if was && symbol {
			return badRequest("appName must not have two spaces or symbols in a row")
		}
	}
	return nil
}

func (s *Server) createBranding(c *call) error {
	var in brandingInput
	if err := decode(c, &in); err != nil {
		return err
	}
	b, err := in.check()
	if err != nil {
		return err
	}
	if err := checkAppName(b.AppName); err != nil {
		return err
	}
	var id int64
	err = s.tx(c, func(tx pgx.Tx) error {
		var e error
		if id, e = store.CreateBranding(c.ctx(), tx, b, c.p.User.ID); e != nil {
			return e
		}
		return c.audit(tx, "org.branding_create", "branding", strconv.FormatInt(id, 10), map[string]any{"name": b.Name})
	})
	if errors.Is(err, store.ErrConflict) {
		return refused(http.StatusConflict, "name_taken", "a branding named %q already exists", b.Name)
	}
	if err != nil {
		return err
	}
	out, err := store.GetBranding(c.ctx(), s.pool, id)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

func (s *Server) updateBranding(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	var in brandingInput
	if err := decode(c, &in); err != nil {
		return err
	}
	b, err := in.check()
	if err != nil {
		return err
	}
	b.ID = id
	err = s.tx(c, func(tx pgx.Tx) error {
		old, err := store.GetBranding(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if b.AppName != old.AppName { // a name saved before this rule stays until someone changes it
			if err := checkAppName(b.AppName); err != nil {
				return err
			}
		}
		if err := store.UpdateBranding(c.ctx(), tx, b); err != nil {
			return err
		}
		now, err := store.GetBranding(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		return c.audit(tx, "org.branding_update", "branding", strconv.FormatInt(id, 10), changed(map[string]any{"name": b.Name}, old, now))
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		return refused(http.StatusConflict, "name_taken", "a branding named %q already exists", b.Name)
	case errors.Is(err, store.ErrNotFound):
		return notFound("branding")
	case err != nil:
		return err
	}
	out, err := store.GetBranding(c.ctx(), s.pool, id)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, out)
	return nil
}

func (s *Server) deleteBranding(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if e := store.DeleteBranding(c.ctx(), tx, id); e != nil {
			return e
		}
		return c.audit(tx, "org.branding_delete", "branding", strconv.FormatInt(id, 10), nil)
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		return refused(http.StatusConflict, "seeded", "a built-in branding cannot be deleted")
	case errors.Is(err, store.ErrNotFound):
		return notFound("branding")
	case err != nil:
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) brandingLogo(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	data, typ, err := store.BrandingLogo(c.ctx(), s.pool, id)
	if err != nil || data == nil {
		return notFound("logo")
	}
	return serveImage(c, data, typ)
}

func (s *Server) uploadBrandingLogo(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, maxLogoBytes+1))
	if err != nil {
		return badRequest("the logo is larger than 256 KB")
	}
	typ := sniffImage(data)
	if typ == "" {
		return badRequest("the logo must be a PNG, JPEG or WebP image")
	}
	if len(data) > maxLogoBytes {
		return badRequest("the logo is larger than 256 KB")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if e := store.SetBrandingLogo(c.ctx(), tx, id, data, typ); e != nil {
			return e
		}
		return c.audit(tx, "org.branding_logo_update", "branding", strconv.FormatInt(id, 10), map[string]any{"type": typ, "bytes": len(data)})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("branding")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"logoUrl": "/api/org/brandings/" + strconv.FormatInt(id, 10) + "/logo", "logoType": typ})
	return nil
}

func (s *Server) deleteBrandingLogo(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if e := store.SetBrandingLogo(c.ctx(), tx, id, nil, ""); e != nil {
			return e
		}
		return c.audit(tx, "org.branding_logo_delete", "branding", strconv.FormatInt(id, 10), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("branding")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// fkViolation reports whether err is a foreign-key breach (23503), such as pointing the active or
// default branding at an id that is not a branding.
func fkViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23503"
}

// sniffImage returns the media type of data by its magic bytes, or "" for anything but PNG, JPEG
// or WebP. SVG is refused: served same-origin it would be an XSS vector.
func sniffImage(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	}
	return ""
}

// checkTokens accepts a JSON object whose values are short colour strings; a branding stores only
// the tokens it overrides, so an empty object is valid.
func checkTokens(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return badRequest("light and dark must be objects of token name to colour")
	}
	if len(m) > 40 {
		return badRequest("a branding has at most 40 token overrides")
	}
	for k, v := range m {
		if len(k) > 20 || len(v) == 0 || len(v) > 40 {
			return badRequest("token %q has a bad name or value", k)
		}
	}
	return nil
}

// checkDefaults validates the org appearance and regional defaults, reusing the user-preference
// enums; "org" is allowed for font to mean "the active branding's font".
func checkDefaults(raw json.RawMessage) error {
	if !json.Valid(raw) {
		return badRequest("defaults must be an object")
	}
	var d struct {
		Theme, Font, TextSize, LandingPage, TimeFormat, DateFormat, Timestamps, TimeZone string
		PageSize                                                                         int
	}
	_ = json.Unmarshal(raw, &d)
	enum := map[string]struct {
		got  string
		want []string
	}{
		"theme": {d.Theme, []string{"system", "light", "dark"}}, "font": {d.Font, []string{"org", "geist", "montserrat", "system"}},
		"textSize":    {d.TextSize, []string{"xsmall", "small", "compact", "default", "large"}},
		"landingPage": {d.LandingPage, []string{"dashboard", "pipelines", "overview"}}, "timeFormat": {d.TimeFormat, []string{"auto", "12h", "24h"}},
		"dateFormat": {d.DateFormat, []string{"medium", "iso", "dmy", "mdy"}}, "timestamps": {d.Timestamps, []string{"relative", "absolute"}},
	}
	for name, e := range enum {
		if e.got != "" && !slices.Contains(e.want, e.got) {
			return badRequest("defaults.%s must be one of %v", name, e.want)
		}
	}
	if d.TimeZone != "" && !ianaZone.MatchString(d.TimeZone) {
		return badRequest("defaults.timeZone must be empty or a zone name such as Asia/Jakarta")
	}
	// 0 means "unset" (falls back to the shipped default of 10); otherwise one of the offered sizes.
	if !slices.Contains([]int{0, 10, 50, 100}, d.PageSize) {
		return badRequest("defaults.pageSize must be 10, 50 or 100")
	}
	return nil
}
