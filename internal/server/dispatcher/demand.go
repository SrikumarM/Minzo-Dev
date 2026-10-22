// SPDX-License-Identifier: Apache-2.0

// Package dispatcher hands queued dispatches to agents: it matches a job's demands against an
// agent's capabilities, claims one dispatch with SKIP LOCKED, and wakes held polls when work is
// queued (ADR 0013).
package dispatcher

import (
	"fmt"
	"strings"
	"unicode"
)

// Demand is one requirement a job puts on an agent: the capability Name exists, or, with
// Equals, it also equals Value.
type Demand struct {
	Name   string
	Equals bool
	Value  string
}

// ParseDemand parses `name` or `name -equals value`. The operator ignores case and the value is
// the rest of the text, trimmed.
func ParseDemand(s string) (Demand, error) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		if s == "" || strings.HasPrefix(s, "-") {
			return Demand{}, fmt.Errorf("demand %q: want name or name -equals value", s)
		}
		return Demand{Name: s}, nil
	}
	name, rest := s[:i], strings.TrimSpace(s[i:])
	j := strings.IndexFunc(rest, unicode.IsSpace)
	if j < 0 || !strings.EqualFold(rest[:j], "-equals") || strings.HasPrefix(name, "-") {
		return Demand{}, fmt.Errorf("demand %q: want name or name -equals value", s)
	}
	return Demand{Name: name, Equals: true, Value: strings.TrimSpace(rest[j:])}, nil
}

// Met reports whether caps, keyed by lowercase name as Effective returns them, satisfy d.
// Values compare ignoring case.
func (d Demand) Met(caps map[string]string) bool {
	v, ok := caps[strings.ToLower(d.Name)]
	return ok && (!d.Equals || strings.EqualFold(v, d.Value))
}

// Effective merges an agent's system and user capabilities by lowercase name; a user capability
// replaces a system one of the same name.
func Effective(system, user map[string]string) map[string]string {
	out := make(map[string]string, len(system)+len(user))
	for k, v := range system {
		out[strings.ToLower(k)] = v
	}
	for k, v := range user {
		out[strings.ToLower(k)] = v
	}
	return out
}

// Matches reports whether caps meet every demand. An unparseable demand never matches.
func Matches(demands []string, caps map[string]string) (bool, error) {
	for _, s := range demands {
		d, err := ParseDemand(s)
		if err != nil {
			return false, err
		}
		if !d.Met(caps) {
			return false, nil
		}
	}
	return true, nil
}
