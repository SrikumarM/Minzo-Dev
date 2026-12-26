// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// The single sign-on sign-in: OpenID Connect (ADR 0048) and plain OAuth 2.0 (ADR 0062). The two
// kinds share this file because they share everything but how the provider is found and how the
// user is identified: OpenID Connect reads the issuer's discovery document and verifies a signed
// ID token, OAuth 2.0 uses the endpoints an admin typed and reads the account from the userinfo
// response. The authorization code exchange with PKCE, the state cookie, the user and group
// handling and the session are the same for both.
const (
	oidcSecretPurpose = "oidc.clientSecret"
	oidcLoginPurpose  = "oidc.login"
	oidcCookie        = "__Host-mz_oidc"
	callbackPath      = "/api/auth/oidc/callback"
)

func b64url(b []byte) string            { return base64.RawURLEncoding.EncodeToString(b) }
func unb64url(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// ssoRoutes declares the sign-in administration and the public sign-in routes; table appends them.
// GET /api/auth/oidc/callback is mounted outside the table: a provider's redirect sends no CSRF
// header.
func (s *Server) ssoRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Global}, h: h}
	}
	pending := func(rt route) route { rt.pending = true; return rt }
	sessionOnly := func(rt route) route { rt.SessionOnly = true; return rt }
	const prov = "/api/auth/providers"
	return []route{
		r("GET", "/api/auth/sso", rbac.Public, s.ssoButtons),
		r("POST", "/api/auth/oidc/{id}/start", rbac.Public, s.oidcStart),
		r("POST", "/api/auth/mfa", rbac.Public, s.mfaLogin),
		r("GET", prov, rbac.AuthView, s.oidcProviders),
		critical("signin.provider", r("POST", prov, rbac.AuthManage, s.saveOIDCProvider)),
		critical("signin.provider", r("PUT", prov+"/{id}", rbac.AuthManage, s.saveOIDCProvider)),
		critical("signin.provider", r("DELETE", prov+"/{id}", rbac.AuthManage, s.deleteOIDCProvider)),
		r("POST", prov+"/{id}/test", rbac.AuthManage, s.testOIDCProvider),
		// The sign-in settings row backs three tabs with three permissions (SSO, Security, MFA), so
		// the route cannot name one: it is Authenticated and each handler judges per field, as GET
		// /api/roles does for roles.view (rebrand). GET admits any of the three views; PUT needs a
		// manage to write at all, then each changed key its own manage.
		r("GET", "/api/auth/settings", rbac.Authenticated, s.authSettings),
		critical("signin.settings", r("PUT", "/api/auth/settings", rbac.Authenticated, s.setAuthSettings)),
		r("GET", "/api/mfa/users", rbac.MfaView, s.mfaUsers),
		pending(r("GET", "/api/me/mfa", rbac.Authenticated, s.myMFA)),
		pending(sessionOnly(r("POST", "/api/me/mfa", rbac.Authenticated, s.startMFA))),
		pending(sessionOnly(r("POST", "/api/me/mfa/confirm", rbac.Authenticated, s.confirmMFA))),
		sessionOnly(r("DELETE", "/api/me/mfa", rbac.Authenticated, s.disableMFA)),
		sessionOnly(r("POST", "/api/me/mfa/resync", rbac.Authenticated, s.resyncMyMFA)),
		sessionOnly(r("POST", "/api/me/mfa/reset", rbac.Authenticated, s.resetMyMFA)),
		sessionOnly(r("POST", "/api/users/{id}/mfa-resync", rbac.MfaManage, s.adminResyncMFA)),
		critical("user.mfa", sessionOnly(r("POST", "/api/users/{id}/mfa-reset", rbac.MfaManage, s.resetMFA))),
	}
}

// ssoButtons lists the enabled providers for the sign-in page: id and label only.
func (s *Server) ssoButtons(c *call) error {
	ps, err := store.ListOIDCProviders(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, p := range ps {
		if p.Enabled {
			out = append(out, map[string]any{"id": p.ID, "label": label(p)})
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"providers": out})
	return nil
}

func label(p store.OIDCProvider) string {
	if p.ButtonLabel != "" {
		return p.ButtonLabel
	}
	return "Sign in with " + p.Name
}

func (s *Server) oidcProviders(c *call) error {
	ps, err := store.ListOIDCProviders(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	if ps == nil {
		ps = []store.OIDCProvider{}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"items": ps, "redirectUri": s.redirectURI()})
	return nil
}

func (s *Server) redirectURI() string {
	return strings.TrimSuffix(s.opts.PublicURL, "/") + callbackPath
}

var (
	domainRule = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	claimRule  = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,100}$`)
	scopeRule  = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]+( [\x21\x23-\x5B\x5D-\x7E]+)*$`)
)

// checkKind checks the fields that belong to p's kind, and gives an OAuth 2.0 provider the
// identity namespace of its accounts, which an admin never types. The namespace follows the
// userinfo URL and the subject field on every save, exactly as an OpenID Connect namespace follows
// the issuer: what answers who a person is must be what their account is recorded under, or a
// holder of auth.manage could repoint userinfo at a server of their own, or read the subject from a
// field they can edit at the provider, and keep the namespace of the accounts the real one linked,
// which hands them a session as any of those people.
func checkKind(p *store.OIDCProvider) error {
	if !p.OAuth2() {
		if err := auth.CheckIssuer(p.Issuer); err != nil {
			return badRequest("%v", err)
		}
		if !slices.Contains(strings.Fields(p.Scopes), "openid") {
			return badRequest("the scopes of an OpenID Connect provider must include openid")
		}
		// An OpenID Connect row holds none of the OAuth 2.0 fields, whatever the body sent: a
		// stored endpoint nothing reads would mislead the next reader of the row.
		p.AuthURL, p.TokenURL, p.UserinfoURL, p.TrustEmail = "", "", "", false
		return nil
	}
	for _, u := range []string{p.AuthURL, p.TokenURL, p.UserinfoURL} {
		if err := auth.CheckEndpoint(u); err != nil {
			return badRequest("%v", err)
		}
	}
	if p.TokenAuth != store.AuthBasic && p.TokenAuth != store.AuthPost {
		return badRequest("token endpoint authentication must be %q or %q", store.AuthBasic, store.AuthPost)
	}
	if !claimRule.MatchString(p.SubClaim) {
		return badRequest("the subject field must be a claim name of letters, digits and _ . : / -")
	}
	for _, name := range []string{p.EmailClaim, p.NameClaim, p.UsernameClaim} {
		if name != "" && !claimRule.MatchString(name) {
			return badRequest("each userinfo field must be a claim name of letters, digits and _ . : / -")
		}
	}
	p.Issuer = store.OAuth2Issuer(p.UserinfoURL, p.SubClaim)
	return nil
}

// endpoints says where p's authorization and token endpoints are: for an OpenID Connect provider
// the issuer's discovery document, fetched and cached; for an OAuth 2.0 provider the stored
// endpoints, so nothing is fetched before the browser is sent anywhere.
func (s *Server) endpoints(ctx context.Context, p store.OIDCProvider) (auth.Discovery, error) {
	if p.OAuth2() {
		return auth.Discovery{AuthorizationEndpoint: p.AuthURL, TokenEndpoint: p.TokenURL,
			TokenAuthMethods: []string{p.TokenAuth}}, nil
	}
	return s.oidc.Discover(ctx, p.Issuer, p.AllowPrivate)
}

// claimMap is p's userinfo field names.
func claimMap(p store.OIDCProvider) auth.ClaimMap {
	return auth.ClaimMap{Subject: p.SubClaim, Email: p.EmailClaim, Name: p.NameClaim,
		Username: p.UsernameClaim, TrustEmail: p.TrustEmail}
}

// saveOIDCProvider creates a provider (POST) or replaces one (PUT). An empty clientSecret on PUT
// keeps the stored one.
func (s *Server) saveOIDCProvider(c *call) error {
	var b struct {
		Kind           string            `json:"kind"`
		Name           string            `json:"name"`
		Issuer         string            `json:"issuer"`
		ClientID       string            `json:"clientId"`
		ClientSecret   string            `json:"clientSecret"`
		Scopes         string            `json:"scopes"`
		ButtonLabel    string            `json:"buttonLabel"`
		Enabled        bool              `json:"enabled"`
		AllowedDomains []string          `json:"allowedDomains"`
		GroupClaim     string            `json:"groupClaim"`
		GroupRoles     []store.GroupRole `json:"groupRoles"`
		AutoCreate     bool              `json:"autoCreate"`
		LinkByEmail    bool              `json:"linkByEmail"`
		AllowPrivate   bool              `json:"allowPrivate"`

		AuthURL       string `json:"authUrl"`
		TokenURL      string `json:"tokenUrl"`
		UserinfoURL   string `json:"userinfoUrl"`
		TokenAuth     string `json:"tokenAuth"`
		SubClaim      string `json:"subClaim"`
		EmailClaim    string `json:"emailClaim"`
		NameClaim     string `json:"nameClaim"`
		UsernameClaim string `json:"usernameClaim"`
		TrustEmail    bool   `json:"trustEmail"`
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	p := store.OIDCProvider{Kind: strings.TrimSpace(b.Kind), Name: strings.TrimSpace(b.Name), Issuer: strings.TrimSpace(b.Issuer),
		ClientID: strings.TrimSpace(b.ClientID), Scopes: strings.Join(strings.Fields(b.Scopes), " "),
		ButtonLabel: strings.TrimSpace(b.ButtonLabel), Enabled: b.Enabled, GroupClaim: strings.TrimSpace(b.GroupClaim),
		AutoCreate: b.AutoCreate, LinkByEmail: b.LinkByEmail, AllowPrivate: b.AllowPrivate,
		AuthURL: strings.TrimSpace(b.AuthURL), TokenURL: strings.TrimSpace(b.TokenURL), UserinfoURL: strings.TrimSpace(b.UserinfoURL),
		TokenAuth: strings.TrimSpace(b.TokenAuth), SubClaim: strings.TrimSpace(b.SubClaim), EmailClaim: strings.TrimSpace(b.EmailClaim),
		NameClaim: strings.TrimSpace(b.NameClaim), UsernameClaim: strings.TrimSpace(b.UsernameClaim), TrustEmail: b.TrustEmail}
	// A body that names no kind is an OpenID Connect provider: that is what every provider was
	// before ADR 0062, and what the fields of such a body describe.
	if p.Kind == "" {
		p.Kind = store.KindOIDC
	}
	if p.Kind != store.KindOIDC && p.Kind != store.KindOAuth2 {
		return badRequest("kind must be %q or %q", store.KindOIDC, store.KindOAuth2)
	}
	if p.Scopes == "" && !p.OAuth2() {
		p.Scopes = "openid profile email"
	}
	if p.OAuth2() {
		if p.TokenAuth == "" {
			p.TokenAuth = store.AuthBasic
		}
		if p.SubClaim == "" {
			p.SubClaim = "sub"
		}
	}
	for _, d := range b.AllowedDomains {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if !domainRule.MatchString(d) || len(d) > 253 {
			return badRequest("allowed email domain %q is not a domain name", d)
		}
		p.AllowedDomains = append(p.AllowedDomains, d)
	}
	switch {
	case p.Name == "" || len(p.Name) > 100:
		return badRequest("name must be 1 to 100 characters")
	case p.ClientID == "" || len(p.ClientID) > 500:
		return badRequest("client id must be 1 to 500 characters")
	case len(b.ClientSecret) > 1000:
		return badRequest("client secret must be at most 1000 characters")
	case !scopeRule.MatchString(p.Scopes) || len(p.Scopes) > 500:
		return badRequest("scopes must be space-separated")
	case len(p.ButtonLabel) > 100:
		return badRequest("button label must be at most 100 characters")
	case p.GroupClaim != "" && !claimRule.MatchString(p.GroupClaim):
		return badRequest("group claim must be a claim name of letters, digits and _ . : / -")
	case len(b.AllowedDomains) > 50 || len(b.GroupRoles) > 200:
		return badRequest("at most 50 allowed domains and 200 group mappings")
	case len(b.GroupRoles) > 0 && p.GroupClaim == "":
		return badRequest("group mappings need a group claim name")
	}
	if err := checkKind(&p); err != nil {
		return err
	}
	roles, _, err := store.Matrix(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	for _, g := range b.GroupRoles {
		g.Group, g.Project = strings.TrimSpace(g.Group), strings.TrimSpace(g.Project)
		if g.Group == "" || len(g.Group) > 256 {
			return badRequest("a mapped group must be 1 to 256 characters")
		}
		if !slices.ContainsFunc(roles, func(r store.Role) bool { return r.ID == g.Role }) {
			return badRequest("role %q does not exist", g.Role)
		}
		if g.Project != "" {
			if err := c.project(&g.Project); err != nil {
				return err
			}
			if ps, err := store.ListProjects(c.ctx(), s.pool, []string{g.Project}, 0, 1); err != nil || len(ps) == 0 {
				if err != nil {
					return err
				}
				return badRequest("project %q does not exist", g.Project)
			}
		}
		p.GroupRoles = append(p.GroupRoles, g)
	}
	id, _ := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	p.ID = id
	if c.r.Method == http.MethodPut && id == 0 {
		return notFound("provider")
	}
	if b.ClientSecret != "" {
		p.Secret = s.opts.Sealer.Seal(oidcSecretPurpose, []byte(b.ClientSecret))
	} else if id == 0 {
		return badRequest("client secret is required")
	}
	// A group-to-role mapping grants that role to whoever signs in with the group, so hold it to the
	// same escalation and approver guards as assigning the role to a user (ADR 0022). Without this an
	// auth.manage holder could map a group they control to admin and self-provision Admin.
	var mapped []store.Assignment
	for _, g := range p.GroupRoles {
		mapped = append(mapped, store.Assignment{Role: g.Role, Project: g.Project})
	}
	if err := s.coversRoles(c, mapped); err != nil {
		return err
	}
	// Linking by email lets the provider say who owns an account, an Admin's too (ssoNewUser). And every
	// provider shares one redirect URI, so the token endpoint of an enabled provider, typed for OAuth 2.0
	// or found from an OpenID Connect issuer, can be sent the code another provider issued to whoever
	// clicked its button (a mix-up). So a caller who could not give the Admin role could take one with a
	// provider, or a server, of their own: a new provider, enabling one, or moving where one sends codes
	// needs every permission of the Admin role, also while it is off, since an Admin may turn it back on
	// without seeing that it moved. Anyone with auth.manage may still turn one off or edit the rest.
	admin := s.coversRoles(c, []store.Assignment{globalAdmin}) == nil
	adminOnly := func(old *store.OIDCProvider) error {
		if admin {
			return nil
		}
		if old == nil || old.Issuer != p.Issuer || old.AuthURL != p.AuthURL || old.TokenURL != p.TokenURL ||
			old.UserinfoURL != p.UserinfoURL || old.AllowPrivate != p.AllowPrivate ||
			p.Enabled && (!old.Enabled || p.LinkByEmail || p.OAuth2()) {
			return refused(http.StatusForbidden, "escalation", "a sign-in provider receives the sign-in codes of the people who use it "+
				"and can open their accounts, so only someone who holds every permission of the Admin role can add one, turn one on, "+
				"or change its issuer, endpoints or private network setting")
		}
		return nil
	}
	if id == 0 {
		if err := adminOnly(nil); err != nil {
			return err
		}
	}
	var old store.OIDCProvider
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if id != 0 {
			if old, err = store.GetOIDCProvider(c.ctx(), tx, id); err != nil {
				return err
			}
			if err := adminOnly(&old); err != nil {
				return err
			}
			if old.Kind != p.Kind {
				// The issuer namespaces the accounts linked to this provider, and the two kinds
				// cannot share one: an OAuth 2.0 subject must never reach an account an OpenID
				// Connect token linked. A changed kind is therefore a new provider.
				return badRequest("the kind of a provider cannot be changed; add a provider of the other kind instead")
			}
			// The stored secret goes to the token endpoint (OpenID Connect finds it from the issuer), so
			// it may only go where it was given for: a new destination needs the secret typed again.
			moved := old.Issuer != p.Issuer
			if p.OAuth2() {
				moved = old.TokenURL != p.TokenURL
			}
			if b.ClientSecret == "" && moved {
				return badRequest("a changed issuer or token URL needs the client secret again")
			}
		}
		for _, a := range mapped {
			if err := store.CheckPlace(c.ctx(), tx, a); err != nil {
				return badPlace(err)
			}
		}
		if err = approverRole(c, tx, mapped); err != nil {
			return err
		}
		if p.ID, err = store.SaveOIDCProvider(c.ctx(), tx, p); err != nil {
			return err
		}
		action := map[bool]string{true: "auth.oidc_provider_create", false: "auth.oidc_provider_update"}[id == 0]
		// the secret is never audited; only whether it changed
		data := map[string]any{"kind": p.Kind, "name": p.Name, "issuer": p.Issuer,
			"clientId": p.ClientID, "enabled": p.Enabled, "secretChanged": b.ClientSecret != "", "autoCreate": p.AutoCreate,
			"linkByEmail": p.LinkByEmail, "allowPrivate": p.AllowPrivate, "groupRoles": len(p.GroupRoles)}
		now, err := store.GetOIDCProvider(c.ctx(), tx, p.ID)
		if err != nil {
			return err
		}
		if id == 0 {
			now.ID, now.Updated = 0, old.Updated
			changed(data, map[string]any{}, now)
		} else {
			now.Updated = old.Updated
			changed(data, old, now)
		}
		return c.audit(tx, action, "oidc_provider", itoa(p.ID), data)
	})
	if errors.Is(err, store.ErrConflict) {
		return conflictErr("a provider named %s exists", p.Name)
	}
	if errors.Is(err, store.ErrNotFound) {
		return notFound("provider")
	}
	if err != nil {
		return err
	}
	s.oidc.Forget(old.Issuer)
	s.oidc.Forget(p.Issuer)
	p, err = store.GetOIDCProvider(c.ctx(), c.db(), p.ID)
	if err != nil {
		return err
	}
	writeJSON(c.w, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[id == 0], p)
	return nil
}

func (s *Server) deleteOIDCProvider(c *call) error {
	id, _ := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	err := s.tx(c, func(tx pgx.Tx) error {
		p, err := store.GetOIDCProvider(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := store.DeleteOIDCProvider(c.ctx(), tx, id); err != nil {
			return err
		}
		s.oidc.Forget(p.Issuer)
		return c.audit(tx, "auth.oidc_provider_delete", "oidc_provider", itoa(id), map[string]any{"name": p.Name, "issuer": p.Issuer})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("provider")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// testOIDCProvider fetches the provider's discovery document afresh and reports its endpoints. An
// OAuth 2.0 provider has no discovery document, so it answers the stored endpoints and says that
// nothing was fetched: the authorization and token endpoints cannot be called without a user's
// code, and calling userinfo without one proves nothing.
func (s *Server) testOIDCProvider(c *call) error {
	id, _ := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	p, err := store.GetOIDCProvider(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return notFound("provider")
	}
	if err != nil {
		return err
	}
	if p.OAuth2() {
		writeJSON(c.w, http.StatusOK, map[string]any{"ok": true, "kind": p.Kind, "fetched": false,
			"authorizationEndpoint": p.AuthURL, "tokenEndpoint": p.TokenURL, "userinfoUrl": p.UserinfoURL})
		return nil
	}
	s.oidc.Forget(p.Issuer)
	ctx, cancel := context.WithTimeout(c.ctx(), 20*time.Second)
	defer cancel()
	d, err := s.oidc.Discover(ctx, p.Issuer, p.AllowPrivate)
	if err != nil {
		writeJSON(c.w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"ok": true, "kind": p.Kind, "fetched": true,
		"authorizationEndpoint": d.AuthorizationEndpoint, "tokenEndpoint": d.TokenEndpoint, "jwksUri": d.JWKSURI})
	return nil
}

// authPolicyTTL is how long a replica may answer from its cached sign-in policy. It is the
// staleness bound of the whole feature: a policy saved on one replica reaches the others within
// it (ADR 0057).
const authPolicyTTL = 5 * time.Second

type cachedPolicy struct {
	settings store.AuthSettings
	read     time.Time
}

// policy returns the sign-in policy, from this replica's cache while it is younger than
// authPolicyTTL. The policy is read on nearly every request, so it is not fetched each time.
func (s *Server) policy(ctx context.Context) (store.AuthSettings, error) {
	if c := s.authPolicy.Load(); c != nil && time.Since(c.read) < authPolicyTTL {
		return c.settings, nil
	}
	st, err := store.GetAuthSettings(ctx, s.pool)
	if err != nil {
		return store.AuthSettings{}, err
	}
	s.authPolicy.Store(&cachedPolicy{settings: st, read: time.Now()})
	return st, nil
}

func (s *Server) authSettings(c *call) error {
	// The route is Authenticated; the three tabs that read this row each hold a different view, so
	// admit any of them and refuse a caller with none (rebrand).
	if !c.p.Can(rbac.AuthView, "") && !c.p.Can(rbac.SecurityView, "") && !c.p.Can(rbac.MfaView, "") {
		return missing(rbac.SecurityView)
	}
	st, err := store.GetAuthSettings(c.ctx(), s.pool)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, st)
	return nil
}

// setAuthSettings saves the sign-in settings and the policy. The body is decoded onto the stored
// row, so a call that names one key leaves the rest alone. Every number is refused outside the
// range store.AuthRanges gives it: these settings replaced constants a holder of auth.manage
// could not weaken, and none of them may be switched off or widened without limit.
func (s *Server) setAuthSettings(c *call) error {
	// A floor first: only a sign-in manager writes at all, so a caller with no manage cannot store a
	// no-op (which still writes and audits).
	if !c.p.Can(rbac.SecurityManage, "") && !c.p.Can(rbac.MfaManage, "") {
		return missing(rbac.SecurityManage)
	}
	var body json.RawMessage
	if err := decode(c, &body); err != nil {
		return err
	}
	var b store.AuthSettings
	err := s.tx(c, func(tx pgx.Tx) error {
		before, err := store.LockAuthSettings(c.ctx(), tx)
		if err != nil {
			return err
		}
		b = before
		if err := unmarshal(bytes.NewReader(body), &b); err != nil {
			return err
		}
		if err := store.CheckAuthSettings(b); err != nil {
			return badRequest("%s", err.Error())
		}
		// The route is Authenticated; each field of this row belongs to a different tab and permission, so
		// each changed key needs its own manage: the MFA requirement mfa.manage, every policy field
		// security.manage (rebrand). Enforced before the write, so a refused key changes nothing.
		keys := store.AuthChanges(before, b)
		for _, k := range keys {
			need := rbac.SecurityManage
			if k == "requireMfa" {
				need = rbac.MfaManage
			}
			if !c.p.Can(need, "") {
				return missing(need)
			}
		}
		if err := store.SetAuthSettings(c.ctx(), tx, b); err != nil {
			return err
		}
		return c.audit(tx, "auth.settings_update", "auth_settings", "", changed(map[string]any{"requireMfa": b.RequireMFA, "changed": keys}, before, b))
	})
	if err != nil {
		return err
	}
	// This replica stops answering from the old policy at once; the others follow within
	// authPolicyTTL.
	s.authPolicy.Store(nil)
	writeJSON(c.w, http.StatusOK, b)
	return nil
}

// safeNext keeps a post-sign-in path only when it is a path on this site. Control characters and
// backslashes are refused anywhere: browsers drop tabs and read \ as / in a Location, so /<tab>/x
// and /\x would leave the site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || len(next) > 2000 ||
		strings.ContainsFunc(next, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
		return "/"
	}
	return next
}

// oidcStart begins a sign-in with provider id: it seals the state, nonce and PKCE verifier into the
// state cookie and answers the authorization URL for the browser to go to.
func (s *Server) oidcStart(c *call) error {
	var b struct{ Next string }
	if err := decode(c, &b); err != nil {
		return err
	}
	id, _ := strconv.ParseInt(c.r.PathValue("id"), 10, 64)
	p, err := store.GetOIDCProvider(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !p.Enabled) {
		return notFound("provider")
	}
	if err != nil {
		return err
	}
	if s.opts.PublicURL == "" {
		return refused(http.StatusConflict, "no_public_url", "single sign-on needs MZ_PUBLIC_URL, the address the provider redirects back to")
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 20*time.Second)
	defer cancel()
	d, err := s.endpoints(ctx, p)
	if err != nil {
		s.log.Warn("oidc discovery failed", "provider", p.ID, "err", err)
		return &apiError{status: http.StatusBadGateway, code: "provider_unreachable", msg: "the sign-in provider cannot be reached; try again or ask an administrator"}
	}
	l := auth.NewLogin(p.ID, safeNext(b.Next), time.Now())
	if p.OAuth2() {
		// the nonce binds an ID token to this attempt; a plain OAuth 2.0 sign-in has none, and the
		// state and the PKCE verifier bind it instead
		l.Nonce = ""
	}
	raw, _ := json.Marshal(l)
	http.SetCookie(c.w, &http.Cookie{Name: oidcCookie, Value: b64url(s.opts.Sealer.Seal(oidcLoginPurpose, raw)), Path: "/",
		MaxAge: 600, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	writeJSON(c.w, http.StatusOK, map[string]any{"url": l.AuthURL(d, p.ClientID, p.Scopes, s.redirectURI())})
	return nil
}

// ssoFail is a sign-in failure: code goes to the sign-in page, reason to the audit row.
type ssoFail struct{ code, reason string }

func (e *ssoFail) Error() string { return e.reason }

// oidcCallback finishes a sign-in: it checks the state, exchanges the code, verifies the ID token,
// finds or creates the user, applies the group mappings and starts a session. Every failure goes
// back to the sign-in page with a code, never the provider's or the token's text.
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if s.opts.Backups.Maintenance() {
		writeError(w, errMaintenance)
		return
	}
	addr := auth.ClientAddr(r, s.proxies)
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	l, p, u, err := s.oidcFinish(r)
	value, hash := auth.NewSessionID()
	if err == nil {
		// shortcut: the session is not checked with the provider again, so a person removed there keeps
		// it until MZ_SESSION_TTL or the 7-day lifetime; add back-channel logout or a periodic refresh
		// check when offboarding must end sessions at once (TD-277)
		err = store.InTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			// A disable or a change of the sign-in options that committed since oidcFinish wins.
			cur, err := store.LockUser(r.Context(), tx, u.ID)
			if err != nil {
				return err
			}
			if err := ssoAllowed(cur); err != nil {
				return err
			}
			if err := store.CreateSSOSession(r.Context(), tx, u.ID, hash); err != nil {
				return err
			}
			return store.Audit(r.Context(), tx, store.Event{ActorID: u.ID, Action: "auth.login", TargetType: "user", TargetID: itoa(u.ID),
				Data: map[string]any{"address": addr, "via": "oidc", "provider": p.ID}})
		})
	}
	var f *ssoFail
	if errors.As(err, &f) {
		ev := store.Event{ActorID: u.ID, Action: "auth.login_failed", Data: map[string]any{"reason": f.reason, "address": addr, "via": "oidc"}}
		if p.ID != 0 {
			ev.Data["provider"] = p.ID
		}
		if u.ID != 0 {
			ev.TargetType, ev.TargetID = "user", itoa(u.ID)
		}
		if aerr := s.auditSSOFailure(context.WithoutCancel(r.Context()), addr, ev); aerr != nil {
			s.log.Error("audit auth.login_failed", "err", aerr)
		}
		http.Redirect(w, r, "/login?sso_error="+f.code, http.StatusSeeOther)
		return
	}
	if err != nil {
		s.log.Error("oidc sign-in failed", "err", err)
		http.Redirect(w, r, "/login?sso_error=internal", http.StatusSeeOther)
		return
	}
	setCookie(w, value)
	http.Redirect(w, r, l.Next, http.StatusSeeOther)
}

// auditSSOFailure writes ev, at most as many a minute from one address as the login limit lets password
// sign-ins fail, then one auth.rate_limited row for the rest: anyone can call the callback, and must not
// fill the audit log with it. It counts apart from password sign-ins, so a page that makes a browser
// call the callback cannot use up that person's attempts.
func (s *Server) auditSSOFailure(ctx context.Context, addr string, ev store.Event) error {
	st, err := s.policy(ctx)
	if err != nil {
		return err
	}
	n, err := store.RecordAttempt(ctx, s.pool, "sso:"+limitAddr(addr))
	if err != nil || n > st.LoginLimitAddress+1 {
		return err
	}
	if n > st.LoginLimitAddress {
		ev = store.Event{Action: "auth.rate_limited", Data: map[string]any{"limit": "sso", "address": addr}}
	}
	return store.Audit(ctx, s.pool, ev)
}

func (s *Server) oidcFinish(r *http.Request) (l auth.Login, p store.OIDCProvider, u store.User, err error) {
	ctx := r.Context()
	ck, cerr := r.Cookie(oidcCookie)
	var raw []byte
	if cerr == nil {
		raw, cerr = unb64url(ck.Value)
	}
	if cerr == nil {
		raw, cerr = s.opts.Sealer.Open(oidcLoginPurpose, raw)
	}
	if cerr == nil {
		cerr = json.Unmarshal(raw, &l)
	}
	if cerr != nil || time.Now().Unix() > l.Expires {
		return l, p, u, &ssoFail{"expired", "state_cookie"}
	}
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(l.State)) != 1 {
		return l, p, u, &ssoFail{"expired", "state_mismatch"}
	}
	if p, err = store.GetOIDCProvider(ctx, s.pool, l.Provider); err != nil || !p.Enabled {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return l, p, u, &ssoFail{"provider", "provider_disabled"}
		}
		return
	}
	if e := q.Get("error"); e != "" {
		// the provider's error code is a fixed word (RFC 6749 4.1.2.1); its description is not kept
		if len(e) > 64 || strings.ContainsFunc(e, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
			e = "other"
		}
		return l, p, u, &ssoFail{"denied", "provider_error:" + e}
	}
	secret, err := s.opts.Sealer.Open(oidcSecretPurpose, p.Secret)
	if err != nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	d, err := s.endpoints(cctx, p)
	if err != nil {
		s.log.Warn("oidc discovery failed", "provider", p.ID, "err", err)
		return l, p, u, &ssoFail{"provider", "discovery"}
	}
	// RFC 9207: a provider that names itself in the response must be the one this sign-in started
	// with, or the code another provider issued would go to this provider's token endpoint (a mix-up).
	// An OAuth 2.0 provider has no issuer to compare: its Issuer is the namespace of its accounts.
	if iss, sent := q["iss"]; !p.OAuth2() && (sent || d.IssParameter) && (len(iss) != 1 || iss[0] != p.Issuer) {
		s.log.Warn("oidc callback names another issuer", "provider", p.ID)
		return l, p, u, &ssoFail{"provider", "issuer_mismatch"}
	}
	tok, err := s.oidc.Exchange(cctx, d, p.AllowPrivate, p.ClientID, string(secret), q.Get("code"), l.Verifier, s.redirectURI())
	if err != nil {
		s.log.Warn("oidc code exchange failed", "provider", p.ID, "err", err)
		return l, p, u, &ssoFail{"provider", "exchange"}
	}
	claims, err := s.ssoClaims(cctx, p, l, d, tok)
	if err != nil {
		return l, p, u, err
	}
	u, err = s.ssoUser(ctx, p, claims)
	return l, p, u, err
}

// ssoClaims identifies the person the token belongs to, each kind its own way: an OpenID Connect
// provider's ID token is verified against the issuer's keys, this client and this attempt's nonce;
// an OAuth 2.0 provider has no token to verify, so the access token is presented at the userinfo
// endpoint and the fields it names are read under the provider's claim mapping. Neither token is
// logged.
func (s *Server) ssoClaims(ctx context.Context, p store.OIDCProvider, l auth.Login, d auth.Discovery, tok auth.Token) (auth.Claims, error) {
	if !p.OAuth2() {
		if tok.IDToken == "" {
			s.log.Warn("oidc token endpoint answered no id token", "provider", p.ID)
			return nil, &ssoFail{"token", "no_id_token"}
		}
		claims, err := s.oidc.Verify(ctx, d, p.AllowPrivate, tok.IDToken, p.ClientID, l.Nonce)
		if err != nil {
			s.log.Warn("oidc id token rejected", "provider", p.ID, "err", err)
			return nil, &ssoFail{"token", "id_token"}
		}
		return claims, nil
	}
	if tok.AccessToken == "" || !tok.Bearer() {
		s.log.Warn("oauth2 token endpoint answered no bearer access token", "provider", p.ID)
		return nil, &ssoFail{"token", "no_access_token"}
	}
	raw, err := s.oidc.UserInfo(ctx, p.AllowPrivate, p.UserinfoURL, tok.AccessToken)
	if err != nil {
		s.log.Warn("oauth2 userinfo failed", "provider", p.ID, "err", err)
		return nil, &ssoFail{"provider", "userinfo"}
	}
	claims, err := claimMap(p).Apply(raw)
	if err != nil {
		s.log.Warn("oauth2 userinfo rejected", "provider", p.ID, "err", err)
		return nil, &ssoFail{"token", "userinfo_subject"}
	}
	return claims, nil
}

// ssoAllowed refuses a sign-in through a provider to a disabled user, and to one whose account does not
// use single sign-on (ADR 0070).
func ssoAllowed(u store.User) error {
	if u.Disabled {
		return &ssoFail{"disabled", "disabled"}
	}
	if !u.SSOLogin {
		return &ssoFail{"not_allowed", "sso_off"}
	}
	return nil
}

// ssoUser finds, links or creates the user of a verified ID token and applies the group mappings. A
// refusal changes nothing: it undoes what the transaction wrote.
func (s *Server) ssoUser(ctx context.Context, p store.OIDCProvider, c auth.Claims) (store.User, error) {
	sub, email := c.String("sub"), strings.TrimSpace(c.String("email"))
	verified := email != "" && c.Bool("email_verified")
	if len(p.AllowedDomains) > 0 {
		_, domain, _ := strings.Cut(strings.ToLower(email), "@")
		if !verified || !slices.Contains(p.AllowedDomains, domain) {
			return store.User{}, &ssoFail{"domain", "email_domain"}
		}
	}
	var u store.User
	err := store.InTx(ctx, s.pool, func(tx pgx.Tx) (err error) {
		u, err = store.IdentityUser(ctx, tx, p.Issuer, sub)
		if errors.Is(err, store.ErrNotFound) {
			u, err = s.ssoNewUser(ctx, tx, p, c, email, verified)
		}
		if err != nil {
			return err
		}
		if err := ssoAllowed(u); err != nil {
			return err
		}
		if err := store.LinkIdentity(ctx, tx, p.Issuer, sub, u.ID); err != nil {
			return err
		}
		return s.syncGroups(ctx, tx, p, c, u.ID)
	})
	return u, err
}

// ssoNewUser finds the user of a provider account seen for the first time, by verified email when the
// provider links by it, or creates one, who signs in through single sign-on only.
//
// Linking hands the user's account to whoever the provider says owns the email, also one with a global
// role or a second factor. What allows it is the user's own single sign-on option, which ssoUser checks
// on the answer and which takes the guards of a password reset to turn on (ADR 0070).
func (s *Server) ssoNewUser(ctx context.Context, tx pgx.Tx, p store.OIDCProvider, c auth.Claims, email string, verified bool) (store.User, error) {
	if p.LinkByEmail && verified {
		u, err := store.UserByEmail(ctx, tx, email)
		if err == nil {
			return u, store.Audit(ctx, tx, store.Event{ActorID: u.ID, Action: "user.identity_link", TargetType: "user", TargetID: itoa(u.ID),
				Data: map[string]any{"provider": p.ID, "issuer": p.Issuer}})
		}
		if !errors.Is(err, store.ErrNotFound) {
			return store.User{}, err
		}
	}
	if !p.AutoCreate {
		return store.User{}, &ssoFail{"no_account", "no_account"}
	}
	base := usernameFrom(c.String("preferred_username"))
	if base == "" {
		local, _, _ := strings.Cut(email, "@")
		base = usernameFrom(local)
	}
	if base == "" {
		base = "user"
	}
	name, err := store.UniqueUsername(ctx, tx, base)
	if err != nil {
		return store.User{}, &ssoFail{"no_account", "username"}
	}
	display := c.String("name")
	if letters := []rune(display); len(letters) > 100 { // as many as checkProfile allows, never cut inside one
		display = string(letters[:100])
	}
	if !verified || checkProfile(display, email) != nil {
		email = ""
	}
	if checkProfile(display, email) != nil {
		display = ""
	}
	u, err := store.CreateUser(ctx, tx, name, email, display, "", false)
	if err != nil {
		return store.User{}, err
	}
	return u, store.Audit(ctx, tx, store.Event{ActorID: u.ID, Action: "user.create", TargetType: "user", TargetID: itoa(u.ID),
		Data: map[string]any{"username": u.Username, "email": u.Email, "displayName": u.DisplayName, "via": "oidc", "provider": p.ID}})
}

var usernameStrip = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// usernameFrom makes a username from a claim: allowed characters only, at most 60, so a -NN suffix fits.
func usernameFrom(v string) string {
	v, _, _ = strings.Cut(v, "@")
	v = strings.Trim(usernameStrip.ReplaceAllString(v, ""), ".-_")
	if len(v) > 60 {
		v = v[:60]
	}
	return v
}

// syncGroups applies the provider's group mappings when the token carries the group claim; a
// token without it changes nothing (Google sends none; Entra ID drops it past 200 groups). A provider
// with no mapping left takes back every role its mappings gave, whatever the token carries.
// shortcut: mappings apply at sign-in only, and an overage pointer (_claim_names) is not followed;
// sync on a schedule through the provider's API when group changes must apply mid-session or users
// in many groups need mappings (TD-278)
func (s *Server) syncGroups(ctx context.Context, tx pgx.Tx, p store.OIDCProvider, c auth.Claims, userID int64) error {
	groups, ok := c.Strings(p.GroupClaim)
	if !ok && len(p.GroupRoles) > 0 {
		return nil
	}
	var want []store.Assignment
	for _, g := range p.GroupRoles {
		if slices.Contains(groups, g.Group) {
			want = append(want, store.Assignment{Role: g.Role, Project: g.Project})
		}
	}
	if err := store.XactLock(ctx, tx, store.LockBootstrap); err != nil {
		return err
	}
	keep := func(a store.Assignment) (bool, error) {
		if a != globalAdmin {
			return true, nil
		}
		n, err := store.CountEnabledGlobalAdmins(ctx, tx)
		return n > 1, err
	}
	added, removed, err := store.SyncSourcedRoles(ctx, tx, userID, store.RoleSource(p.ID), want, keep)
	if err != nil {
		return err
	}
	for _, x := range []struct {
		action string
		as     []store.Assignment
	}{{"role.revoke", removed}, {"role.assign", added}} {
		for _, a := range x.as {
			r := toRole(a)
			if err := store.Audit(ctx, tx, store.Event{ActorID: userID, Action: x.action, TargetType: "user", TargetID: itoa(userID),
				Data: map[string]any{"role": r.Role, "project": r.Project, "via": "oidc", "provider": p.ID}}); err != nil {
				return err
			}
		}
	}
	return nil
}
