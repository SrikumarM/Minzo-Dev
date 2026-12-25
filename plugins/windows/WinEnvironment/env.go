// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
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

// variable is one variable to bring to the wanted state: a whole value, or path entries to add or remove.
// With the state present an empty value and no entries deletes the variable (a variables line NAME=).
type variable struct {
	name, value string
	entries     []string
}

func run(r *task.Run, open opener, broadcast func() error) error {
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
	vars, err := readVariables(state == "absent")
	if err != nil {
		return err
	}
	entries := strings.FieldsFunc(task.Input("pathEntries"), func(r rune) bool { return r == ';' || r == '\n' || r == '\r' })
	for i := range entries {
		entries[i] = strings.TrimSpace(entries[i])
	}
	entries = slices.DeleteFunc(entries, func(e string) bool { return e == "" })
	if vars != nil {
		switch {
		case task.Input("name") != "":
			return fmt.Errorf("give name or variables, not both")
		case value != "" || len(entries) > 0:
			return fmt.Errorf("the inputs value and pathEntries go with name; with variables give each NAME=value on its own line")
		}
		for _, v := range vars {
			if state == "absent" && v.value != "" {
				return fmt.Errorf("state absent deletes the variables whatever they hold: give the input variables as names only, not %s=%s", v.name, v.value)
			}
		}
	} else {
		name, err := task.Required("name")
		if err != nil {
			return fmt.Errorf("%w, or give the input variables", err)
		}
		if err := checkName("name", name); err != nil {
			return err
		}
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
		vars = []variable{{name, value, entries}}
	}

	s, err := open(scope, r.CheckOnly)
	if err != nil {
		return err
	}
	changed := false
	for _, v := range vars {
		did, err := apply(r, s, scope, v, state == "absent" || v.value == "" && len(v.entries) == 0, action == "remove")
		if err != nil {
			return err
		}
		changed = changed || did
	}
	if !changed || r.CheckOnly {
		return nil
	}
	// Running programs that listen, such as Explorer, reread the environment; the agent itself does not.
	if err := broadcast(); err != nil {
		task.Warning("the variables are stored, but telling running programs failed: " + err.Error())
	}
	return nil
}

// apply brings one variable to the wanted state and reports whether it made (or in checkOnly would make) a change.
func apply(r *task.Run, s envStore, scope string, v variable, remove, removeEntries bool) (bool, error) {
	cur, curExpand, found, err := s.Get(v.name)
	if err != nil {
		return false, err
	}
	label := fmt.Sprintf("%s variable %s", scope, v.name)
	if found {
		task.Log(`The %s is "%s"`, label, cur)
	} else {
		task.Log("The %s is not set", label)
	}
	var do func() error
	var what string
	if remove {
		if !found {
			return false, nil
		}
		what, do = "delete the "+label, func() error { return s.Delete(v.name) }
	} else {
		want := v.value
		what = fmt.Sprintf(`set the %s to "%s"`, label, v.value)
		if len(v.entries) > 0 {
			var moved []string
			if want, moved = editPath(cur, v.entries, removeEntries); len(moved) == 0 {
				return false, nil
			}
			what = fmt.Sprintf("add %s to the %s", strings.Join(moved, ";"), label)
			if removeEntries {
				what = fmt.Sprintf("remove %s from the %s", strings.Join(moved, ";"), label)
			}
		}
		// An expandable string stays one, so a Path holding %SystemRoot% keeps working.
		expand := curExpand || varRef.MatchString(want)
		if found && want == cur && expand == curExpand {
			return false, nil
		}
		do = func() error { return s.Set(v.name, want, expand) }
	}
	return true, r.Change(what, do)
}

// checkName refuses a name with a control character or an =, which no environment variable can have.
func checkName(input, name string) error {
	if err := check.Line(input, name); err != nil {
		return err
	}
	if strings.Contains(name, "=") {
		return fmt.Errorf("the input %s: the variable name %q holds =", input, name)
	}
	return nil
}

// readVariables reads the input variables: one NAME=value per line, NAME= to delete, or NAME alone for state
// absent. Blank lines are skipped; it is nil when the input is empty.
func readVariables(absent bool) ([]variable, error) {
	var out []variable
	seen := map[string]bool{}
	for _, line := range strings.Split(os.Getenv("INPUT_VARIABLES"), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		name, value, hasValue := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch {
		case name == "":
			return nil, fmt.Errorf("the input variables holds the line %q, which has no name before =", line)
		case !hasValue && !absent:
			return nil, fmt.Errorf("the input variables holds the line %q; write NAME=value, or NAME= to delete it", line)
		case seen[strings.ToLower(name)]:
			return nil, fmt.Errorf("the input variables names %s twice", name)
		}
		if err := checkName("variables", name); err != nil {
			return nil, err
		}
		if err := check.Line("variables", value); err != nil {
			return nil, err
		}
		seen[strings.ToLower(name)] = true
		out = append(out, variable{name: name, value: value})
	}
	return out, nil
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
