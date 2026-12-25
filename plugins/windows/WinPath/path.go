// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// envStore holds the lasting variables of one scope. Get reports found=false for a variable that is not
// set, and expand=true for one stored as an expandable string (REG_EXPAND_SZ). Values are raw: %NAME% stays.
type envStore interface {
	Get(name string) (value string, expand, found bool, err error)
	Set(name, value string, expand bool) error
}

// opener opens the variables of scope machine or user; readOnly asks for read rights only.
type opener func(scope string, readOnly bool) (envStore, error)

// spec is the checked inputs.
type spec struct {
	name, state, scope string
	elements           []string
}

var (
	varRef   = regexp.MustCompile(`%[^%;]+%`)
	startRef = regexp.MustCompile(`^%[A-Za-z0-9_()#$@{}\[\]~.+-]+%`)
	drive    = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
)

// maxValue is the longest value Windows keeps for one environment variable, in characters.
const maxValue = 32767

// choice reads a pickList input through in, matched without case; def when empty.
func choice(in func(string) string, name, def string, options ...string) (string, error) {
	v := in(name)
	if v == "" {
		return def, nil
	}
	for _, o := range options {
		if strings.EqualFold(o, v) {
			return o, nil
		}
	}
	return "", fmt.Errorf("the input %s is %q, not one of %s", name, v, strings.Join(options, ", "))
}

// parse checks every input before anything is read; in returns an input's value, trimmed.
func parse(in func(string) string) (spec, error) {
	s := spec{name: in("name")}
	if s.name == "" {
		s.name = "PATH"
	}
	if err := check.Line("name", s.name); err != nil {
		return s, err
	}
	if strings.Contains(s.name, "=") {
		return s, fmt.Errorf("the input name is %q; a variable name cannot hold =", s.name)
	}
	var err error
	if s.state, err = choice(in, "state", "present", "present", "absent"); err != nil {
		return s, err
	}
	if s.scope, err = choice(in, "scope", "machine", "machine", "user"); err != nil {
		return s, err
	}
	seen := map[string]bool{}
	for _, e := range strings.FieldsFunc(in("elements"), func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }) {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		// Removing may name any entry, so a stray relative one can be taken out.
		if err := check.Line("elements", e); err != nil {
			return s, err
		}
		if s.state == "present" {
			if err := checkElement(e); err != nil {
				return s, err
			}
		}
		if k := key(e); !seen[k] {
			seen[k] = true
			s.elements = append(s.elements, e)
		}
	}
	if len(s.elements) == 0 {
		return s, fmt.Errorf("the input elements is required: give one or more folders, one per line or separated by ;")
	}
	return s, nil
}

// checkElement accepts an absolute folder (C:\x or \\server\share\x) or one that starts with %NAME%; a
// relative entry would make programs search whatever folder they run in.
func checkElement(e string) error {
	bad := func(why string) error { return fmt.Errorf("the input elements holds %q; %s", e, why) }
	rest := e
	switch s := strings.ReplaceAll(e, "/", `\`); {
	case strings.HasPrefix(s, `\\.\`) || strings.HasPrefix(s, `\\?\`):
		return bad(`device paths starting \\.\ or \\?\ are refused`)
	case drive.MatchString(e):
		rest = e[3:]
	case strings.HasPrefix(s, `\\`) && len(strings.FieldsFunc(s, func(r rune) bool { return r == '\\' })) >= 2:
		rest = e[2:]
	case startRef.MatchString(e):
		rest = e[len(startRef.FindString(e)):]
	default:
		return bad(`give an absolute folder such as C:\Tools\bin, \\server\share\bin, or one starting with a variable such as %SystemRoot%\bin`)
	}
	if strings.ContainsAny(rest, `<>:"|?*`) {
		return bad(`it holds one of < > : " | ? *`)
	}
	for _, seg := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		if seg == "." || seg == ".." {
			return bad("it cannot hold . or .. segments")
		}
	}
	return nil
}

// key is how two entries are compared: without case and without a trailing backslash; a drive root keeps its one.
func key(e string) string {
	k := strings.ToLower(strings.TrimSpace(e))
	t := strings.TrimRight(k, `\/`)
	if strings.HasSuffix(t, ":") && t != k {
		t += `\` // C:\ is the root of the drive; C: alone is the drive's current folder
	}
	return t
}

// merge adds the missing elements at the end of the list cur, in the order given, or removes every entry
// that matches one. The other entries keep their text and order. It returns cur itself when nothing is to
// change, and the entries added or removed.
func merge(cur string, elements []string, remove bool) (string, []string) {
	listed := map[string]bool{}
	for _, e := range elements {
		listed[key(e)] = true
	}
	parts := strings.Split(cur, ";")
	if remove {
		var kept, gone []string
		for _, p := range parts {
			if strings.TrimSpace(p) != "" && listed[key(p)] {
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
	for _, e := range elements {
		if have[key(e)] {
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

func run(r *task.Run, in func(string) string, open opener, broadcast func() error) error {
	s, err := parse(in)
	if err != nil {
		return err
	}
	st, err := open(s.scope, r.CheckOnly)
	if err != nil {
		return err
	}
	cur, curExpand, found, err := st.Get(s.name)
	if err != nil {
		return err
	}
	label := fmt.Sprintf("%s variable %s", s.scope, s.name)
	if found {
		task.Log(`The %s is "%s"`, label, cur)
	} else {
		task.Log("The %s is not set", label)
	}
	if s.state == "absent" && !found {
		return nil
	}
	want, moved := merge(cur, s.elements, s.state == "absent")
	if len(moved) == 0 {
		return nil
	}
	// The type is kept; only an added %NAME% element makes a plain string expandable, so it works.
	expand := curExpand
	what := fmt.Sprintf("remove %s from the %s", strings.Join(moved, ";"), label)
	if s.state == "present" {
		if n := len(utf16.Encode([]rune(want))); n > maxValue {
			return fmt.Errorf("the %s would be %d characters long, over the %d Windows keeps", label, n, maxValue)
		}
		expand = expand || varRef.MatchString(strings.Join(moved, ";"))
		what = fmt.Sprintf("add %s to the %s", strings.Join(moved, ";"), label)
	}
	if err := r.Change(what, func() error { return st.Set(s.name, want, expand) }); err != nil || r.CheckOnly {
		return err
	}
	// Running programs that listen, such as Explorer, reread the environment; the agent itself does not.
	if err := broadcast(); err != nil {
		task.Warning("the variable is stored, but telling running programs failed: " + err.Error())
	}
	return nil
}
