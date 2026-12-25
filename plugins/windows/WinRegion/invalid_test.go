// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func invalidCases() []checktest.Case {
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "give at least one of the inputs location"},
		{"all empty", map[string]string{"location": "", "format": "", "unicodeLanguage": ""}, "give at least one"},
		{"whitespace", map[string]string{"location": " ", "format": "\t", "unicodeLanguage": "\n"}, "give at least one"},
		{"copySettings false only", map[string]string{"copySettings": "false"}, "give at least one"},
		{"location abc", map[string]string{"location": "abc"}, "the input location"},
		{"location -1", map[string]string{"location": "-1"}, "the input location"},
		{"location 0", map[string]string{"location": "0"}, "the input location"},
		{"location huge", map[string]string{"location": "99999999999999999999"}, "the input location"},
		{"location float", map[string]string{"location": "24.4"}, "the input location"},
		{"location injection", map[string]string{"location": "244;echo INJECTED"}, "the input location"},
		{"copySettings yes", map[string]string{"format": "en-GB", "copySettings": "yes"}, "the input copySettings"},
		{"copySettings 1", map[string]string{"copySettings": "1"}, "the input copySettings"},
		{"format one letter", map[string]string{"format": "e"}, "the input format"},
		{"format digits", map[string]string{"format": "12-34"}, "the input format"},
		{"format space", map[string]string{"format": "en GB"}, "the input format"},
		{"format newline", map[string]string{"format": "en-GB\nx"}, "the input format"},
		{"format trailing dash", map[string]string{"format": "en-"}, "the input format"},
		{"format leading dash", map[string]string{"format": "-en"}, "the input format"},
		{"format too long", map[string]string{"format": "en" + strings.Repeat("-abcd", 20)}, "the input format"},
		{"format path", map[string]string{"format": `..\en-GB`}, "the input format"},
		{"format root", map[string]string{"format": `C:\`}, "the input format"},
		{"unicodeLanguage bad", map[string]string{"unicodeLanguage": "en_GB_"}, "the input unicodeLanguage"},
		{"unicodeLanguage quote", map[string]string{"unicodeLanguage": `en-GB"`}, "the input unicodeLanguage"},
		{"good with bad", map[string]string{"location": "242", "unicodeLanguage": "x"}, "the input unicodeLanguage"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "en-GB;x", "en-GB|x", "en-GB`") {
		cases = append(cases, checktest.Case{Name: "format " + p, Inputs: map[string]string{"format": p}, Want: "the input format"},
			checktest.Case{Name: "unicodeLanguage " + p, Inputs: map[string]string{"unicodeLanguage": p}, Want: "the input unicodeLanguage"})
	}
	return cases
}

// TestInvalidInputs: a bad input fails before the machine is opened, so the fake records no call at all.
func TestInvalidInputs(t *testing.T) {
	checktest.Run(t, invalidCases(), func(r *task.Run) ([]string, error) {
		f := newFake()
		opened := false
		err := run(r, func() (machine, error) { opened = true; return f, nil })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

func TestValidLocaleShapes(t *testing.T) {
	for _, v := range []string{"en", "en-GB", "zh-Hans-CN", "de-DE_phoneb", "sr-Latn-RS", "haw-US", "es-419"} {
		if !localeRe.MatchString(v) {
			t.Errorf("%q refused", v)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, c := range invalidCases() {
		f.Add(c.Inputs["location"], c.Inputs["format"], c.Inputs["unicodeLanguage"], c.Inputs["copySettings"], false)
	}
	f.Add("242", "en-GB", "ja-JP", "true", false)
	f.Add("12", "", "", "", true)
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, location, format, system, cp string, checkOnly bool) {
		for _, s := range []string{location, format, system, cp} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		setInputs(t, map[string]string{"location": location, "format": format, "unicodeLanguage": system, "copySettings": cp})
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, c := range fk.calls {
			if strings.ContainsAny(c, ";|`'\"$&\\\n") {
				t.Fatalf("passed %q on", c)
			}
		}
	})
}
