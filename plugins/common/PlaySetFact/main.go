// SPDX-License-Identifier: Apache-2.0

// PlaySetFact sets variables from name and value pairs: for later steps of the job as $(name), and as
// output variables of the step. Setting a variable changes nothing on the machine, so changed stays false.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(run) }

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)

// maxLine is the agent's limit for one logging command line (docs/logging-commands.md#rules).
const maxLine = 32 * 1024

type fact struct{ name, value string }

func run(r *task.Run) error {
	in, err := task.Required("keyValue")
	if err != nil {
		return err
	}
	secret, _, err := task.Bool("secret")
	if err != nil {
		return err
	}
	var facts []fact
	if strings.HasPrefix(in, "{") {
		facts, err = parseJSON(in)
	} else {
		facts, err = parseLines(in)
	}
	if err != nil {
		return err
	}
	if err := check(facts); err != nil {
		return err
	}
	props := ""
	if secret {
		props = ";isSecret=true"
		for _, f := range facts {
			if f.value != "" {
				fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(f.value))
			}
		}
	}
	for _, f := range facts {
		if secret {
			task.Log("Set %s (secret)", f.name)
		} else {
			task.Log("Set %s: %s", f.name, f.value)
		}
		fmt.Fprintf(task.Out, "##mz[task.setvariable variable=%s%s]%s\n", f.name, props, task.Escape(f.value))
		fmt.Fprintf(task.Out, "##mz[task.setvariable variable=%s;isOutput=true%s]%s\n", f.name, props, task.Escape(f.value))
	}
	return nil
}

// parseLines reads "name: value" lines; blank lines are skipped.
func parseLines(in string) ([]fact, error) {
	var facts []fact
	for i, line := range strings.Split(in, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("the input keyValue line %d is not name: value", i+1)
		}
		facts = append(facts, fact{strings.TrimSpace(n), strings.TrimSpace(v)})
	}
	return facts, nil
}

// parseJSON reads one JSON object, in order, so a name given twice is found.
func parseJSON(in string) ([]fact, error) {
	bad := errors.New("the input keyValue starts with { but is not one JSON object")
	dec := json.NewDecoder(strings.NewReader(in))
	if _, err := dec.Token(); err != nil {
		return nil, bad
	}
	var facts []fact
	for dec.More() {
		t, err := dec.Token()
		n, ok := t.(string)
		if err != nil || !ok {
			return nil, bad
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, bad
		}
		facts = append(facts, fact{n, jsonText(raw)})
	}
	if _, err := dec.Token(); err != nil { // the closing }
		return nil, bad
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, bad
	}
	return facts, nil
}

// jsonText is a JSON string's text, empty for null, and any other value as compact JSON.
func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if string(raw) == "null" {
		return ""
	}
	var b bytes.Buffer
	_ = json.Compact(&b, raw) // raw came from the decoder, so it is valid
	return b.String()
}

// check validates every name and value before any variable is set.
func check(facts []fact) error {
	if len(facts) == 0 {
		return errors.New("the input keyValue holds no variable")
	}
	seen := map[string]bool{}
	for _, f := range facts {
		k := strings.ToLower(f.name)
		switch {
		case !name.MatchString(f.name):
			return fmt.Errorf("the input keyValue has the name %q: a name is a letter or _ then letters, digits and _, at most 100 characters", f.name)
		case k == "changed":
			return errors.New("the input keyValue cannot set changed: the task sets that output itself")
		case seen[k]:
			return fmt.Errorf("the input keyValue sets %s twice", f.name)
		case !utf8.ValidString(f.value) || strings.ContainsRune(f.value, 0):
			return fmt.Errorf("the input keyValue has a value for %s that is not text", f.name)
		case len(task.Escape(f.value)) > maxLine-200:
			return fmt.Errorf("the input keyValue has a value for %s over 32 KiB; pass a larger value through a file", f.name)
		}
		seen[k] = true
	}
	return nil
}
