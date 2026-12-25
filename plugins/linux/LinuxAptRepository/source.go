// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// entry is one one-line apt source: deb [options] uri suite [components].
type entry struct {
	typ     string   // deb or deb-src
	options []string // the words inside [ ], as written
	uri     string
	suite   string
	comps   []string
}

// String is the entry as one line with single spaces.
func (e entry) String() string {
	var b strings.Builder
	b.WriteString(e.typ)
	if len(e.options) > 0 {
		b.WriteString(" [" + strings.Join(e.options, " ") + "]")
	}
	b.WriteString(" " + e.uri + " " + e.suite)
	for _, c := range e.comps {
		b.WriteString(" " + c)
	}
	return b.String()
}

// key is what makes two entries the same source for apt: spacing, the order of the options and a final /
// on the address do not count.
func (e entry) key() string {
	opts := slices.Clone(e.options)
	slices.Sort(opts)
	return strings.Join([]string{e.typ, strings.Join(opts, " "), strings.TrimRight(e.uri, "/"), e.suite,
		strings.Join(e.comps, " ")}, "\x00")
}

// parseEntry reads a source line without a leading #. A # word ends the line, as apt reads it.
func parseEntry(s string) (entry, bool) {
	var e entry
	s = strings.TrimSpace(s)
	typ, rest := s, ""
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		typ, rest = s[:i], s[i+1:]
	}
	if typ != "deb" && typ != "deb-src" {
		return e, false
	}
	e.typ = typ
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "[") {
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return e, false
		}
		e.options = strings.Fields(rest[1:end])
		rest = rest[end+1:]
	}
	var words []string
	for _, w := range strings.Fields(rest) {
		if strings.HasPrefix(w, "#") {
			break
		}
		words = append(words, w)
	}
	if len(words) < 2 {
		return e, false
	}
	e.uri, e.suite, e.comps = words[0], words[1], words[2:]
	return e, true
}

// parseLine reads one line of a .list file: whether it is an entry, and whether it is on (not commented out).
func parseLine(line string) (e entry, enabled, ok bool) {
	t := strings.TrimSpace(line)
	enabled = !strings.HasPrefix(t, "#")
	e, ok = parseEntry(strings.TrimLeft(t, "# \t"))
	return e, enabled, ok
}

var (
	optionWord = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*[+-]?=[A-Za-z0-9._+~:/,=-]+$`)
	suiteWord  = regexp.MustCompile(`^[A-Za-z0-9._+~/-]+$`)
	compWord   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~/-]*$`)
	schemeRe   = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
	ppaName    = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*$`)
)

// uriBad are the characters an address may not hold: they would end the word or the line for apt, or
// only make sense to a shell.
const uriBad = "[]#\"'`\\$;|&<>{}^"

// checkEntry refuses an entry apt would not read the way it is written.
func checkEntry(e entry) error {
	for _, o := range e.options {
		if !optionWord.MatchString(o) {
			return fmt.Errorf("the input repo has the option %q: write options as name=value inside [ ]", o)
		}
	}
	if err := checkURI(e.uri); err != nil {
		return err
	}
	if s := strings.ReplaceAll(e.suite, "$(ARCH)", "a"); !suiteWord.MatchString(s) || strings.HasPrefix(s, "-") {
		return fmt.Errorf("the input repo has the suite %q: use letters, digits and . _ + ~ / -", e.suite)
	}
	flat := strings.HasSuffix(e.suite, "/")
	switch {
	case flat && len(e.comps) > 0:
		return fmt.Errorf("the input repo has the flat suite %q (ending in /), which takes no components", e.suite)
	case !flat && len(e.comps) == 0:
		return fmt.Errorf("the input repo needs at least one component after the suite %q, such as main", e.suite)
	}
	for _, c := range e.comps {
		if !compWord.MatchString(c) {
			return fmt.Errorf("the input repo has the component %q: use letters, digits and . _ + ~ / -", c)
		}
	}
	return nil
}

// checkURI refuses an address without a scheme, with a user name or password (which would land in a file
// anyone can read: use /etc/apt/auth.conf.d), or with a character apt or a reader would take apart.
func checkURI(v string) error {
	if strings.ContainsAny(v, uriBad) || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return fmt.Errorf("the input repo has the address %q, which holds a character an address may not: %s", v, uriBad)
	}
	scheme, _, ok := strings.Cut(v, ":")
	if !ok || !schemeRe.MatchString(scheme) {
		return fmt.Errorf("the input repo has the address %q, which is not a URI such as https://repo.example.com/apt", v)
	}
	if u, err := url.Parse(v); err != nil {
		return fmt.Errorf("the input repo has the address %q, which is not a valid URI", v)
	} else if u.User != nil {
		return fmt.Errorf("the input repo address must not hold a user name or password: put them in /etc/apt/auth.conf.d")
	}
	return nil
}

// ppa is a Launchpad PPA, ppa:owner/name.
type ppa struct{ owner, name string }

// parsePPA reads ppa:owner/name, or ppa:owner for the owner's archive named ppa.
func parsePPA(v string) (ppa, bool, error) {
	rest, ok := strings.CutPrefix(v, "ppa:")
	if !ok {
		return ppa{}, false, nil
	}
	owner, name, found := strings.Cut(rest, "/")
	if !found {
		name = "ppa"
	}
	if !ppaName.MatchString(owner) || !ppaName.MatchString(name) {
		return ppa{}, true, fmt.Errorf("the input repo %q is not a PPA written ppa:owner/name in lower-case letters, digits and . + -", v)
	}
	return ppa{owner, name}, true, nil
}
