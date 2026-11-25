// SPDX-License-Identifier: Apache-2.0

// Package cronrunner parses pipeline schedules and fires them on the leader.
package cronrunner

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Spec is a parsed five-field cron expression, evaluated in UTC.
type Spec struct {
	minute, hour, dom, month, dow uint64 // bit n set when value n matches
	domStar, dowStar              bool   // the field starts with *
}

// Error is a cron error at a character offset in the cron text.
type Error struct {
	Pos int
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("column %d: %s", e.Pos+1, e.Msg) }

var fields = []struct {
	name     string
	min, max int
}{
	{"minute", 0, 59}, {"hour", 0, 23}, {"day of month", 1, 31}, {"month", 1, 12}, {"day of week", 0, 7},
}

// Parse reads minute, hour, day of month, month and day of week, each a comma list of *, n
// or n-m, the last two optionally followed by /step. Day of week 0 and 7 are both Sunday.
func Parse(s string) (Spec, error) {
	type field struct {
		text string
		at   int // character offset
	}
	var fs []field
	for i := 0; i < len(s); {
		if s[i] == ' ' || s[i] == '\t' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] != ' ' && s[j] != '\t' {
			j++
		}
		fs = append(fs, field{s[i:j], utf8.RuneCountInString(s[:i])})
		i = j
	}
	if len(fs) != len(fields) {
		at := utf8.RuneCountInString(s)
		if len(fs) > len(fields) {
			at = fs[len(fields)].at
		}
		return Spec{}, &Error{at, fmt.Sprintf("cron needs five fields (minute, hour, day of month, month, day of week), not %d", len(fs))}
	}
	var sp Spec
	bits := []*uint64{&sp.minute, &sp.hour, &sp.dom, &sp.month, &sp.dow}
	for i, f := range fs {
		b, err := parseField(f.text, fields[i].min, fields[i].max)
		if err != nil {
			return Spec{}, &Error{f.at, fmt.Sprintf("%s '%s': %v", fields[i].name, f.text, err)}
		}
		*bits[i] = b
	}
	if sp.dow&(1<<7) != 0 {
		sp.dow |= 1
	}
	sp.domStar, sp.dowStar = fs[2].text[0] == '*', fs[4].text[0] == '*'
	return sp, nil
}

func parseField(text string, min, max int) (uint64, error) {
	var bits uint64
	for _, item := range strings.Split(text, ",") {
		rng, step, hasStep := strings.Cut(item, "/")
		lo, hi := min, max
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			var err error
			if lo, err = number(a, min, max); err != nil {
				return 0, err
			}
			hi = lo
			if isRange {
				if hi, err = number(b, min, max); err != nil {
					return 0, err
				}
				if hi < lo {
					return 0, fmt.Errorf("range %d-%d runs backwards", lo, hi)
				}
			} else if hasStep {
				return 0, fmt.Errorf("a step needs * or a range before it, not %s", rng)
			}
		}
		n := 1
		if hasStep {
			var err error
			if n, err = strconv.Atoi(step); err != nil || n < 1 {
				return 0, fmt.Errorf("step '%s' must be a whole number of at least 1", step)
			}
			if n > max-min {
				n = max - min + 1 // a step past the field span hits only lo; cap it so v += n cannot overflow and shift 1<<v negative
			}
		}
		for v := lo; v <= hi; v += n {
			bits |= 1 << v
		}
	}
	return bits, nil
}

func number(s string, min, max int) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || strings.ContainsAny(s, "+-") {
		return 0, fmt.Errorf("'%s' is not a number", s)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%d is outside %d to %d", n, min, max)
	}
	return n, nil
}

// Matches reports whether the schedule fires in the minute of t, read in UTC. When day of
// month and day of week both start with something other than *, either one matching is
// enough, as in Vixie cron.
func (s Spec) Matches(t time.Time) bool {
	t = t.UTC()
	has := func(bits uint64, v int) bool { return bits&(1<<v) != 0 }
	if !has(s.minute, t.Minute()) || !has(s.hour, t.Hour()) || !has(s.month, int(t.Month())) {
		return false
	}
	dom, dow := has(s.dom, t.Day()), has(s.dow, int(t.Weekday()))
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}
