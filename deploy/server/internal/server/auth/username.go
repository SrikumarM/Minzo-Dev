// SPDX-License-Identifier: Apache-2.0

package auth

import "regexp"

// UsernameRule is what a local account name may be, and UsernameHelp says it in words. One rule
// lives here because three callers make accounts - the users route, the first-run setup route and
// bootstrap-admin - and a name they disagreed about would be an account one of them cannot name.
var UsernameRule = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

const UsernameHelp = "username must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'"
