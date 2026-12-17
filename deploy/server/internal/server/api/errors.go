// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/server/rbac"
)

// apiError is an error with the HTTP status and code the client sees (docs/api/rest.md#errors).
type apiError struct {
	status int
	code   string
	msg    string
	// reason and perm go into the access.denied audit row of a refused mutation.
	reason string
	perm   string
	// diagnostics explain an unprocessable pipeline; nil: none.
	diagnostics []diag.Diagnostic
}

func (e *apiError) Error() string { return e.code + ": " + e.msg }

func badRequest(format string, args ...any) error {
	return &apiError{status: http.StatusBadRequest, code: "bad_request", msg: fmt.Sprintf(format, args...)}
}

func notFound(what string) error {
	return &apiError{status: http.StatusNotFound, code: "not_found", msg: what + " not found"}
}

func conflictErr(format string, args ...any) error {
	return &apiError{status: http.StatusConflict, code: "conflict", msg: fmt.Sprintf(format, args...), reason: "conflict"}
}

// refused is a 400 or 409 with a code of its own, such as confirm_mismatch or active_runs; the
// code is also the reason in the access.denied row of a 409.
func refused(status int, code, format string, args ...any) *apiError {
	return &apiError{status: status, code: code, msg: fmt.Sprintf(format, args...), reason: code}
}

// unprocessable refuses a valid request the server cannot carry out, such as a pipeline that does
// not compile; diags, when not nil, say why.
func unprocessable(diags []diag.Diagnostic, format string, args ...any) error {
	return &apiError{status: http.StatusUnprocessableEntity, code: "unprocessable", msg: fmt.Sprintf(format, args...),
		diagnostics: diags}
}

// badGateway reports that the git host could not be reached.
func badGateway(format string, args ...any) error {
	return &apiError{status: http.StatusBadGateway, code: "bad_gateway", msg: fmt.Sprintf(format, args...)}
}

// forbidden refuses a request; reason names the rule in the audit row.
func forbidden(reason, format string, args ...any) error {
	return &apiError{status: http.StatusForbidden, code: "forbidden", msg: fmt.Sprintf(format, args...), reason: reason}
}

// missing refuses a caller who lacks perm.
func missing(perm rbac.Permission) error {
	return &apiError{status: http.StatusForbidden, code: "forbidden", msg: "missing permission " + string(perm),
		reason: "permission", perm: string(perm)}
}

var (
	errUnauthorized = &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "sign in first"}
	errBadLogin     = &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "wrong username or password"}
	errSSOOnly      = &apiError{status: http.StatusUnauthorized, code: "sso_only", msg: "this account has no local password; sign in with single sign-on"}
	errRateLimited  = &apiError{status: http.StatusTooManyRequests, code: "rate_limited", msg: "too many attempts; wait a minute and try again"}
	errInternal     = &apiError{status: http.StatusInternalServerError, code: "internal", msg: "internal error; the server log has the details"}
	errMaintenance  = &apiError{status: http.StatusServiceUnavailable, code: "maintenance",
		msg: "the database is being restored from a backup; Minzo Dev restarts when it is done, try again in a few minutes"}
	errOTPExpired = &apiError{status: http.StatusForbidden, code: "one_time_password_expired",
		msg: "this one-time password has expired; ask an administrator for a new one"}
	errPasswordDue = &apiError{status: http.StatusForbidden, code: "password_change_required",
		msg: "change your one-time password first", reason: "password_change_required"}
	errLocalOff = refused(http.StatusConflict, "local_off", "this account has no local password; an administrator can turn on its local sign-in")
)
