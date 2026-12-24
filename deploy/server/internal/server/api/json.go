// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/server/store"
)

const maxBody = 1 << 20

// decode reads the JSON object in the request body into v. Unknown fields, trailing data, bodies
// over 1 MiB and a NUL character in any string are rejected: PostgreSQL text and jsonb hold no NUL,
// so it would fail the write as a 500.
func decode(c *call, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, maxBody))
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &big):
		return badRequest("the request body is over %d MiB", big.Limit>>20)
	case err != nil:
		return badRequest("the body broke off: %v", err)
	case nulEscape(body):
		return badRequest("a text value holds a NUL character (\\u0000), which cannot be stored")
	}
	return unmarshal(bytes.NewReader(body), v)
}

// nulEscape reports whether the JSON text b holds the escape \u0000, not counting the text \\u0000.
// A raw NUL byte is not valid JSON, so the decoder refuses that itself.
func nulEscape(b []byte) bool {
	esc := []byte(`\u0000`)
	for i := 0; ; i++ {
		j := bytes.Index(b[i:], esc)
		if j < 0 {
			return false
		}
		i += j
		run := 0 // the backslashes ending at i; an odd run means the escape itself is not escaped
		for k := i; k >= 0 && b[k] == '\\'; k-- {
			run++
		}
		if run%2 == 1 {
			return true
		}
	}
}

// decodeYAML is decode for a body that carries a pipeline file of up to ytree.MaxBytes; JSON writes
// a line end and a quote as two bytes.
func decodeYAML(c *call, v any) error {
	return unmarshal(http.MaxBytesReader(c.w, c.r.Body, 2*ytree.MaxBytes+maxBody), v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return unmarshal(http.MaxBytesReader(w, r.Body, maxBody), v)
}

func unmarshal(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return badRequest("the request body is over %d MiB", big.Limit>>20)
		}
		return badRequest("invalid JSON body: %v", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return badRequest("invalid JSON body: data after the object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck // the client went away
}

// list is the paginated list body.
type list struct {
	Items      any     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// page reads ?limit= and ?cursor=. The limit defaults to 50 and is clamped to 200; the cursor
// is base64url of {"id":N}, the id the next page continues from.
func page(c *call) (limit int, cursor int64, err error) {
	limit = 50
	if s := c.r.URL.Query().Get("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 1 {
			return 0, 0, badRequest("limit must be a whole number from 1")
		}
		limit = min(limit, 200)
	}
	if s := c.r.URL.Query().Get("cursor"); s != "" {
		var cur struct{ ID int64 }
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil || json.Unmarshal(b, &cur) != nil || cur.ID < 1 {
			return 0, 0, badRequest("invalid cursor")
		}
		cursor = cur.ID
	}
	return limit, cursor, nil
}

// paged returns the list body for items, one page of at most limit; lastID is the id of the
// last item, used for the next cursor when the page is full.
func paged[T any](items []T, limit int, lastID func(T) int64) list {
	l := list{Items: items}
	if items == nil {
		l.Items = []T{}
	}
	if len(items) == limit {
		b, _ := json.Marshal(struct {
			ID int64 `json:"id"`
		}{lastID(items[len(items)-1])})
		s := base64.RawURLEncoding.EncodeToString(b)
		l.NextCursor = &s
	}
	return l
}

// intParam reads an optional whole-number query value: "" is 0, a bad value is an error.
func intParam(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

func pathID(c *call, name string) (int64, error) {
	id, err := strconv.ParseInt(c.r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0, notFound(name)
	}
	return id, nil
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// The account name rule is auth.UsernameRule, shared with bootstrap-admin.
var nameRule = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func badName(field string) error {
	return badRequest("%s must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-', starting with a letter or digit", field)
}

// checkPassword enforces the sign-in policy on a password a person chose (ADR 0057, rebrand): the
// length band, the fewest distinct characters, and any required character classes. A symbol is a
// Unicode punctuation or symbol rune, so a space is not a symbol. The server message is shown to the
// user, so each rule names itself.
func checkPassword(field, p string, st store.AuthSettings) error {
	if !utf8.ValidString(p) {
		return badRequest("%s must be valid UTF-8", field)
	}
	if n := utf8.RuneCountInString(p); n < st.PasswordMinLength || n > st.PasswordMaxLength {
		return badRequest("%s must be %d to %d characters", field, st.PasswordMinLength, st.PasswordMaxLength)
	}
	var upper, lower, digit, symbol bool
	seen := map[rune]bool{}
	for _, r := range p {
		seen[r] = true
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			symbol = true
		}
	}
	if len(seen) < st.PasswordMinUnique {
		return badRequest("%s must use at least %d different characters", field, st.PasswordMinUnique)
	}
	if st.PasswordRequireUpper && !upper {
		return badRequest("%s must include an uppercase letter", field)
	}
	if st.PasswordRequireLower && !lower {
		return badRequest("%s must include a lowercase letter", field)
	}
	if st.PasswordRequireDigit && !digit {
		return badRequest("%s must include a digit", field)
	}
	if st.PasswordRequireSymbol && !symbol {
		return badRequest("%s must include a symbol, for example ! ? # or -", field)
	}
	return nil
}

func checkProfile(displayName, email string) error {
	if utf8.RuneCountInString(displayName) > 100 {
		return badRequest("displayName must be at most 100 characters")
	}
	if utf8.RuneCountInString(email) > 254 {
		return badRequest("email must be at most 254 characters")
	}
	return nil
}

type roleJSON struct {
	Role    string  `json:"role"`
	Project *string `json:"project"`
}

type userJSON struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Disabled    bool   `json:"disabled"`
	Initial     bool   `json:"initial"`
	// How the account signs in; another user's are left out for a caller who does not administer
	// accounts (userView). OTPExpiresAt is when the one-time password stops working, while
	// MustChangePassword is true.
	LocalLogin         *bool   `json:"localLogin,omitempty"`
	SSOLogin           *bool   `json:"ssoLogin,omitempty"`
	MustChangePassword *bool   `json:"mustChangePassword,omitempty"`
	OTPExpiresAt       *string `json:"oneTimePasswordExpiresAt,omitempty"`
	MFAEnabled         *bool   `json:"mfaEnabled,omitempty"`
	// MFAEnrolledAt and RecoveryCodesLeft come with the user list only (Users > Two-step tab).
	MFAEnrolledAt     *string `json:"mfaEnrolledAt,omitempty"`
	RecoveryCodesLeft *int    `json:"recoveryCodesLeft,omitempty"`
	// The sign-in status comes with the user list only, to a caller who administers accounts.
	LastLoginAt  *string    `json:"lastLoginAt,omitempty"`
	LastLoginVia *string    `json:"lastLoginVia,omitempty"`
	Online       *bool      `json:"online,omitempty"`
	Roles        []roleJSON `json:"roles"`
	CreatedAt    string     `json:"createdAt"`
}

func toUser(u store.User) userJSON {
	return userJSON{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email,
		Disabled: u.Disabled, Initial: u.Initial, LocalLogin: &u.LocalLogin, SSOLogin: &u.SSOLogin, MustChangePassword: &u.MustChangePassword,
		OTPExpiresAt: optTS(u.OTPExpiresAt), MFAEnabled: &u.MFAEnabled, Roles: toRoles(u.Roles), CreatedAt: ts(u.CreatedAt)}
}

func toRoles(as []store.Assignment) []roleJSON {
	out := []roleJSON{}
	for _, a := range as {
		out = append(out, toRole(a))
	}
	return out
}

func toRole(a store.Assignment) roleJSON {
	r := roleJSON{Role: a.Role}
	if a.Project != "" {
		r.Project = &a.Project
	}
	return r
}

// itoa formats an id for an audit target or a cursor.
func itoa(id int64) string { return strconv.FormatInt(id, 10) }
