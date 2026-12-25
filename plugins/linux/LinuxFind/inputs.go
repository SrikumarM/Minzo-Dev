// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/task"
)

// opts are the inputs, checked and compiled before any folder is read.
type opts struct {
	paths              []string
	patterns, excludes []matcher // empty patterns match every name
	contains           *regexp.Regexp
	wholeFile          bool
	fileType           string // file, directory, link or any
	age                *bound // seconds
	ageStamp           string // mtime, atime or ctime
	size               *bound // bytes
	recurse            bool
	depth              int // 0: no limit
	hidden, follow     bool
	algo               string // "" when getChecksum is false
	mode               int    // -1: any mode
	exactMode          bool
	encoding           string
	limit              int // 0: no limit
}

type matcher func(name string) bool

// bound is "at least n" or, when max is true, "at most n".
type bound struct {
	n   float64
	max bool
}

func (b *bound) ok(v float64) bool { return b == nil || b.max && v <= b.n || !b.max && v >= b.n }

func readInputs() (opts, error) {
	o := opts{mode: -1}
	var err error
	for _, p := range lines("paths") {
		if strings.ContainsFunc(p, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
			return o, fmt.Errorf("the input paths has %q, which must be one line without control characters", p)
		}
		if !filepath.IsAbs(p) || slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") {
			return o, fmt.Errorf("the input paths has %q, which must be an absolute path without .. parts", p)
		}
		o.paths = append(o.paths, p)
	}
	if len(o.paths) == 0 {
		return o, fmt.Errorf("the input paths is required")
	}
	useRegex, _, err := task.Bool("useRegex")
	if err != nil {
		return o, err
	}
	if o.patterns, err = matchers("patterns", useRegex); err != nil {
		return o, err
	}
	if o.excludes, err = matchers("excludes", useRegex); err != nil {
		return o, err
	}
	if c := task.Input("contains"); c != "" {
		if o.contains, err = regexp.Compile(c); err != nil {
			return o, fmt.Errorf("the input contains is not a valid regular expression: %v", err)
		}
	}
	if o.wholeFile, _, err = task.Bool("readWholeFile"); err != nil {
		return o, err
	}
	if o.fileType, err = task.Choice("fileType", "file", "directory", "link", "any"); err != nil {
		return o, err
	}
	if o.fileType == "" {
		o.fileType = "file"
	}
	if o.age, err = parseBound("age", map[string]float64{"": 1, "s": 1, "m": 60, "h": 3600, "d": 86400, "w": 604800}); err != nil {
		return o, err
	}
	if o.ageStamp, err = task.Choice("ageStamp", "mtime", "atime", "ctime"); err != nil {
		return o, err
	}
	if o.ageStamp == "" {
		o.ageStamp = "mtime"
	}
	if o.size, err = parseBound("size", map[string]float64{"": 1, "b": 1, "k": 1 << 10, "m": 1 << 20, "g": 1 << 30, "t": 1 << 40}); err != nil {
		return o, err
	}
	if o.recurse, _, err = task.Bool("recurse"); err != nil {
		return o, err
	}
	if o.depth, err = task.Int("depth", 0); err != nil {
		return o, err
	}
	if task.Input("depth") != "" && o.depth < 1 {
		return o, fmt.Errorf("the input depth is %d; it must be 1 or more", o.depth)
	}
	if o.hidden, _, err = task.Bool("hidden"); err != nil {
		return o, err
	}
	if o.follow, _, err = task.Bool("follow"); err != nil {
		return o, err
	}
	sum, _, err := task.Bool("getChecksum")
	if err != nil {
		return o, err
	}
	algo, err := task.Choice("checksumAlgorithm", checksum.Algos...)
	if err != nil {
		return o, err
	}
	if sum {
		o.algo = algo
		if o.algo == "" {
			o.algo = "sha1"
		}
	}
	if m := task.Input("mode"); m != "" {
		n, err := strconv.ParseUint(m, 8, 32)
		if err != nil || n > 0o7777 {
			return o, fmt.Errorf("the input mode %q must be an octal mode from 0 to 7777, such as 0644", m)
		}
		o.mode = int(n)
	}
	exact, set, err := task.Bool("exactMode")
	if err != nil {
		return o, err
	}
	o.exactMode = exact || !set
	if o.encoding, err = task.Choice("encoding", "utf-8", "latin-1", "utf-16le", "utf-16be"); err != nil {
		return o, err
	}
	if o.encoding == "" {
		o.encoding = "utf-8"
	}
	if o.limit, err = task.Int("limit", 0); err != nil {
		return o, err
	}
	if o.limit < 0 {
		return o, fmt.Errorf("the input limit is %d; it must be 0 (no limit) or more", o.limit)
	}
	return o, nil
}

// lines splits a multiLine input on line breaks only, so a comma inside a pattern such as a{1,3} stays.
func lines(name string) []string {
	var out []string
	for _, s := range strings.Split(task.Input(name), "\n") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func matchers(name string, useRegex bool) ([]matcher, error) {
	var ms []matcher
	for _, p := range lines(name) {
		if useRegex {
			re, err := regexp.Compile(`^(?:` + p + `)$`)
			if err != nil {
				return nil, fmt.Errorf("the input %s has %q, which is not a valid regular expression: %v", name, p, err)
			}
			ms = append(ms, re.MatchString)
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("the input %s has %q, which is not a valid wildcard pattern", name, p)
		}
		ms = append(ms, func(n string) bool { ok, _ := path.Match(p, n); return ok })
	}
	return ms, nil
}

// parseBound reads "[-]<number>[unit]"; units maps each allowed unit, "" included, to its size.
func parseBound(name string, units map[string]float64) (*bound, error) {
	v := strings.ToLower(task.Input(name))
	if v == "" {
		return nil, nil
	}
	num, max := strings.CutPrefix(v, "-")
	digits := strings.TrimRight(num, "abcdefghijklmnopqrstuvwxyz")
	unit, ok := units[num[len(digits):]]
	n, err := strconv.ParseUint(digits, 10, 63)
	if !ok || err != nil {
		var us []string
		for u := range units {
			if u != "" {
				us = append(us, u)
			}
		}
		slices.Sort(us)
		return nil, fmt.Errorf("the input %s is %q, not a whole number with an optional - before it and one of the units %s after it", name, v, strings.Join(us, ", "))
	}
	b := &bound{n: float64(n) * unit, max: max}
	if math.IsInf(b.n, 0) {
		return nil, fmt.Errorf("the input %s is %q, which is too large", name, v)
	}
	return b, nil
}
