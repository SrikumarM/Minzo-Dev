// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuthSettings are the sign-in settings and the sign-in policy (ADR 0048, ADR 0057): the one row
// of auth_settings. The numbers were constants in the binary until ADR 0057; each one now has a
// range it may move in, which AuthRanges holds and the table's CHECK constraints repeat.
type AuthSettings struct {
	RequireMFA bool `json:"requireMfa"`

	// Password complexity toggles (rebrand). Each off by default so an upgrade changes nothing.
	PasswordRequireUpper  bool `json:"passwordRequireUpper"`
	PasswordRequireLower  bool `json:"passwordRequireLower"`
	PasswordRequireDigit  bool `json:"passwordRequireDigit"`
	PasswordRequireSymbol bool `json:"passwordRequireSymbol"`

	PasswordMinLength     int `json:"passwordMinLength"`
	PasswordMaxLength     int `json:"passwordMaxLength"`
	PasswordMinUnique     int `json:"passwordMinUnique"`
	OneTimePasswordHours  int `json:"oneTimePasswordHours"`
	SessionIdleMinutes    int `json:"sessionIdleMinutes"`
	SessionAbsoluteHours  int `json:"sessionAbsoluteHours"`
	LockoutThreshold      int `json:"lockoutThreshold"`
	LockoutMinutes        int `json:"lockoutMinutes"`
	TokenDefaultDays      int `json:"tokenDefaultDays"`
	TokenMaxDays          int `json:"tokenMaxDays"`
	LoginLimitAddress     int `json:"loginLimitAddress"`
	LoginLimitUserAddress int `json:"loginLimitUserAddress"`
	LoginLimitUser        int `json:"loginLimitUser"`
}

// authBools are the boolean policy fields, handled like RequireMFA (column + scan + args +
// change list), beside the numeric AuthRanges.
var authBools = []struct {
	Key, Column string
	Field       func(*AuthSettings) *bool
}{
	{"requireMfa", "require_mfa", func(s *AuthSettings) *bool { return &s.RequireMFA }},
	{"passwordRequireUpper", "password_require_upper", func(s *AuthSettings) *bool { return &s.PasswordRequireUpper }},
	{"passwordRequireLower", "password_require_lower", func(s *AuthSettings) *bool { return &s.PasswordRequireLower }},
	{"passwordRequireDigit", "password_require_digit", func(s *AuthSettings) *bool { return &s.PasswordRequireDigit }},
	{"passwordRequireSymbol", "password_require_symbol", func(s *AuthSettings) *bool { return &s.PasswordRequireSymbol }},
}

// AuthDefaults is the policy a fresh database holds: the value each number had as a constant
// before ADR 0057, so an upgrade changes nothing. TestAuthDefaultsMatchMigration checks it against
// the column defaults.
var AuthDefaults = AuthSettings{
	PasswordMinLength: 12, PasswordMaxLength: 256, PasswordMinUnique: 1, OneTimePasswordHours: 72,
	SessionIdleMinutes: 720, SessionAbsoluteHours: 168,
	LockoutThreshold: 0, LockoutMinutes: 15,
	TokenDefaultDays: 90, TokenMaxDays: 365,
	LoginLimitAddress: 5, LoginLimitUserAddress: 5, LoginLimitUser: 50,
}

// Idle is the idle timeout of a session.
func (s AuthSettings) Idle() time.Duration { return time.Duration(s.SessionIdleMinutes) * time.Minute }

// Lifetime is how long a session lasts after login, however active it is.
func (s AuthSettings) Lifetime() time.Duration {
	return time.Duration(s.SessionAbsoluteHours) * time.Hour
}

// AuthRange is one policy number: its JSON key, its column, the range it may move in, and the
// field it names. Min is a floor, not a suggestion: the settings replaced constants a holder of
// auth.manage could not weaken, so none of them may be switched off or widened without limit.
type AuthRange struct {
	Key, Column string
	Min, Max    int
	Field       func(*AuthSettings) *int
}

// AuthRanges is every policy number, in the order the Policy tab shows them.
var AuthRanges = []AuthRange{
	{"passwordMinLength", "password_min_length", 12, 128, func(s *AuthSettings) *int { return &s.PasswordMinLength }},
	{"passwordMaxLength", "password_max_length", 16, 256, func(s *AuthSettings) *int { return &s.PasswordMaxLength }},
	{"passwordMinUnique", "password_min_unique", 1, 64, func(s *AuthSettings) *int { return &s.PasswordMinUnique }},
	{"oneTimePasswordHours", "one_time_password_hours", 1, 720, func(s *AuthSettings) *int { return &s.OneTimePasswordHours }},
	{"sessionIdleMinutes", "session_idle_minutes", 5, 10080, func(s *AuthSettings) *int { return &s.SessionIdleMinutes }},
	{"sessionAbsoluteHours", "session_absolute_hours", 1, 720, func(s *AuthSettings) *int { return &s.SessionAbsoluteHours }},
	{"lockoutThreshold", "lockout_threshold", 0, 100, func(s *AuthSettings) *int { return &s.LockoutThreshold }},
	{"lockoutMinutes", "lockout_minutes", 1, 10080, func(s *AuthSettings) *int { return &s.LockoutMinutes }},
	{"tokenDefaultDays", "token_default_days", 1, 365, func(s *AuthSettings) *int { return &s.TokenDefaultDays }},
	{"tokenMaxDays", "token_max_days", 1, 365, func(s *AuthSettings) *int { return &s.TokenMaxDays }},
	{"loginLimitAddress", "login_limit_address", 1, 100, func(s *AuthSettings) *int { return &s.LoginLimitAddress }},
	{"loginLimitUserAddress", "login_limit_user_address", 1, 100, func(s *AuthSettings) *int { return &s.LoginLimitUserAddress }},
	{"loginLimitUser", "login_limit_user", 1, 1000, func(s *AuthSettings) *int { return &s.LoginLimitUser }},
}

// ErrAuthRange reports a policy number outside its range; Range names which.
type ErrAuthRange struct {
	Range AuthRange
	Value int
}

func (e *ErrAuthRange) Error() string {
	return fmt.Sprintf("%s must be %d to %d", e.Range.Key, e.Range.Min, e.Range.Max)
}

// CheckAuthSettings reports the first policy number outside its range, or a default longer than
// the maximum, which would make every token creation fail. The table's CHECK constraints refuse
// the same values, so a writer that skips this still cannot store them.
func CheckAuthSettings(s AuthSettings) error {
	for _, r := range AuthRanges {
		if v := *r.Field(&s); v < r.Min || v > r.Max {
			return &ErrAuthRange{Range: r, Value: v}
		}
	}
	if s.TokenDefaultDays > s.TokenMaxDays {
		return errors.New("tokenDefaultDays must not be more than tokenMaxDays")
	}
	if s.PasswordMinLength > s.PasswordMaxLength {
		return errors.New("passwordMinLength must not be more than passwordMaxLength")
	}
	return nil
}

// AuthChanges names the keys that differ between before and after, in AuthRanges order with the
// two switches first; the auth.settings_update audit row carries them.
func AuthChanges(before, after AuthSettings) []string {
	keys := []string{}
	for _, b := range authBools {
		if *b.Field(&before) != *b.Field(&after) {
			keys = append(keys, b.Key)
		}
	}
	for _, r := range AuthRanges {
		if *r.Field(&before) != *r.Field(&after) {
			keys = append(keys, r.Key)
		}
	}
	return keys
}

var authCols = func() string {
	cols := ""
	for _, b := range authBools {
		if cols != "" {
			cols += ", "
		}
		cols += b.Column
	}
	for _, r := range AuthRanges {
		cols += ", " + r.Column
	}
	return cols
}()

// GetAuthSettings returns the sign-in settings and the policy.
func GetAuthSettings(ctx context.Context, db DB) (AuthSettings, error) {
	var s AuthSettings
	var dest []any
	for _, b := range authBools {
		dest = append(dest, b.Field(&s))
	}
	for _, r := range AuthRanges {
		dest = append(dest, r.Field(&s))
	}
	err := db.QueryRow(ctx, "SELECT "+authCols+" FROM auth_settings").Scan(dest...)
	return s, err
}

// SetAuthSettings replaces the sign-in settings and the policy. A value outside its range is
// refused by the table's CHECK constraints.
func SetAuthSettings(ctx context.Context, db DB, s AuthSettings) error {
	var set string
	var args []any
	add := func(col string, v any) {
		args = append(args, v)
		if set != "" {
			set += ", "
		}
		set += fmt.Sprintf("%s = $%d", col, len(args))
	}
	for _, b := range authBools {
		add(b.Column, *b.Field(&s))
	}
	for _, r := range AuthRanges {
		add(r.Column, *r.Field(&s))
	}
	_, err := db.Exec(ctx, "UPDATE auth_settings SET "+set+", updated_at = now()", args...)
	return err
}

// SeedSessionIdle writes idle into session_idle_minutes, so the MZ_SESSION_TTL of the server that
// first applies migration 0036 becomes the stored policy. The database value wins from then on
// (docs/configuration.md). It returns the minutes written, which is idle clamped into the column's
// range rather than the column's default: a server set to MZ_SESSION_TTL=2m must not come back
// from the upgrade with a 12-hour idle timeout, which would be the one thing this feature's floors
// exist to prevent.
func SeedSessionIdle(ctx context.Context, db DB, idle time.Duration) (int, error) {
	r := AuthRanges[slices.IndexFunc(AuthRanges, func(r AuthRange) bool { return r.Key == "sessionIdleMinutes" })]
	m := min(max(int(idle/time.Minute), r.Min), r.Max)
	_, err := db.Exec(ctx, "UPDATE auth_settings SET session_idle_minutes = $1, updated_at = now()", m)
	return m, err
}

// GroupRole maps an identity provider group to a role, global (Project "") or in one project.
type GroupRole struct {
	Group   string `json:"group"`
	Role    string `json:"role"`
	Project string `json:"project"`
}

// Provider kinds (ADR 0062): KindOIDC is found by its issuer's discovery document and identifies
// the user with a signed ID token; KindOAuth2 has neither, so its endpoints are stored and the
// user comes from its userinfo response.
const (
	KindOIDC   = "oidc"
	KindOAuth2 = "oauth2"
)

// Token endpoint client authentication of an OAuth 2.0 provider; an OIDC provider reads it from
// the discovery document instead.
const (
	AuthBasic = "client_secret_basic"
	AuthPost  = "client_secret_post"
)

// OIDCProvider is one sign-in provider, of either kind. Secret is the sealed client secret; it
// never leaves the server.
//
// Issuer is the identity namespace of the accounts the provider signs in (user_identities), and
// outlives the row. For KindOIDC it is the issuer URL the admin typed. For KindOAuth2 there is no
// issuer, so the server sets it (OAuth2Issuer), to a value that can never equal an https issuer: no
// userinfo subject can reach an account linked to an OpenID Connect provider. Either way the
// namespace says what answers who a person is, so changing that makes the provider's next sign-ins
// new people, as it does for an issuer.
type OIDCProvider struct {
	ID             int64       `json:"id"`
	Kind           string      `json:"kind"`
	Name           string      `json:"name"`
	Issuer         string      `json:"issuer"`
	ClientID       string      `json:"clientId"`
	Secret         []byte      `json:"-"`
	Scopes         string      `json:"scopes"`
	ButtonLabel    string      `json:"buttonLabel"`
	Enabled        bool        `json:"enabled"`
	AllowedDomains []string    `json:"allowedDomains"`
	GroupClaim     string      `json:"groupClaim"`
	GroupRoles     []GroupRole `json:"groupRoles"`
	AutoCreate     bool        `json:"autoCreate"`
	LinkByEmail    bool        `json:"linkByEmail"`
	AllowPrivate   bool        `json:"allowPrivate"`

	// KindOAuth2 only: the endpoints, how the token endpoint is authenticated, which userinfo
	// fields carry the account, and whether its email counts as verified.
	AuthURL       string `json:"authUrl"`
	TokenURL      string `json:"tokenUrl"`
	UserinfoURL   string `json:"userinfoUrl"`
	TokenAuth     string `json:"tokenAuth"`
	SubClaim      string `json:"subClaim"`
	EmailClaim    string `json:"emailClaim"`
	NameClaim     string `json:"nameClaim"`
	UsernameClaim string `json:"usernameClaim"`
	TrustEmail    bool   `json:"trustEmail"`

	Updated time.Time `json:"updatedAt"`
}

// OAuth2 reports whether p is a plain OAuth 2.0 provider.
func (p OIDCProvider) OAuth2() bool { return p.Kind == KindOAuth2 }

// OAuth2Issuer is the identity namespace of an OAuth 2.0 provider that reads the subject from the
// field claim of the userinfo endpoint url. It is not a URL, so it can never collide with an OpenID
// Connect issuer. The field belongs to it: read from another field, such as one people can edit, the
// same text is another person. A claim name holds no #, so two pairs never give the same namespace.
func OAuth2Issuer(url, claim string) string { return "oauth2:" + url + "#" + claim }

const providerCols = `id, kind, name, issuer, client_id, client_secret, scopes, button_label, enabled, allowed_domains,
	group_claim, group_roles, auto_create, link_by_email, allow_private, auth_url, token_url, userinfo_url, token_auth,
	sub_claim, email_claim, name_claim, username_claim, trust_email, updated_at`

func scanProvider(r pgx.Row) (p OIDCProvider, err error) {
	err = r.Scan(&p.ID, &p.Kind, &p.Name, &p.Issuer, &p.ClientID, &p.Secret, &p.Scopes, &p.ButtonLabel, &p.Enabled, &p.AllowedDomains,
		&p.GroupClaim, &p.GroupRoles, &p.AutoCreate, &p.LinkByEmail, &p.AllowPrivate, &p.AuthURL, &p.TokenURL, &p.UserinfoURL,
		&p.TokenAuth, &p.SubClaim, &p.EmailClaim, &p.NameClaim, &p.UsernameClaim, &p.TrustEmail, &p.Updated)
	return p, err
}

// ListOIDCProviders returns every provider by name.
func ListOIDCProviders(ctx context.Context, db DB) ([]OIDCProvider, error) {
	rows, err := db.Query(ctx, "SELECT "+providerCols+" FROM oidc_providers ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OIDCProvider, error) { return scanProvider(r) })
}

// GetOIDCProvider returns provider id or ErrNotFound.
func GetOIDCProvider(ctx context.Context, db DB, id int64) (OIDCProvider, error) {
	p, err := scanProvider(db.QueryRow(ctx, "SELECT "+providerCols+" FROM oidc_providers WHERE id = $1", id))
	return p, one(err)
}

// SaveOIDCProvider inserts p when p.ID is 0, else updates it; a nil Secret on update keeps the
// stored one. ErrConflict: the name is taken; ErrNotFound: no provider p.ID.
func SaveOIDCProvider(ctx context.Context, db DB, p OIDCProvider) (int64, error) {
	if p.AllowedDomains == nil {
		p.AllowedDomains = []string{}
	}
	if p.GroupRoles == nil {
		p.GroupRoles = []GroupRole{}
	}
	if p.Kind == "" {
		p.Kind = KindOIDC
	}
	if p.TokenAuth == "" {
		p.TokenAuth = AuthBasic
	}
	if p.SubClaim == "" {
		p.SubClaim = "sub"
	}
	if p.ID == 0 {
		err := db.QueryRow(ctx, `INSERT INTO oidc_providers (kind, name, issuer, client_id, client_secret, scopes, button_label, enabled,
			allowed_domains, group_claim, group_roles, auto_create, link_by_email, allow_private, auth_url, token_url, userinfo_url,
			token_auth, sub_claim, email_claim, name_claim, username_claim, trust_email)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23) RETURNING id`,
			p.Kind, p.Name, p.Issuer, p.ClientID, p.Secret, p.Scopes, p.ButtonLabel, p.Enabled, p.AllowedDomains, p.GroupClaim, p.GroupRoles,
			p.AutoCreate, p.LinkByEmail, p.AllowPrivate, p.AuthURL, p.TokenURL, p.UserinfoURL, p.TokenAuth, p.SubClaim, p.EmailClaim,
			p.NameClaim, p.UsernameClaim, p.TrustEmail).Scan(&p.ID)
		return p.ID, conflict(err)
	}
	tag, err := db.Exec(ctx, `UPDATE oidc_providers SET kind = $2, name = $3, issuer = $4, client_id = $5,
		client_secret = coalesce($6, client_secret), scopes = $7, button_label = $8, enabled = $9, allowed_domains = $10,
		group_claim = $11, group_roles = $12, auto_create = $13, link_by_email = $14, allow_private = $15, auth_url = $16,
		token_url = $17, userinfo_url = $18, token_auth = $19, sub_claim = $20, email_claim = $21, name_claim = $22,
		username_claim = $23, trust_email = $24, updated_at = now() WHERE id = $1`,
		p.ID, p.Kind, p.Name, p.Issuer, p.ClientID, p.Secret, p.Scopes, p.ButtonLabel, p.Enabled, p.AllowedDomains, p.GroupClaim,
		p.GroupRoles, p.AutoCreate, p.LinkByEmail, p.AllowPrivate, p.AuthURL, p.TokenURL, p.UserinfoURL, p.TokenAuth, p.SubClaim,
		p.EmailClaim, p.NameClaim, p.UsernameClaim, p.TrustEmail)
	if err != nil {
		return 0, conflict(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return p.ID, nil
}

// DeleteOIDCProvider deletes provider id. Its users and their identities stay, and the role
// assignments its mapping made become hand-made ones.
func DeleteOIDCProvider(ctx context.Context, db DB, id int64) error {
	if _, err := db.Exec(ctx, "UPDATE user_roles SET source = '' WHERE source = $1", RoleSource(id)); err != nil {
		return err
	}
	return affected(db.Exec(ctx, "DELETE FROM oidc_providers WHERE id = $1", id))
}

// RoleSource is the user_roles.source of the assignments provider id's mapping made.
func RoleSource(id int64) string { return fmt.Sprintf("oidc:%d", id) }

// IdentityUser returns the user linked to the provider account (issuer, subject), or ErrNotFound.
func IdentityUser(ctx context.Context, db DB, issuer, subject string) (User, error) {
	u, err := scanUser(db.QueryRow(ctx, "SELECT "+userCols+` FROM user_identities i JOIN users u ON u.id = i.user_id
		WHERE i.issuer = $1 AND i.subject = $2`, issuer, subject))
	return u, one(err)
}

// LinkIdentity links the provider account (issuer, subject) to user, or records its sign-in when
// it is linked already.
func LinkIdentity(ctx context.Context, db DB, issuer, subject string, userID int64) error {
	_, err := db.Exec(ctx, `INSERT INTO user_identities (issuer, subject, user_id) VALUES ($1, $2, $3)
		ON CONFLICT (issuer, subject) DO UPDATE SET last_login_at = now()`, issuer, subject, userID)
	return err
}

// UserByEmail returns the one user whose email matches in any letter case; none or several return
// ErrNotFound, so an ambiguous email never links.
func UserByEmail(ctx context.Context, db DB, email string) (User, error) {
	rows, err := db.Query(ctx, "SELECT "+userCols+" FROM users u WHERE lower(u.email) = lower($1) LIMIT 2", email)
	if err != nil {
		return User{}, err
	}
	us, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scanUser(r) })
	if err != nil {
		return User{}, err
	}
	if len(us) != 1 {
		return User{}, ErrNotFound
	}
	return us[0], nil
}

// SyncSourcedRoles applies a provider mapping's wanted assignments to a user, under the user's
// row lock: in each scope (global or a project) it sets the wanted role where the user holds none
// or one source made, and removes source's assignments the mapping no longer wants. An assignment
// an admin made is never touched. A project in want that does not exist is skipped. keep reports
// whether removing an assignment is allowed; it guards the last global Admin.
func SyncSourcedRoles(ctx context.Context, tx pgx.Tx, userID int64, source string, want []Assignment, keep func(Assignment) (bool, error)) (added, removed []Assignment, err error) {
	if err := lockUser(ctx, tx, userID); err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT ur.role_id, coalesce(p.name, ''), ur.source FROM user_roles ur
		LEFT JOIN projects p ON p.id = ur.project_id WHERE ur.user_id = $1`, userID)
	if err != nil {
		return nil, nil, err
	}
	type held struct {
		a      Assignment
		source string
	}
	cur, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (h held, err error) {
		err = r.Scan(&h.a.Role, &h.a.Project, &h.source)
		return h, err
	})
	if err != nil {
		return nil, nil, err
	}
	scope := map[string]held{}
	for _, h := range cur {
		scope[h.a.Project] = h
	}
	wanted := map[string]bool{}
	for _, w := range want {
		wanted[w.Project] = true
		h, ok := scope[w.Project]
		if ok && (h.source != source || h.a == w) {
			continue
		}
		if ok {
			if k, err := keep(h.a); err != nil || !k {
				if err != nil {
					return nil, nil, err
				}
				continue
			}
			if err := deleteAssignment(ctx, tx, userID, h.a); err != nil {
				return nil, nil, err
			}
			removed = append(removed, h.a)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id, source)
			SELECT $1, $2, p.id, $4 FROM (SELECT NULL::bigint AS id WHERE $3 = ''
				UNION ALL SELECT id FROM projects WHERE name = $3 AND $3 <> '') p`, userID, w.Role, w.Project, source)
		if err != nil {
			return nil, nil, conflict(err)
		}
		if tag.RowsAffected() > 0 {
			added = append(added, w)
		}
	}
	for _, h := range cur {
		if h.source != source || wanted[h.a.Project] {
			continue
		}
		if k, err := keep(h.a); err != nil || !k {
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		if err := deleteAssignment(ctx, tx, userID, h.a); err != nil {
			return nil, nil, err
		}
		removed = append(removed, h.a)
	}
	return added, removed, nil
}

func deleteAssignment(ctx context.Context, tx pgx.Tx, userID int64, a Assignment) error {
	_, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2
		AND project_id IS NOT DISTINCT FROM (SELECT id FROM projects WHERE name = $3)`, userID, a.Role, a.Project)
	return err
}

// MFA is a user's TOTP second factor. Secret is sealed.
type MFA struct {
	Secret    []byte
	Confirmed bool
	// Offset is the device clock's drift in time steps, set by a resync.
	Offset int64
}

// GetMFA returns the user's second factor, or ErrNotFound.
func GetMFA(ctx context.Context, db DB, userID int64) (MFA, error) {
	var m MFA
	err := db.QueryRow(ctx, "SELECT secret, confirmed_at IS NOT NULL, offset_steps FROM user_mfa WHERE user_id = $1", userID).Scan(&m.Secret, &m.Confirmed, &m.Offset)
	return m, one(err)
}

// StartMFA stores a new unconfirmed secret for the user, replacing an unconfirmed one. A confirmed
// one is not replaced: ErrConflict.
func StartMFA(ctx context.Context, db DB, userID int64, sealed []byte) error {
	tag, err := db.Exec(ctx, `INSERT INTO user_mfa (user_id, secret) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET secret = $2, last_step = 0, offset_steps = 0, failed_attempts = 0, locked_until = NULL WHERE user_mfa.confirmed_at IS NULL`, userID, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// UseStep records time step as the user's last accepted one and reports whether it is later than
// the previous; a code at or before it is a replay. A genuine step also clears the lockout counter
// and any lock (MFAAttempt), because a right code proves the owner is present.
func UseStep(ctx context.Context, db DB, userID, step int64) (bool, error) {
	tag, err := db.Exec(ctx, "UPDATE user_mfa SET last_step = $2, failed_attempts = 0, locked_until = NULL WHERE user_id = $1 AND last_step < $2", userID, step)
	return tag.RowsAffected() == 1, err
}

// MFAAttempt records one wrong-code attempt against user's confirmed second factor and reports
// whether the account is already locked out, in which case the caller must refuse the attempt
// before it checks the code. It is one statement, so concurrent attempts cannot slip past the lock:
// it increments failed_attempts only on a row that is confirmed and not currently locked, and when
// the new count reaches threshold it locks the row for 2^(count-threshold) minutes, capped at
// capMinutes, so a run of guesses slows to one try per cap. Zero rows updated means the account was
// already locked (or has no confirmed factor). A right code (UseStep), an admin reset (DeleteMFA)
// or a re-enrolment (StartMFA) clears the counter and the lock.
func MFAAttempt(ctx context.Context, db DB, userID int64, threshold, capMinutes int) (blocked bool, err error) {
	tag, err := db.Exec(ctx, `UPDATE user_mfa
		SET failed_attempts = failed_attempts + 1,
		    locked_until = CASE WHEN failed_attempts + 1 >= $2
		        THEN now() + least(power(2, least(failed_attempts + 1 - $2, 30))::bigint, $3::bigint) * interval '1 minute'
		        ELSE locked_until END
		WHERE user_id = $1 AND confirmed_at IS NOT NULL AND (locked_until IS NULL OR locked_until <= now())`,
		userID, threshold, capMinutes)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 0, nil
}

// ResyncMFA stores the drift of a confirmed second factor and records second as the last accepted
// step, provided first is later than the last accepted one: codes already used cannot resync.
// It reports whether it did.
func ResyncMFA(ctx context.Context, db DB, userID, offset, first, second int64) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE user_mfa SET offset_steps = $2, last_step = $4, failed_attempts = 0, locked_until = NULL
		WHERE user_id = $1 AND confirmed_at IS NOT NULL AND last_step < $3`, userID, offset, first, second)
	return tag.RowsAffected() == 1, err
}

// ConfirmMFA marks the second factor confirmed and replaces the recovery codes with hashes.
func ConfirmMFA(ctx context.Context, tx pgx.Tx, userID int64, hashes [][]byte) error {
	if err := affected(tx.Exec(ctx, "UPDATE user_mfa SET confirmed_at = now() WHERE user_id = $1 AND confirmed_at IS NULL", userID)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_mfa_recovery WHERE user_id = $1", userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.Exec(ctx, "INSERT INTO user_mfa_recovery (user_id, code_hash) VALUES ($1, $2)", userID, h); err != nil {
			return err
		}
	}
	return nil
}

// UseRecoveryCode spends one unused recovery code and reports whether there was one.
func UseRecoveryCode(ctx context.Context, db DB, userID int64, hash []byte) (bool, error) {
	tag, err := db.Exec(ctx, "UPDATE user_mfa_recovery SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL", userID, hash)
	return tag.RowsAffected() == 1, err
}

// RecoveryCodesLeft counts the user's unused recovery codes.
func RecoveryCodesLeft(ctx context.Context, db DB, userID int64) (int, error) {
	var n int
	err := db.QueryRow(ctx, "SELECT count(*) FROM user_mfa_recovery WHERE user_id = $1 AND used_at IS NULL", userID).Scan(&n)
	return n, err
}

// DeleteMFA removes the user's second factor and recovery codes; ErrNotFound when there is none.
func DeleteMFA(ctx context.Context, db DB, userID int64) error {
	if _, err := db.Exec(ctx, "DELETE FROM user_mfa_recovery WHERE user_id = $1", userID); err != nil {
		return err
	}
	return affected(db.Exec(ctx, "DELETE FROM user_mfa WHERE user_id = $1", userID))
}

// UniqueUsername returns base, or base-2, base-3 ... up to base-99, whichever no user has.
func UniqueUsername(ctx context.Context, db DB, base string) (string, error) {
	rows, err := db.Query(ctx, "SELECT lower(username) FROM users WHERE lower(username) = lower($1) OR lower(username) LIKE lower($1) || '-%'", base)
	if err != nil {
		return "", err
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	name := base
	for i := 2; slices.Contains(taken, strings.ToLower(name)); i++ {
		if i > 99 {
			return "", errors.New("no free username")
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name, nil
}
