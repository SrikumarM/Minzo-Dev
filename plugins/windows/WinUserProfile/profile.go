// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// profile is a profile the machine lists: its owner's security id and its folder.
type profile struct{ SID, Path string }

// account is a resolved user: Exists is false for the security id of a deleted account, User is false
// for a group or another kind of account.
type account struct {
	SID, Name    string
	Exists, User bool
}

// profiles is the machine's user profiles. Dir is the folder profiles go in, such as C:\Users; Loaded
// reports a profile in use; Self is the security id of the account the agent runs as.
type profiles interface {
	Resolve(username string) (account, error)
	List() ([]profile, error)
	Dir() (string, error)
	Loaded(sid string) (bool, error)
	Self() (string, error)
	Create(sid, name string) (path string, err error)
	Delete(sid string) error
}

// serviceAccounts are Local System, Local Service and Network Service, whose profiles Windows needs.
var serviceAccounts = []string{"S-1-5-18", "S-1-5-19", "S-1-5-20"}

func run(r *task.Run, open func() (profiles, error)) error {
	username := task.Input("username")
	if username != "" {
		if err := check.Line("username", username); err != nil {
			return err
		}
		if strings.HasPrefix(username, "-") || utf8.RuneCountInString(username) > 256 {
			return fmt.Errorf("the input username is %q; give a user such as MinzoTestUser or CONTOSO\\builder, at most 256 characters, not starting with -", username)
		}
	}
	name := task.Input("name")
	if name != "" {
		if err := folderName(name); err != nil {
			return err
		}
	}
	removeMultiple, _, err := task.Bool("removeMultiple")
	if err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	switch {
	case state == "present" && username == "":
		return fmt.Errorf("the input username is required for state present")
	case state == "present" && removeMultiple:
		return fmt.Errorf("the input removeMultiple applies only to state absent")
	case state == "absent" && username == "" && name == "":
		return fmt.Errorf("the input username or name is required for state absent")
	}

	p, err := open()
	if err != nil {
		return err
	}
	list, err := p.List()
	if err != nil {
		return err
	}
	path := ""
	defer func() { task.SetOutput("path", path) }()
	if state == "present" {
		acc, err := p.Resolve(username)
		if err != nil {
			return fmt.Errorf("the input username: %w", err)
		}
		if !acc.Exists {
			return fmt.Errorf("the input username: no account has the security id %s, so no profile can be made for it", acc.SID)
		}
		if !acc.User {
			return fmt.Errorf("the input username: %s is not a user", acc.Name)
		}
		if i := slices.IndexFunc(list, func(x profile) bool { return strings.EqualFold(x.SID, acc.SID) }); i >= 0 {
			path = list[i].Path
			task.Log("%s has the profile %s", acc.Name, path)
			return nil
		}
		folder := name
		if folder == "" {
			folder = acc.Name[strings.LastIndex(acc.Name, `\`)+1:]
		}
		if dir, err := p.Dir(); err == nil {
			path = dir + `\` + folder // what a real run gets, unless Windows numbers it
		}
		return r.Change(fmt.Sprintf("create the profile of %s in the folder %s", acc.Name, folder), func() error {
			got, err := p.Create(acc.SID, folder)
			if err == nil {
				path = got
			}
			return err
		})
	}

	var targets []profile
	if username != "" {
		acc, err := p.Resolve(username)
		if err != nil {
			return fmt.Errorf("the input username: %w", err)
		}
		for _, x := range list {
			if strings.EqualFold(x.SID, acc.SID) {
				targets = append(targets, x)
			}
		}
	} else {
		dir, err := p.Dir()
		if err != nil {
			return err
		}
		want := dir + `\` + name
		for _, x := range list {
			if strings.EqualFold(strings.TrimRight(x.Path, `\`), want) {
				targets = append(targets, x)
			}
		}
		if len(targets) > 1 && !removeMultiple {
			var sids []string
			for _, x := range targets {
				sids = append(sids, x.SID)
			}
			return fmt.Errorf("the input name: %d profiles use %s (%s); set removeMultiple to true to remove them all", len(targets), want, strings.Join(sids, ", "))
		}
	}
	if len(targets) == 0 {
		task.Log("No profile to remove")
		return nil
	}
	// Every refusal is checked before the first removal.
	self, err := p.Self()
	if err != nil {
		return err
	}
	for _, x := range targets {
		switch {
		case strings.EqualFold(x.SID, self):
			return fmt.Errorf("refused: %s is the profile of the account the agent runs as", x.Path)
		case slices.ContainsFunc(serviceAccounts, func(s string) bool { return strings.EqualFold(s, x.SID) }):
			return fmt.Errorf("refused: %s is the profile of a built-in service account", x.Path)
		}
		loaded, err := p.Loaded(x.SID)
		if err != nil {
			return err
		}
		if loaded {
			return fmt.Errorf("refused: the profile %s is loaded, as its user is logged on or a program uses it", x.Path)
		}
	}
	var paths []string
	for _, x := range targets {
		paths = append(paths, x.Path)
	}
	path = strings.Join(paths, ",")
	for _, x := range targets {
		if err := r.Change(fmt.Sprintf("remove the profile %s of %s", x.Path, x.SID), func() error { return p.Delete(x.SID) }); err != nil {
			return err
		}
	}
	return nil
}

// folderName checks a profile folder name: one name, no path, at most 255 characters, none of
// \ / : * ? " < > | or a control character, not only dots and spaces, not a device name, not starting with -.
func folderName(v string) error {
	err := fmt.Errorf(`the input name is %q; give one folder name, at most 255 characters, none of \ / : * ? " < > |, not only dots and spaces, not a device name such as CON, not starting with -`, v)
	if check.Line("name", v) != nil || strings.ContainsAny(v, `\/:*?"<>|`) || utf8.RuneCountInString(v) > 255 ||
		strings.Trim(v, ". ") == "" || strings.HasPrefix(v, "-") {
		return err
	}
	base, _, _ := strings.Cut(strings.ToUpper(v), ".")
	base = strings.TrimRight(base, " ")
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"}, base) ||
		len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9' {
		return err
	}
	return nil
}
