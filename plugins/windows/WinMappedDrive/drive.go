// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// mapping is where a drive letter points, the user name it connects with ("" for the agent's own), and
// whether it is connected now or only remembered, as after the agent restarted.
type mapping struct {
	Path, User string
	Connected  bool
}

// drives is the agent account's drive letters. Get reports found=false for a letter without a mapping;
// Local reports a letter a local disk or another device holds. Letters are written as Z:.
type drives interface {
	Get(letter string) (mapping, bool, error)
	Local(letter string) (bool, error)
	Add(letter, path, user, password string) error
	Remove(letter string) error
}

var letterRe = regexp.MustCompile(`^[A-Za-z]:?$`)

func run(r *task.Run, open func() (drives, error)) error {
	// Mask the password before anything can fail and print it. It is read untrimmed, as spaces count in it.
	password := os.Getenv("INPUT_PASSWORD")
	if password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(password))
	}
	letter, err := task.Required("letter")
	if err != nil {
		return err
	}
	if !letterRe.MatchString(letter) {
		return fmt.Errorf("the input letter is %q; give one drive letter, such as Z", letter)
	}
	letter = strings.ToUpper(letter[:1]) + ":"
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	path := strings.TrimRight(task.Input("path"), `\`)
	if path != "" {
		if err := uncPath(path); err != nil {
			return err
		}
	} else if state == "present" {
		return fmt.Errorf("the input path is required for state present")
	}
	user := task.Input("username")
	if user != "" {
		if err := check.Line("username", user); err != nil {
			return err
		}
		if strings.HasPrefix(user, "-") || utf8.RuneCountInString(user) > 256 {
			return fmt.Errorf("the input username is %q; give an account such as CONTOSO\\builder, at most 256 characters, not starting with -", user)
		}
	}
	if state == "absent" && (user != "" || password != "") {
		return fmt.Errorf("the inputs username and password do not apply to state absent")
	}

	d, err := open()
	if err != nil {
		return err
	}
	cur, found, err := d.Get(letter)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("%s is not mapped", letter)
			return nil
		}
		if path != "" && !strings.EqualFold(cur.Path, path) {
			return fmt.Errorf("the input path: %s maps to %s, not %s, so it is left as it is", letter, cur.Path, path)
		}
		return r.Change(fmt.Sprintf("remove the mapping of %s to %s", letter, cur.Path), func() error { return d.Remove(letter) })
	}
	if found {
		same := strings.EqualFold(cur.Path, path) && (user == "" || strings.EqualFold(cur.User, user))
		if same && cur.Connected {
			task.Log("%s maps to %s", letter, cur.Path)
			return nil
		}
		what := fmt.Sprintf("map %s to %s (now %s)", letter, path, cur.Path)
		if same {
			what = fmt.Sprintf("connect %s to %s again, as it is remembered but not connected", letter, path)
			if user == "" {
				user = cur.User // keep the user name the remembered mapping had
			}
		} else if user != "" && !strings.EqualFold(cur.User, user) {
			what = fmt.Sprintf("map %s to %s as %s (now %s as %s)", letter, path, user, cur.Path, orOwn(cur.User))
		}
		return r.Change(what, func() error {
			if err := d.Remove(letter); err != nil {
				return err
			}
			err := d.Add(letter, path, user, password)
			if err == nil {
				return nil
			}
			// A wrong password or an unreachable share must not leave the letter unmapped: map it back as it was.
			if d.Add(letter, cur.Path, cur.User, "") == nil {
				return fmt.Errorf("%w; the old mapping to %s is restored", err, cur.Path)
			}
			return fmt.Errorf("%w; the old mapping to %s could not be restored", err, cur.Path)
		})
	}
	local, err := d.Local(letter)
	if err != nil {
		return err
	}
	if local {
		return fmt.Errorf("the input letter: %s is a local disk or another device, not a network drive", letter)
	}
	what := fmt.Sprintf("map %s to %s", letter, path)
	if user != "" {
		what += " as " + user
	}
	return r.Change(what, func() error { return d.Add(letter, path, user, password) })
}

func orOwn(user string) string {
	if user == "" {
		return "the agent's own account"
	}
	return user
}

// uncPath checks a network path: \\server\share, then folders, each name without / : * ? " < > |
// or a control character, and no . or .. names; \\.\ and \\?\ device paths are refused.
func uncPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("the input path is %q; %s", p, why) }
	if err := check.Line("path", p); err != nil {
		return err
	}
	rest, ok := strings.CutPrefix(p, `\\`)
	if !ok {
		return bad(`give a network path, such as \\fileserver\builds`)
	}
	parts := strings.Split(rest, `\`)
	if len(parts) < 2 {
		return bad(`give a server and a share, such as \\fileserver\builds`)
	}
	for _, s := range parts {
		switch {
		case s == "":
			return bad("it has an empty name between two backslashes")
		case s == "." || s == ".." || s == "?":
			return bad(`it cannot hold . or .. names, nor be a \\.\ or \\?\ device path`)
		case strings.ContainsAny(s, `/:*?"<>|`):
			return bad(`a name in it holds one of / : * ? " < > |`)
		case len(s) > 255:
			return bad("a name in it is longer than 255 characters")
		}
	}
	if strings.HasPrefix(parts[0], "-") {
		return bad("the server name cannot start with -")
	}
	return nil
}
