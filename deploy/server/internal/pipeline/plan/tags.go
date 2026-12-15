// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// noTags is the rule for a target that carries no tag at all.
const noTags = "none"

// TagRule is one item of Environment.Tags: a tag the target must carry or, with Not, must not.
type TagRule struct {
	Tag string
	Not bool
}

// ParseTags reads the rules of Environment.Tags (ADR 0068): items split on commas, each a tag,
// none, or either after a '!'. A target must match all of them; an empty s has no rules. Other text
// without a rule, and a '!' that could name no real tag, are errors: either would reach machines
// the author meant to leave out.
func ParseTags(s string) ([]TagRule, error) {
	if s == "" {
		return nil, nil
	}
	if strings.Contains(s, "$(") {
		return nil, fmt.Errorf("tags '%s' uses $( ), which is not expanded here; use ${{ }}", s)
	}
	var rules []TagRule
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		tag, not := strings.CutPrefix(item, "!")
		if tag = strings.TrimSpace(tag); tag == "" || tag[0] == '!' {
			return nil, fmt.Errorf("tags '%s': '!' needs one tag after it, such as '!iis'", s)
		}
		rules = append(rules, TagRule{tag, not})
	}
	if len(rules) == 0 {
		return nil, errors.New("tags names no tag; leave tags out to target every resource")
	}
	return rules, nil
}

// Match reports whether a target with tags meets r, ignoring case.
func (r TagRule) Match(tags []string) bool {
	has := slices.ContainsFunc(tags, func(t string) bool { return strings.EqualFold(t, r.Tag) })
	if r.NoTags() {
		has = len(tags) == 0
	}
	return has != r.Not
}

// NoTags reports whether r is none or !none, which name no tag.
func (r TagRule) NoTags() bool { return strings.EqualFold(r.Tag, noTags) }

// CheckTag refuses a tag for an agent that ParseTags could never select.
func CheckTag(tag string) error {
	if strings.EqualFold(tag, noTags) || strings.HasPrefix(tag, "!") || strings.Contains(tag, ",") || strings.Contains(tag, "$(") {
		return fmt.Errorf("'%s' cannot be a tag: 'none' is reserved, and a tag cannot start with '!' or contain ',' or '$('", tag)
	}
	return nil
}
