// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// envStore holds the lasting variables of one scope. Get reports found=false for a variable that
// is not set, and expand=true for one stored as an expandable string.
type envStore interface {
	Get(name string) (value string, expand, found bool, err error)
	Set(name, value string, expand bool) error
	Delete(name string) error
}

// opener opens the variables of scope machine or user; readOnly asks for read rights only.
type opener func(scope string, readOnly bool) (envStore, error)

var varRef = regexp.MustCompile(`%[^%;]+%`)

func run(r *task.Run, open opener, broadcast func() error) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := check.Line("name", name); err != nil {
		return err
	}
	if strings.Contains(name, "=") {
		return fmt.Errorf("the variable name %q holds =", name)
	}
	value := task.Input("value")
	if err := check.Line("value", value); err != nil {
		return err
	}
	scope, err := task.Choice("scope", "machine", "user")
	if err != nil {
		return err
	}
	if scope == "" {
		scope = "machine"
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	action, err := task.Choice("pathAction", "add", "remove")
	if err != nil {
		return err
	}
	entries := strings.FieldsFunc(task.Input("pathEntries"), func(r rune) bool { return r == ';' || r == '\n' || r == '\r' })
	for i := range entries {
		entries[i] = strings.TrimSpace(entries[i])
	}
	entries = slices.DeleteFunc(entries, func(e string) bool { return e == "" })
	switch {
	case value != "" && len(entries) > 0:
		return fmt.Errorf("give value or pathEntries, not both")
	case state == "absent" && value != "":
		return fmt.Errorf("state absent deletes the variable whatever it holds: leave the input value empty")
	case state == "absent" && len(entries) > 0:
		return fmt.Errorf("state absent deletes the whole variable: to take entries out, use pathAction remove with state present")
	case state != "absent" && value == "" && len(entries) == 0:
		return fmt.Errorf("give value, or pathEntries to add or remove")
	}

	s, err := open(scope, r.CheckOnly)
	if err != nil {
		return err
	}
	cur, curExpand, found, err := s.Get(name)
	if err != nil {
		return err
	}
	label := fmt.Sprintf("%s variable %s", scope, name)
	if found {
		task.Log(`The %s is "%s"`, label, cur)
	} else {
		task.Log("The %s is not set", label)
	}

	var apply func() error
	var what string
	if state == "absent" {
		if !found {
			return nil
		}
		what, apply = "delete the "+label, func() error { return s.Delete(name) }
	} else {
		want := value
		what = fmt.Sprintf(`set the %s to "%s"`, label, value)
		if len(entries) > 0 {
			var moved []string
			if want, moved = editPath(cur, entries, action == "remove"); len(moved) == 0 {
				return nil
			}
			what = fmt.Sprintf("add %s to the %s", strings.Join(moved, ";"), label)
			if action == "remove" {
				what = fmt.Sprintf("remove %s from the %s", strings.Join(moved, ";"), label)
			}
		}
		// An expandable string stays one, so a Path holding %SystemRoot% keeps working.
		expand := curExpand || varRef.MatchString(want)
		if found && want == cur && expand == curExpand {
			return nil
		}
		apply = func() error { return s.Set(name, want, expand) }
	}
	if err := r.Change(what, apply); err != nil || r.CheckOnly {
		return err
	}
	// Running programs that listen, such as Explorer, reread the environment; the agent itself does not.
	if err := broadcast(); err != nil {
		task.Warning("the variable is stored, but telling running programs failed: " + err.Error())
	}
	return nil
}

// editPath adds the missing entries at the end of the list cur, or removes the given ones, keeping
// the rest as written. It returns cur itself when nothing is to change, and the entries added or removed.
func editPath(cur string, entries []string, remove bool) (string, []string) {
	key := func(e string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(e), `\`)) }
	listed := map[string]bool{}
	for _, e := range entries {
		listed[key(e)] = true
	}
	parts := strings.Split(cur, ";")
	if remove {
		var kept, gone []string
		for _, p := range parts {
			if p != "" && listed[key(p)] {
				gone = append(gone, p)
			} else {
				kept = append(kept, p)
			}
		}
		if len(gone) == 0 {
			return cur, nil
		}
		return strings.Join(kept, ";"), gone
	}
	have := map[string]bool{}
	for _, p := range parts {
		have[key(p)] = true
	}
	out, added := cur, []string(nil)
	for _, e := range entries {
		if e == "" || have[key(e)] {
			continue
		}
		have[key(e)] = true
		if out != "" && !strings.HasSuffix(out, ";") {
			out += ";"
		}
		out += e
		added = append(added, e)
	}
	return out, added
}
