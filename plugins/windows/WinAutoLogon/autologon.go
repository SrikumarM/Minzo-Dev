// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// Names of the Winlogon registry values this task reads and writes.
const (
	vAuto     = "AutoAdminLogon"
	vUser     = "DefaultUserName"
	vDomain   = "DefaultDomainName"
	vCount    = "AutoLogonCount"
	vPlainPwd = "DefaultPassword"
)

// errNoRights is what Secret returns when the agent may not read the LSA secret.
var errNoRights = errors.New("reading the stored auto logon password needs an agent running as administrator")

// winlogon is the auto logon settings: the Winlogon registry values, and the LSA secret DefaultPassword that
// Windows reads the password from. Every Set and Delete changes the machine; Values and Secret only read.
type winlogon interface {
	// Values returns the values above that exist, AutoLogonCount as a decimal number.
	Values() (map[string]string, error)
	SetString(name, value string) error
	SetCount(n uint32) error
	Delete(name string) error
	// Secret returns the stored password, and whether there is one; errNoRights without the rights.
	Secret() (password string, exists bool, err error)
	SetSecret(password string) error
	DeleteSecret() error
	// ComputerName is this machine's NetBIOS name, which Winlogon writes as a local account's domain.
	ComputerName() (string, error)
	// Ready fails when the agent cannot change automatic logon; it is checked before a change, so a refused step reports none.
	Ready() error
}

type opener func() (winlogon, error)

var domainRe = regexp.MustCompile(`^(\.|[A-Za-z0-9][A-Za-z0-9.-]{0,254})$`)

// maxPassword is the longest password Windows takes for an account.
const maxPassword = 256

// settings is what the inputs ask for.
type settings struct {
	present      bool
	user, domain string // domain "." is this machine, "" (a UPN) leaves DefaultDomainName
	password     string // "" leaves the stored password
	count        int    // -1 leaves the limit, 0 removes it
	countGiven   bool
}

// splitUser parses DOMAIN\user, .\user, user@dns.domain or user; a local account's domain is ".".
func splitUser(v string) (user, domain string, err error) {
	bad := fmt.Errorf(`the input username is %q; give user, .\user, DOMAIN\user or user@dns.domain`, v)
	if err := check.Line("username", v); err != nil {
		return "", "", err
	}
	if d, u, ok := strings.Cut(v, `\`); ok {
		if !domainRe.MatchString(d) || check.Account("username", u, 104) != nil {
			return "", "", bad
		}
		return u, d, nil
	}
	if u, d, ok := strings.Cut(v, "@"); ok {
		if check.Account("username", u, 104) != nil || d == "." || !domainRe.MatchString(d) || !strings.Contains(d, ".") {
			return "", "", bad
		}
		return v, "", nil
	}
	if check.Account("username", v, 104) != nil {
		return "", "", bad
	}
	return v, ".", nil
}

// validPassword checks the password without ever putting it in the error.
func validPassword(p string) error {
	if strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("the input password holds a new line or another control character, which a logon password cannot hold")
	}
	if !utf8.ValidString(p) {
		return errors.New("the input password is not valid UTF-8 text")
	}
	if n := utf8.RuneCountInString(p); n > maxPassword {
		return fmt.Errorf("the input password has %d characters; at most %d are allowed", n, maxPassword)
	}
	return nil
}

func readInputs() (settings, error) {
	s := settings{count: -1}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return s, err
	}
	s.present = state != "absent"
	// The password is read exactly as given and masked before anything else is written.
	s.password = os.Getenv("INPUT_PASSWORD")
	if s.password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s.password))
		if err := validPassword(s.password); err != nil {
			return s, err
		}
	}
	username := task.Input("username")
	if v := task.Input("logonCount"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || n > 1<<32-1 {
			return s, fmt.Errorf("the input logonCount is %q; give a whole number from 0 (no limit) to 4294967295", v)
		}
		s.count, s.countGiven = int(n), true
	}
	if !s.present {
		if username != "" || s.password != "" || s.countGiven {
			return s, errors.New("the inputs username, password and logonCount are used only with the state present")
		}
		return s, nil
	}
	if username == "" {
		return s, errors.New("the input username is required when the state is present")
	}
	s.user, s.domain, err = splitUser(username)
	return s, err
}

func run(r *task.Run, open opener) error {
	s, err := readInputs()
	if err != nil {
		return err
	}
	w, err := open()
	if err != nil {
		return err
	}
	cur, err := w.Values()
	if err != nil {
		return err
	}
	set := func(name, value string) error {
		if v, ok := cur[name]; ok && (v == value || name == vDomain && strings.EqualFold(v, value)) {
			return nil
		}
		return ready.Change(r, fmt.Sprintf("set the Winlogon value %s to %s", name, value), w.Ready, func() error { return w.SetString(name, value) })
	}
	del := func(name, what string) error {
		if _, ok := cur[name]; !ok {
			return nil
		}
		return ready.Change(r, what, w.Ready, func() error { return w.Delete(name) })
	}

	if s.present {
		if err := set(vUser, s.user); err != nil {
			return err
		}
		// A local account gets the machine's name, as Winlogon itself writes it after each logon.
		if s.domain == "." {
			if s.domain, err = w.ComputerName(); err != nil {
				return err
			}
		}
		if s.domain != "" {
			if err := set(vDomain, s.domain); err != nil {
				return err
			}
		}
	}
	// A plain-text password another tool left moves into the LSA secret, unless a new one is given.
	if plain, ok := cur[vPlainPwd]; ok && s.present && s.password == "" && plain != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(plain))
		s.password = plain
	}
	// The password before AutoAdminLogon, so Windows never tries a logon without it.
	if s.password != "" || !s.present {
		pwd, exists, err := w.Secret()
		switch {
		case errors.Is(err, errNoRights) && r.CheckOnly:
			task.Warning("Check only cannot read the stored auto logon password without administrator rights, so it does not compare it; a real run sets it if it differs")
		case errors.Is(err, errNoRights):
			// Even an administrator may be refused the read; the store is then still tried.
			task.Log("The stored auto logon password cannot be read here, so it is written without comparing")
			if s.present {
				err = ready.Change(r, "store the auto logon password as an LSA secret", w.Ready, func() error { return w.SetSecret(s.password) })
			} else {
				err = ready.Change(r, "delete the stored auto logon password", w.Ready, w.DeleteSecret)
			}
			if err != nil {
				return err
			}
		case err != nil:
			return err
		case s.present && pwd != s.password:
			if err := ready.Change(r, "store the auto logon password as an LSA secret", w.Ready, func() error { return w.SetSecret(s.password) }); err != nil {
				return err
			}
		case !s.present && exists:
			if err := ready.Change(r, "delete the stored auto logon password", w.Ready, w.DeleteSecret); err != nil {
				return err
			}
		}
	}
	if err := del(vPlainPwd, "delete the plain-text Winlogon value "+vPlainPwd); err != nil {
		return err
	}
	if !s.present {
		if err := del(vCount, "delete the Winlogon value "+vCount); err != nil {
			return err
		}
		if v, ok := cur[vAuto]; ok && v != "0" {
			return ready.Change(r, "turn automatic logon off", w.Ready, func() error { return w.SetString(vAuto, "0") })
		}
		return nil
	}
	switch {
	case s.countGiven && s.count == 0:
		err = del(vCount, "remove the auto logon count limit")
	case s.countGiven && cur[vCount] != strconv.Itoa(s.count):
		err = ready.Change(r, fmt.Sprintf("set the auto logon count to %d", s.count), w.Ready, func() error { return w.SetCount(uint32(s.count)) })
	}
	if err != nil {
		return err
	}
	return set(vAuto, "1")
}
