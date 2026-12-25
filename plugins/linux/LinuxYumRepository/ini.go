// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"
)

// entry is one key of a section: its first line and the indented lines that continue its value.
type entry struct {
	key, value  string // value: the lines joined with a space
	first, last int    // line indexes, last included
}

// section is one [id] of the file: from its header to the line before the next header.
type section struct {
	id         string
	start, end int // the header line, and the index after the last line
	entries    []entry
}

// has reports whether the section sets key.
func (s *section) has(key string) bool {
	return s != nil && slices.ContainsFunc(s.entries, func(e entry) bool { return e.key == key })
}

// header reads a section header line; ok is true for any line that starts with [, which ends a section.
func header(line string) (id string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "[") {
		return "", false
	}
	if i := strings.IndexByte(t, ']'); i > 0 {
		return strings.TrimSpace(t[1:i]), true
	}
	return "", true
}

// splitKey reads a key = value line. Comments, blank lines and indented lines are not key lines.
func splitKey(line string) (key, value string, ok bool) {
	if line == "" || line[0] == ' ' || line[0] == '\t' {
		return "", "", false
	}
	t := strings.TrimSpace(line)
	if t == "" || t[0] == '#' || t[0] == ';' || t[0] == '[' {
		return "", "", false
	}
	k, v, ok := strings.Cut(t, "=")
	if !ok || strings.TrimSpace(k) == "" {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

// parse finds the sections of the file and their keys.
func parse(lines []string) []section {
	var secs []section
	for i, l := range lines {
		id, ok := header(l)
		if !ok {
			continue
		}
		if n := len(secs); n > 0 {
			secs[n-1].end = i
		}
		secs = append(secs, section{id: id, start: i, end: len(lines)})
	}
	for si := range secs {
		s := &secs[si]
		var cur *entry
		for i := s.start + 1; i < s.end; i++ {
			l := lines[i]
			if k, v, ok := splitKey(l); ok {
				s.entries = append(s.entries, entry{key: k, value: v, first: i, last: i})
				cur = &s.entries[len(s.entries)-1]
				continue
			}
			t := strings.TrimSpace(l)
			if cur != nil && t != "" && t[0] != '#' && t[0] != ';' && (l[0] == ' ' || l[0] == '\t') {
				cur.value = strings.TrimSpace(cur.value + " " + t)
				cur.last = i
				continue
			}
			cur = nil
		}
	}
	return secs
}

// find is the section with id, nil when there is none; a file that holds it twice is an error.
func find(secs []section, id string) (*section, error) {
	var found *section
	for i := range secs {
		if secs[i].id == id {
			if found != nil {
				return nil, fmt.Errorf("the section [%s] is in the file twice; fix the file by hand first", id)
			}
			found = &secs[i]
		}
	}
	return found, nil
}

// same compares an old value in the file with the value the task writes, by meaning: yes and True are 1,
// and lists may be separated by commas or spread over lines.
func same(o *option, have, want string) bool {
	switch o.kind {
	case kBool:
		switch strings.ToLower(have) {
		case "1", "yes", "true", "on":
			have = "1"
		case "0", "no", "false", "off":
			have = "0"
		}
	case kURLs, kPatterns:
		have = strings.Join(strings.FieldsFunc(have, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }), " ")
	}
	return have == want
}

// addSection appends a new section with the settings, after a blank line when the file has text.
func addSection(lines []string, id string, settings []setting) []string {
	out := slices.Clone(lines)
	if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" {
		out = append(out, "")
	}
	out = append(out, "["+id+"]")
	for _, s := range settings {
		out = append(out, s.opt.key+"="+s.value)
	}
	return out
}

// editSection sets the settings in sec and returns the new lines and the keys that change. A key already
// equal keeps its line; a changed key is written on the line of its first occurrence, and later occurrences
// go; a missing key goes after the section's last key. Other keys, comments and blank lines stay.
func editSection(lines []string, sec section, settings []setting) ([]string, []string) {
	want := map[string]*setting{}
	for i := range settings {
		want[settings[i].opt.key] = &settings[i]
	}
	count := map[string]int{}
	lastValue := map[string]string{}
	for _, e := range sec.entries {
		count[e.key]++
		lastValue[e.key] = e.value // a later occurrence wins, as dnf reads it
	}
	var changed []string
	keep := map[string]bool{}
	for _, s := range settings {
		k := s.opt.key
		if count[k] == 1 && same(s.opt, lastValue[k], s.value) {
			keep[k] = true
		} else {
			changed = append(changed, k)
		}
	}
	if len(changed) == 0 {
		return lines, nil
	}

	out := slices.Clone(lines[:sec.start+1])
	insertAt := len(out) // after the header while the section has no key
	written := map[string]bool{}
	byFirst := map[int]entry{}
	for _, e := range sec.entries {
		byFirst[e.first] = e
	}
	for i := sec.start + 1; i < sec.end; i++ {
		e, isKey := byFirst[i]
		if !isKey {
			if !inEntry(sec.entries, i) {
				out = append(out, lines[i])
			}
			continue
		}
		s := want[e.key]
		switch {
		case s == nil || keep[e.key]:
			out = append(out, lines[e.first:e.last+1]...)
		case !written[e.key]:
			out = append(out, e.key+"="+s.value)
			written[e.key] = true
		}
		insertAt = len(out)
	}
	var add []string
	for _, s := range settings {
		if k := s.opt.key; count[k] == 0 {
			add = append(add, k+"="+s.value)
		}
	}
	out = slices.Insert(out, insertAt, add...)
	return append(out, lines[sec.end:]...), changed
}

// inEntry reports whether line i continues the value of an entry.
func inEntry(entries []entry, i int) bool {
	return slices.ContainsFunc(entries, func(e entry) bool { return i > e.first && i <= e.last })
}
