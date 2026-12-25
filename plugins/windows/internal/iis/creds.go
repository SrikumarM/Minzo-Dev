// SPDX-License-Identifier: Apache-2.0

package iis

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// Creds is what the connectAs, username and password inputs ask for; mode "" leaves the account as it is.
type Creds struct{ Mode, User, Password string }

// ReadCreds reads and checks connectAs, username and password. The password is read exactly as given and
// masked before anything else is written, and no error or log line ever holds it.
func ReadCreds() (Creds, error) {
	var c Creds
	c.Password = os.Getenv("INPUT_PASSWORD")
	if c.Password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(c.Password))
		if err := validPassword(c.Password); err != nil {
			return c, err
		}
	}
	var err error
	if c.Mode, err = task.Choice("connectAs", "pass_through", "specific_user"); err != nil {
		return c, err
	}
	if c.User = task.Input("username"); c.User != "" {
		if err := Account(c.User); err != nil {
			return c, err
		}
	}
	switch {
	case c.Mode == "specific_user" && c.User == "":
		return c, errors.New("the input username is required when connectAs is specific_user")
	case c.Mode == "specific_user" && c.Password == "":
		return c, errors.New("the input password is required when connectAs is specific_user; pass it from a secret variable")
	case c.Mode != "specific_user" && c.User != "":
		return c, errors.New("the input username is only used with connectAs specific_user")
	case c.Mode != "specific_user" && c.Password != "":
		return c, errors.New("the input password is only used with connectAs specific_user")
	}
	return c, nil
}

// CredsChange returns the log text of the account change c asks for, given the current userName and whether
// the stored password is the given one, or "" when nothing changes.
func CredsChange(c Creds, userName string, passwordSame bool) string {
	switch {
	case c.Mode == "pass_through" && userName != "":
		return fmt.Sprintf("connect with the visitor's own account (pass-through), not %s", userName)
	case c.Mode == "specific_user" && !samePrincipal(c.User, userName):
		return fmt.Sprintf("connect as %s, not %s", c.User, DescribeUser(userName))
	case c.Mode == "specific_user" && !passwordSame:
		return fmt.Sprintf("store a new password for %s", c.User)
	}
	return ""
}

func samePrincipal(a, b string) bool { return b != "" && strings.EqualFold(a, b) }

// DescribeUser is a stored IIS account for the log: pass-through when it is empty.
func DescribeUser(u string) string {
	if u == "" {
		return "pass-through"
	}
	return u
}
