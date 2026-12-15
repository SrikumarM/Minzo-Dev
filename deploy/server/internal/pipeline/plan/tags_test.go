// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"slices"
	"strings"
	"testing"
)

// TestTagRules covers ADR 0068: which targets each form of tags selects.
func TestTagRules(t *testing.T) {
	targets := []struct {
		name string
		tags []string
	}{{"web-01", []string{"iis", "Web"}}, {"web-02", []string{"iis"}}, {"api-01", []string{"docker", "web"}}, {"db-01", []string{"docker"}}, {"app-01", nil}}
	for tags, want := range map[string]string{
		"":                 "web-01 web-02 api-01 db-01 app-01",
		"iis":              "web-01 web-02",
		" IIS , web, ":     "web-01",
		"!iis":             "api-01 db-01 app-01",
		"! IIS":            "api-01 db-01 app-01",
		"iis,!web":         "web-02",
		"!iis,web":         "api-01",
		"!iis,!web":        "db-01 app-01",
		"none":             "app-01",
		"None":             "app-01",
		"!none":            "web-01 web-02 api-01 db-01",
		"!none,!iis":       "api-01 db-01",
		"!NONE,!iis,!web":  "db-01",
		"none,iis":         "",
		"iis,!iis":         "",
		"none,!none":       "",
		"!iis,none":        "app-01",
		"docker,!iis,!web": "db-01",
	} {
		rules, err := ParseTags(tags)
		if err != nil {
			t.Errorf("%q: %v", tags, err)
			continue
		}
		var got []string
		for _, x := range targets {
			if !slices.ContainsFunc(rules, func(r TagRule) bool { return !r.Match(x.tags) }) {
				got = append(got, x.name)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("tags %q select %q, want %q", tags, s, want)
		}
	}
	for tags, want := range map[string]string{",": "names no tag", "  ": "names no tag", "!": "needs one tag", "web,!": "needs one tag",
		"!!iis": "needs one tag", "!$(skip)": "not expanded", "$(tags)": "not expanded"} {
		if rules, err := ParseTags(tags); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q gave %v, %v, want an error with %q", tags, rules, err, want)
		}
	}
	for tag, ok := range map[string]bool{"iis": true, "web-01": true, "nonessential": true, "none": false, "NONE": false, "!iis": false, "a,b": false, "$(x)": false} {
		if err := CheckTag(tag); (err == nil) != ok {
			t.Errorf("CheckTag(%q) = %v", tag, err)
		}
	}
}
