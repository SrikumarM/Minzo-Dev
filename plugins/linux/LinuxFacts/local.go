// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// local reads each *.fact file of factPath into local.<name without .fact>. A file that cannot be
// read or parsed gives an error text as its value and a warning, as the other files still count.
func local(h host, in inputs, f map[string]any) {
	facts := map[string]any{}
	f["local"] = facts
	dir := h.root + in.factDir
	entries, _ := os.ReadDir(dir) // a missing folder gives no local facts
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".fact")
		if !ok {
			continue
		}
		p := filepath.Join(dir, e.Name())
		v, err := localFact(h, in, p)
		if err != nil {
			task.Warning(fmt.Sprintf("The local fact file %s: %v", p, err))
			v = "error loading fact - " + err.Error()
		}
		facts[name] = v
	}
}

func localFact(h host, in inputs, p string) (any, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	var b []byte
	if fi.Mode()&0o111 != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), in.timeout)
		defer cancel()
		if b, err = h.exec(ctx, p); err != nil {
			return nil, fmt.Errorf("run: %w", err)
		}
	} else if b, err = os.ReadFile(p); err != nil {
		return nil, err
	}
	var v any
	if json.Unmarshal(b, &v) == nil {
		return v, nil
	}
	return parseINI(string(b))
}

// parseINI reads [section] headers and key = value or key: value lines; keys are lower case.
func parseINI(s string) (map[string]any, error) {
	out := map[string]any{}
	var sec map[string]any
	for i, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && strings.HasSuffix(line, "]"):
			name := strings.TrimSpace(line[1 : len(line)-1])
			if sec, _ = out[name].(map[string]any); sec == nil {
				sec = map[string]any{}
				out[name] = sec
			}
		case sec == nil:
			return nil, fmt.Errorf("neither JSON nor INI: line %d is outside a [section]", i+1)
		default:
			k, v, ok := strings.Cut(line, "=")
			if c := strings.IndexByte(line, ':'); c >= 0 && (!ok || c < len(k)) {
				k, v, ok = line[:c], line[c+1:], true
			}
			if !ok {
				return nil, fmt.Errorf("neither JSON nor INI: line %d has no = or :", i+1)
			}
			sec[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("neither JSON nor INI")
	}
	return out, nil
}
