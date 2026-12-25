// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// ace is one access entry of a share: Type Allow or Deny, Right Full, Change, Read or Custom.
type ace struct{ SID, Name, Type, Right string }

// share is an SMB share as Windows reports it. Special marks the administrative shares such as C$.
type share struct {
	Name, Path, Description, CachingMode, ScopeName, FolderEnumerationMode string
	EncryptData, Special                                                   bool
	Access                                                                 []ace
}

// member is an account by its security id, with its DOMAIN\name for the log.
type member struct{ SID, Name string }

// shares reads and changes the machine's SMB shares. Params are named as the parameters of New-SmbShare
// and Set-SmbShare; Access applies one of grant, revoke, block or unblock to the account sid. Find lists the
// shares of that name in every scope; a non-empty scope names the share's scope to the changing calls.
type shares interface {
	Find(name string) ([]share, error)
	Resolve(account string) (member, error)
	Create(params map[string]any) error
	Set(name, scope string, params map[string]any) error
	Access(name, scope, op, sid, right string) error
	Remove(name, scope string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

// scopeName is a server name a share can be scoped to, as a cluster role or an alias gives it.
var scopeName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,253}[A-Za-z0-9])?$`)

// lists are the access inputs with the right each grants; Deny stands for the denied list.
var lists = []struct{ input, right, param string }{
	{"fullAccess", "Full", "FullAccess"}, {"changeAccess", "Change", "ChangeAccess"},
	{"readAccess", "Read", "ReadAccess"}, {"denyAccess", "Deny", "NoAccess"},
}

// step is one change, planned before any is applied so a refused change applies none.
type step struct {
	what  string
	apply func() error
}

func run(r *task.Run, s shares) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	path := task.Input("path")
	if path != "" {
		if err := check.Path("path", path); err != nil {
			return err
		}
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	settings, err := wantedSettings()
	if err != nil {
		return err
	}
	scope := task.Input("scopeName")
	if scope != "" && !scopeName.MatchString(scope) {
		return fmt.Errorf("the input scopeName is %q; give a server name such as fs01 or fs01.example.com", scope)
	}
	ruleAction, err := task.Choice("ruleAction", "set", "add")
	if err != nil {
		return err
	}
	accounts := map[string][]string{} // right to the accounts as written
	for _, l := range lists {
		for _, a := range task.List(l.input) {
			if err := checkAccount(l.input, a); err != nil {
				return err
			}
			accounts[l.right] = append(accounts[l.right], a)
		}
	}

	if state == "absent" {
		have, err := find(s, name, scope)
		if err != nil || have == nil {
			return err
		}
		if have.Special {
			return special(name)
		}
		return ready.Change(r, "remove the share "+name, s.Ready, func() error { return s.Remove(name, scope) })
	}

	if path == "" {
		return errors.New("the input path is required when state is present")
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return fmt.Errorf("the input path is %q, which is not an existing folder on this machine", path)
	}
	// Accounts are resolved before any change, so a misspelt name fails the step before the share is touched.
	want := map[string]string{} // SID to right
	var order []member
	for _, l := range lists {
		for _, a := range accounts[l.right] {
			m, err := s.Resolve(a)
			if err != nil {
				return fmt.Errorf("the input %s: %w", l.input, err)
			}
			if prev, ok := want[m.SID]; ok {
				if prev != l.right {
					return fmt.Errorf("the account %s is in both %s and %s; give each account in one list only", a, inputOf(prev), l.input)
				}
				continue
			}
			want[m.SID] = l.right
			order = append(order, m)
		}
	}

	have, err := find(s, name, scope)
	if err != nil {
		return err
	}
	var steps []step
	switch {
	case have == nil:
		task.Log("The share %s does not exist", name)
		steps = createSteps(s, name, scope, path, settings, order, want)
	case !samePath(have.Path, path):
		if !force {
			return fmt.Errorf("the share %s exists for the folder %s, not %s; set the input force to true to remove it and create it again", name, have.Path, path)
		}
		task.Log("The share %s exists for the folder %s", name, have.Path)
		steps = append([]step{{"remove the share " + name + " to create it again for " + path, func() error { return s.Remove(name, scope) }}},
			createSteps(s, name, scope, path, settings, order, want)...)
	default:
		task.Log("The share %s exists for %s: caching %s, encrypted %v, %d access entries", name, have.Path, have.CachingMode, have.EncryptData, len(have.Access))
		steps = append(settingSteps(s, name, scope, settings, *have), accessSteps(s, name, scope, *have, order, want, accounts, ruleAction == "add")...)
	}
	if have != nil && have.Special && len(steps) > 0 {
		return special(name)
	}
	for _, st := range steps {
		if err := ready.Change(r, st.what, s.Ready, st.apply); err != nil {
			return err
		}
	}
	return nil
}

// checkName accepts the share names Windows takes, with $ only as the last character for a hidden share.
func checkName(n string) error {
	if len([]rune(n)) > 80 || strings.ContainsAny(n, `\/[]:|<>+=;,?*"`) || check.Line("name", n) != nil ||
		strings.HasPrefix(n, "-") || strings.Contains(strings.TrimSuffix(n, "$"), "$") || strings.Trim(n, ". $") == "" {
		return fmt.Errorf(`the input name is %q, which is not a share name: 1 to 80 characters, none of \ / [ ] : | < > + = ; , ? * " or a control character, not starting with -, and $ only at the end`, n)
	}
	return nil
}

// checkAccount accepts name, DOMAIN\name and .\name for this machine.
func checkAccount(input, a string) error {
	domain, user, hasDomain := strings.Cut(a, `\`)
	if !hasDomain {
		domain, user = "", a
	}
	if strings.HasPrefix(a, "-") || hasDomain && domain != "." && check.Account(input, domain, 256) != nil || check.Account(input, user, 256) != nil {
		return fmt.Errorf(`the input %s holds %q, which is not an account name such as BUILTIN\Administrators, .\deploy or Everyone`, input, a)
	}
	return nil
}

// wantedSettings reads the optional settings as Set-SmbShare parameters; an empty input is left out.
func wantedSettings() (map[string]any, error) {
	w := map[string]any{}
	if d := task.Input("description"); d != "" {
		if err := check.Line("description", d); err != nil {
			return nil, err
		}
		w["Description"] = d
	}
	mode, err := task.Choice("cachingMode", "Manual", "Documents", "Programs", "None")
	if err != nil {
		return nil, err
	}
	if mode != "" {
		w["CachingMode"] = mode
	}
	enc, set, err := task.Bool("encryptData")
	if err != nil {
		return nil, err
	}
	if set {
		w["EncryptData"] = enc
	}
	list, set, err := task.Bool("list")
	if err != nil {
		return nil, err
	}
	if set {
		w["FolderEnumerationMode"] = map[bool]string{true: "Unrestricted", false: "AccessBased"}[list]
	}
	return w, nil
}

// find is the share name, in the scope given or else in whichever scope holds it.
func find(s shares, name, scope string) (*share, error) {
	found, err := s.Find(name)
	if err != nil {
		return nil, err
	}
	if scope != "" {
		var in []share
		for _, f := range found {
			if strings.EqualFold(f.ScopeName, scope) {
				in = append(in, f)
			}
		}
		found = in
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return &found[0], nil
	}
	return nil, fmt.Errorf("%d shares are named %s, in different scopes; set the input scopeName to the scope of the one to manage", len(found), name)
}

func special(name string) error {
	return fmt.Errorf("the share %s is a Windows administrative share; this task reads it but does not change or remove it", name)
}

func inputOf(right string) string {
	for _, l := range lists {
		if l.right == right {
			return l.input
		}
	}
	return right
}

// samePath compares folders as Windows does: without case, and with or without a trailing backslash.
func samePath(a, b string) bool {
	norm := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, "/", `\`), `\`) }
	return strings.EqualFold(norm(a), norm(b))
}

func createSteps(s shares, name, scope, path string, settings map[string]any, order []member, want map[string]string) []step {
	p := map[string]any{"Name": name, "Path": path}
	if scope != "" {
		p["ScopeName"] = scope
	}
	for k, v := range settings {
		p[k] = v
	}
	var who []string
	for _, l := range lists {
		var sids []string
		for _, m := range order {
			if want[m.SID] == l.right {
				sids = append(sids, m.SID)
				who = append(who, fmt.Sprintf("%s %s", m.Name, strings.ToLower(l.right)))
			}
		}
		if len(sids) > 0 {
			p[l.param] = sids
		}
	}
	what := fmt.Sprintf("create the share %s for %s", name, path)
	if len(who) > 0 {
		what += " with access " + strings.Join(who, ", ")
	} else {
		what += " with the Windows default access, Everyone read"
	}
	return []step{{what, func() error { return s.Create(p) }}}
}

func settingSteps(s shares, name, scope string, want map[string]any, h share) []step {
	set := map[string]any{}
	var diffs []string
	for k, v := range want {
		same := map[string]bool{
			"Description":           v == any(h.Description),
			"CachingMode":           strings.EqualFold(fmt.Sprint(v), h.CachingMode),
			"EncryptData":           v == any(h.EncryptData),
			"FolderEnumerationMode": strings.EqualFold(fmt.Sprint(v), h.FolderEnumerationMode),
		}[k]
		if !same {
			set[k] = v
			diffs = append(diffs, fmt.Sprintf("%s to %v", k, v))
		}
	}
	if len(set) == 0 {
		return nil
	}
	sort.Strings(diffs)
	return []step{{fmt.Sprintf("set %s on the share %s", strings.Join(diffs, ", "), name), func() error { return s.Set(name, scope, set) }}}
}

// accessSteps brings each access list that was given to exactly its accounts, compared by SID:
// grant what differs, revoke the right from others holding it, and block or unblock for the denied list.
// With add (the input ruleAction add) the given accounts are granted or denied and nobody loses access.
func accessSteps(s shares, name, scope string, h share, order []member, want map[string]string, accounts map[string][]string, add bool) []step {
	allow := map[string]string{}
	denied := map[string]bool{}
	for _, a := range h.Access {
		switch {
		case strings.EqualFold(a.Type, "Deny"):
			denied[a.SID] = true
		case allow[a.SID] != "":
			allow[a.SID] = "Custom" // two entries for one account: grant sets it to one
		default:
			allow[a.SID] = a.Right
		}
	}
	var steps []step
	op := func(what, op, sid, right string) {
		steps = append(steps, step{what, func() error { return s.Access(name, scope, op, sid, right) }})
	}
	for _, m := range order {
		if right := want[m.SID]; right != "Deny" && !strings.EqualFold(allow[m.SID], right) {
			op(fmt.Sprintf("grant %s %s access to the share %s", m.Name, strings.ToLower(right), name), "grant", m.SID, right)
		}
	}
	done := map[string]bool{}
	for _, a := range h.Access {
		if strings.EqualFold(a.Type, "Allow") && len(accounts[a.Right]) > 0 && !done[a.SID] && (want[a.SID] == "Deny" || !add && want[a.SID] == "") {
			done[a.SID] = true
			op(fmt.Sprintf("revoke the %s access of %s to the share %s", strings.ToLower(a.Right), a.Name, name), "revoke", a.SID, "")
		}
	}
	if len(accounts["Deny"]) == 0 {
		return steps
	}
	for _, m := range order {
		if want[m.SID] == "Deny" && !denied[m.SID] {
			op(fmt.Sprintf("deny %s access to the share %s", m.Name, name), "block", m.SID, "")
		}
	}
	for _, a := range h.Access {
		if !add && strings.EqualFold(a.Type, "Deny") && want[a.SID] != "Deny" && !done[a.SID+"/deny"] {
			done[a.SID+"/deny"] = true
			op(fmt.Sprintf("stop denying %s access to the share %s", a.Name, name), "unblock", a.SID, "")
		}
	}
	return steps
}
