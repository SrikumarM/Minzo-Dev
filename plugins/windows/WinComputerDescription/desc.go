// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// field is one of the three texts this task sets: its input name and what the log calls it.
type field struct{ input, what string }

var fields = []field{
	{"description", "the computer description"},
	{"organization", "the registered organization"},
	{"owner", "the registered owner"},
}

// machine reads and writes the three texts by input name; Set is the only call that changes anything.
type machine interface {
	Get(input string) (string, error)
	Set(input, value string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

type opener func() (machine, error)

// maxText is the longest text taken; the description is kept by the Server service, which allows 256.
const maxText = 256

func run(r *task.Run, open opener) error {
	want := map[string]string{}
	for _, f := range fields {
		v := task.Input(f.input)
		if err := check.Line(f.input, v); err != nil {
			return err
		}
		if n := utf8.RuneCountInString(v); n > maxText {
			return fmt.Errorf("the input %s has %d characters; at most %d are allowed", f.input, n, maxText)
		}
		if v != "" {
			want[f.input] = v
		}
	}
	if len(want) == 0 {
		return fmt.Errorf("give at least one of the inputs description, organization and owner")
	}
	m, err := open()
	if err != nil {
		return err
	}
	for _, f := range fields {
		v, ok := want[f.input]
		if !ok {
			continue
		}
		cur, err := m.Get(f.input)
		if err != nil {
			return err
		}
		if cur == v {
			task.Log("%s is already %q", f.what, v)
			continue
		}
		if err := ready.Change(r, fmt.Sprintf("set %s from %q to %q", f.what, cur, v), m.Ready, func() error { return m.Set(f.input, v) }); err != nil {
			return err
		}
	}
	return nil
}
