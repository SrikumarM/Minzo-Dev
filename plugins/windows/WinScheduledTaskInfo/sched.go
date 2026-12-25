// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// folder is what the Task Scheduler gives for one folder: whether it exists, its task names (hidden ones
// too) and, when a name was asked for and that task exists, the task's parts with the COM property names.
type folder struct {
	Exists    bool           `json:"folderExists"`
	TaskNames []string       `json:"taskNames"`
	Task      map[string]any `json:"task"`
}

// system is the machine's Task Scheduler. Read takes the folder as \ or \Minzo, without a trailing
// backslash, and name "" for the folder only.
type system interface {
	Read(folder, name string) (folder, error)
}

// Task Scheduler codes (taskschd.h); trigger and run level names are the ones WinScheduledTask takes.
var (
	taskStates   = map[int]string{0: "unknown", 1: "disabled", 2: "queued", 3: "ready", 4: "running"}
	logonTypes   = map[int]string{0: "none", 1: "password", 2: "s4u", 3: "interactive_token", 4: "group", 5: "service_account", 6: "interactive_token_or_password"}
	runLevels    = map[int]string{0: "limited", 1: "highest"}
	actionTypes  = map[int]string{0: "exec", 5: "com_handler", 6: "send_email", 7: "show_message"}
	triggerTypes = map[int]string{0: "event", 1: "once", 2: "daily", 3: "weekly", 4: "monthly", 5: "monthly_dow", 6: "idle",
		7: "registration", 8: "startup", 9: "logon", 11: "session_state_change", 12: "custom"}
)

// checkName fails when seg, a task name or a folder name of input, is a name Task Scheduler would refuse
// or that starts with a dash; v is the whole value, for the message (as WinScheduledTask checks it).
func checkName(input, seg, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	device := slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base) ||
		len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9'
	if seg == "" || strings.ContainsAny(seg, `\/:*?"<>|`) || strings.HasPrefix(seg, "-") || strings.TrimRight(seg, ". ") != seg ||
		strings.TrimLeft(seg, " ") != seg || len(seg) > 200 || device {
		return fmt.Errorf(`the input %s is %q; a name cannot be empty, hold \ / : * ? " < > |, start with a dash or a space, end with a dot or a space, be a device name such as CON, or be longer than 200 characters`, input, v)
	}
	return nil
}

// readInputs returns the folder as Read takes it and the task name, "" when none is given.
func readInputs() (path, name string, err error) {
	if path = task.Input("path"); path == "" {
		path = `\`
	}
	if !strings.HasPrefix(path, `\`) {
		return "", "", fmt.Errorf(`the input path is %q; it must start with a backslash, such as \ or \Minzo\`, path)
	}
	if path != `\` {
		path = strings.TrimSuffix(path, `\`)
		for _, seg := range strings.Split(path[1:], `\`) {
			if err := checkName("path", seg, task.Input("path")); err != nil {
				return "", "", err
			}
		}
	}
	if name = task.Input("name"); name != "" {
		if err := checkName("name", name, name); err != nil {
			return "", "", err
		}
	}
	return path, name, nil
}

func run(s system) error {
	path, name, err := readInputs()
	if err != nil {
		return err
	}
	f, err := s.Read(path, name)
	if err != nil {
		return fmt.Errorf(`read the Task Scheduler folder %s: %w`, path, err)
	}
	if f.TaskNames == nil {
		f.TaskNames = []string{}
	}
	slices.SortFunc(f.TaskNames, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	count := strconv.Itoa(len(f.TaskNames))
	result := map[string]any{"folderExists": f.Exists, "folderTaskCount": len(f.TaskNames), "folderTaskNames": f.TaskNames}
	scalars := map[string]string{"folderExists": strconv.FormatBool(f.Exists), "folderTaskCount": count}
	if !f.Exists {
		task.Log("The folder %s does not exist", path)
	} else {
		task.Log("The folder %s holds %s tasks", path, count)
	}
	if name != "" {
		exists := f.Task != nil
		result["taskExists"], scalars["taskExists"] = exists, strconv.FormatBool(exists)
		if exists {
			for k, v := range describe(f.Task) {
				result[k] = v
			}
			task.Log("The task %s exists", name)
		} else {
			task.Log("The task %s does not exist", name)
		}
	}
	return infoout.Write("WinScheduledTaskInfo", result, scalars)
}

// describe turns the task's parts into the result: keys in camelCase and the codes named. Its parts are
// actions, triggers, principal, registrationInfo, settings and state.
func describe(t map[string]any) map[string]any {
	out, _ := camel(t).(map[string]any)
	if st, ok := out["state"].(map[string]any); ok {
		st["status"] = named(taskStates, st["state"])
		delete(st, "state")
	}
	if p, ok := out["principal"].(map[string]any); ok {
		p["logonType"], p["runLevel"] = named(logonTypes, p["logonType"]), named(runLevels, p["runLevel"])
	}
	for key, names := range map[string]map[int]string{"actions": actionTypes, "triggers": triggerTypes} {
		list, _ := out[key].([]any)
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				m["type"] = named(names, m["type"])
			}
		}
		if list == nil {
			out[key] = []any{}
		}
	}
	return out
}

// named names the code v, a JSON number, from m; a code the task does not know stays a number.
func named(m map[int]string, v any) any {
	if f, ok := v.(float64); ok {
		if n, ok := m[int(f)]; ok {
			return n
		}
	}
	return v
}

// camel copies v with every object key starting in lower case, as COM's DisallowStartIfOnBatteries
// becomes disallowStartIfOnBatteries and URI becomes uri.
func camel(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[lowerFirst(k)] = camel(e)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = camel(e)
		}
		return l
	}
	return v
}

// lowerFirst lowers the leading capitals of k, all but the last when a lower-case letter follows them.
func lowerFirst(k string) string {
	r := []rune(k)
	i := 0
	for i < len(r) && unicode.IsUpper(r[i]) {
		i++
	}
	if i > 1 && i < len(r) {
		i-- // URIPath becomes uriPath
	}
	for j := range i {
		r[j] = unicode.ToLower(r[j])
	}
	return string(r)
}
