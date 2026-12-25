// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/yamlite"
	"minzo.dev/plugins/windows/internal/check"
)

// runner runs dsc. Run runs one command and returns its result; it records no change, run does that.
type runner interface {
	LookPath(name string) (string, error)
	Run(c cmdrun.Cmd) (cmdrun.Result, error)
}

// schemaURL is the bundled document schema dsc version 3 publishes, used when config has no $schema.
const schemaURL = "https://aka.ms/dsc/schemas/v3/bundled/config/document.json"

// maxDoc is the largest config or parameters input taken.
const maxDoc = 1 << 20

type options struct {
	doc            []byte // config as JSON, for stdin; nil when configFile is used
	configFile     string
	params         []byte // parameters as a JSON {"parameters": {...}} document; nil when not given
	paramsFile     string
	chdir          string
	executable     string
	resourcePath   []string
	systemRoot     string
	ignoreSettings bool
	traceLevel     string
	diff           bool
}

func inputs() (options, error) {
	var o options
	config := task.Input("config")
	o.configFile = task.Input("configFile")
	switch {
	case config == "" && o.configFile == "":
		return o, errors.New("the input config or the input configFile is required")
	case config != "" && o.configFile != "":
		return o, errors.New("the inputs config and configFile cannot both be given; give one")
	}
	var err error
	if config != "" {
		if o.doc, err = document(config); err != nil {
			return o, err
		}
	} else if err := check.Path("configFile", o.configFile); err != nil {
		return o, err
	}
	o.paramsFile = task.Input("parametersFile")
	if p := task.Input("parameters"); p != "" {
		if o.paramsFile != "" {
			return o, errors.New("the inputs parameters and parametersFile cannot both be given; give one")
		}
		m, err := mapping("parameters", p)
		if err != nil {
			return o, err
		}
		if o.params, err = json.Marshal(map[string]any{"parameters": m}); err != nil {
			return o, fmt.Errorf("the input parameters holds a value JSON cannot hold, such as .nan or .inf")
		}
	}
	for _, p := range []struct {
		input string
		value *string
	}{{"parametersFile", &o.paramsFile}, {"chdir", &o.chdir}, {"executable", &o.executable}, {"systemRoot", &o.systemRoot}} {
		*p.value = task.Input(p.input)
		if *p.value != "" {
			if err := check.Path(p.input, *p.value); err != nil {
				return o, err
			}
		}
	}
	for _, p := range task.List("resourcePath") {
		if err := check.Path("resourcePath", p); err != nil {
			return o, err
		}
		if strings.Contains(p, ";") {
			return o, fmt.Errorf("the input resourcePath holds %q; a folder in it cannot hold a ;", p)
		}
		o.resourcePath = append(o.resourcePath, p)
	}
	if o.ignoreSettings, _, err = task.Bool("ignoreSettingsFile"); err != nil {
		return o, err
	}
	if o.traceLevel, err = task.Choice("traceLevel", "error", "warn", "info", "debug", "trace"); err != nil {
		return o, err
	}
	if o.traceLevel == "" {
		o.traceLevel = "warn"
	}
	if o.diff, _, err = task.Bool("diff"); err != nil {
		return o, err
	}
	return o, nil
}

// mapping parses a YAML or JSON input that must be a mapping.
func mapping(input, text string) (map[string]any, error) {
	if len(text) > maxDoc {
		return nil, fmt.Errorf("the input %s is longer than %d bytes", input, maxDoc)
	}
	if strings.ContainsRune(text, 0) {
		return nil, fmt.Errorf("the input %s holds a NUL character", input)
	}
	v, err := yamlite.Parse([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("the input %s is not valid YAML or JSON: %v", input, err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the input %s must be a mapping of names to values", input)
	}
	return m, nil
}

// document checks config and returns it as JSON, with the bundled $schema added when it has none.
func document(config string) ([]byte, error) {
	m, err := mapping("config", config)
	if err != nil {
		return nil, err
	}
	if list, ok := m["resources"].([]any); !ok || len(list) == 0 {
		return nil, errors.New("the input config has no resources list; a configuration document lists its resources under resources")
	}
	if _, ok := m["$schema"]; !ok {
		m["$schema"] = schemaURL
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, errors.New("the input config holds a value JSON cannot hold, such as .nan or .inf")
	}
	return b, nil
}

// item is one entry of a dsc config result. Result is an object, or for a group or include resource a
// list of the items inside it.
type item struct {
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Result json.RawMessage `json:"result"`
}

type output struct {
	Results   []item `json:"results"`
	HadErrors bool   `json:"hadErrors"`
	Messages  []struct {
		Name    string `json:"name"`
		Type    string `json:"type"`
		Message string `json:"message"`
		Level   string `json:"level"`
	} `json:"messages"`
}

// testResult is the test result of one resource.
type testResult struct {
	DesiredState        json.RawMessage `json:"desiredState"`
	ActualState         json.RawMessage `json:"actualState"`
	InDesiredState      bool            `json:"inDesiredState"`
	DifferingProperties []string        `json:"differingProperties"`
}

type setResult struct {
	ChangedProperties []string `json:"changedProperties"`
}

// leaf is one resource result, with its name as Group/child for a resource inside a group.
type leaf struct {
	name   string
	result json.RawMessage
}

// leaves flattens the items, going into every group and include resource.
func leaves(items []item, prefix string) ([]leaf, error) {
	var out []leaf
	for _, it := range items {
		name := prefix + it.Name
		if t := bytes.TrimSpace(it.Result); len(t) > 0 && t[0] == '[' {
			var inner []item
			if err := json.Unmarshal(t, &inner); err != nil {
				return nil, fmt.Errorf("read the result of %s: %w", name, err)
			}
			sub, err := leaves(inner, name+"/")
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
			continue
		}
		out = append(out, leaf{name: name + " (" + it.Type + ")", result: it.Result})
	}
	return out, nil
}

// parse reads the JSON dsc wrote and fails when it reported errors.
func parse(stdout string) (output, error) {
	var out output
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		return out, fmt.Errorf("read the result of dsc: %w", err)
	}
	if out.HadErrors {
		var msgs []string
		for _, m := range out.Messages {
			if strings.EqualFold(m.Level, "error") {
				msgs = append(msgs, m.Name+": "+m.Message)
			}
		}
		return out, fmt.Errorf("dsc reported errors: %s", strings.Join(msgs, "; "))
	}
	return out, nil
}

// exitMeaning is what dsc's exit codes mean, from its command reference.
var exitMeaning = map[int]string{
	1: "the arguments are not valid",
	2: "a resource raised an error",
	3: "a value could not be read or written as JSON",
	4: "the input is not valid YAML or JSON",
	5: "a resource or value does not match its JSON schema",
	6: "the run was cancelled",
}

func run(r *task.Run, rn runner) error {
	o, err := inputs()
	if err != nil {
		return err
	}
	exe := o.executable
	if exe == "" {
		if exe, err = rn.LookPath("dsc.exe"); err != nil {
			return errors.New("dsc.exe is not on this agent's PATH; install DSC version 3 on the agent's machine, or give its path in the input executable")
		}
	}
	paramsFile := o.paramsFile
	if o.params != nil {
		f, err := os.CreateTemp(os.Getenv("MZ_TEMP"), "dsc3-parameters-*.json")
		if err != nil {
			return fmt.Errorf("write the parameters file: %w", err)
		}
		defer os.Remove(f.Name())
		_, err = f.Write(o.params)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("write the parameters file: %w", err)
		}
		paramsFile = f.Name()
	}
	cmd := func(op string) cmdrun.Cmd {
		argv := []string{exe}
		if o.ignoreSettings {
			argv = append(argv, "--ignore-settings-file=true")
		}
		argv = append(argv, "--trace-level", o.traceLevel, "--trace-format", "plaintext", "--progress-format", "none", "config")
		if paramsFile != "" {
			argv = append(argv, "--parameters-file", paramsFile)
		}
		if o.systemRoot != "" {
			argv = append(argv, "--system-root", o.systemRoot)
		}
		c := cmdrun.Cmd{Dir: o.chdir}
		if o.doc != nil {
			argv = append(argv, op, "--file", "-")
			c.Stdin = string(o.doc)
			if o.chdir != "" {
				c.Env = append(c.Env, "DSC_CONFIG_ROOT="+o.chdir)
			}
		} else {
			argv = append(argv, op, "--file", o.configFile)
		}
		if len(o.resourcePath) > 0 {
			c.Env = append(c.Env, "DSC_RESOURCE_PATH="+strings.Join(o.resourcePath, ";"))
		}
		c.Argv = append(argv, "--output-format", "json")
		return c
	}
	invoke := func(op string) (output, string, error) {
		res, err := rn.Run(cmd(op))
		if res.RC > 0 {
			msg := lastLine(res.Stderr)
			if msg != "" {
				msg = ": " + msg
			}
			return output{}, "", fmt.Errorf("dsc config %s exited with code %d (%s)%s", op, res.RC, cmp.Or(exitMeaning[res.RC], "an unknown error"), msg)
		}
		if err != nil {
			return output{}, "", fmt.Errorf("dsc config %s: %w", op, err)
		}
		out, err := parse(res.Stdout)
		return out, res.Stdout, err
	}

	task.Log("Testing the configuration with dsc config test (this only reads)")
	tested, raw, err := invoke("test")
	if err != nil {
		return err
	}
	all, err := leaves(tested.Results, "")
	if err != nil {
		return err
	}
	var differ []string
	for _, l := range all {
		var t testResult
		if err := json.Unmarshal(l.result, &t); err != nil {
			return fmt.Errorf("read the test result of %s: %w", l.name, err)
		}
		if t.InDesiredState {
			task.Log("In the desired state: %s", l.name)
			continue
		}
		differ = append(differ, l.name)
		task.Log("Not in the desired state: %s, differing: %s", l.name, cmp.Or(strings.Join(t.DifferingProperties, ", "), "(not given)"))
		if o.diff {
			textdiff.Log(l.name, pick(t.ActualState, t.DifferingProperties), pick(t.DesiredState, t.DifferingProperties))
		}
	}
	reboot := false
	if len(differ) > 0 {
		err = r.Change(fmt.Sprintf("set the configuration (%d of %d resources differ)", len(differ), len(all)), func() error {
			set, setRaw, err := invoke("set")
			if setRaw != "" {
				raw = setRaw
			}
			if err != nil {
				return err
			}
			changed, err := leaves(set.Results, "")
			if err != nil {
				return err
			}
			for _, l := range changed {
				var s setResult
				if json.Unmarshal(l.result, &s) == nil && len(s.ChangedProperties) > 0 {
					task.Log("Changed %s: %s", l.name, strings.Join(s.ChangedProperties, ", "))
				}
			}
			reboot = restarts(setRaw)
			return nil
		})
	}
	task.SetOutput("rebootRequired", strconv.FormatBool(reboot))
	if raw != "" {
		if werr := infoout.Write("dsc3", json.RawMessage(raw), nil); werr != nil {
			task.Warning("the dsc result was not written: " + werr.Error())
		}
	}
	return err
}

// restarts logs each restart dsc says a resource needs, and reports whether one is of the machine.
// They are under the Microsoft.DSC metadata (or executionInformation in newer releases), of the whole
// run and of each resource.
func restarts(raw string) bool {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return false
	}
	seen := map[string]bool{}
	system := false
	var walk func(v any, meta bool)
	walk = func(v any, meta bool) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				if meta && (k == "restartRequired" || k == "restartRequirements") {
					list, _ := x.([]any)
					for _, e := range list {
						m, _ := e.(map[string]any)
						for kind, what := range m {
							b, _ := json.Marshal(what)
							if s := kind + " " + string(b); !seen[s] {
								seen[s] = true
								task.Warning("dsc says a restart is needed: " + s + "; the task never restarts anything")
							}
							system = system || kind == "system"
						}
					}
					continue
				}
				walk(x, k == "Microsoft.DSC" || k == "executionInformation")
			}
		case []any:
			for _, x := range v {
				walk(x, false)
			}
		}
	}
	walk(v, false)
	return system
}

// pick returns the given properties of a state as indented JSON, or the whole state when names is empty.
func pick(state json.RawMessage, names []string) []byte {
	var m map[string]any
	if json.Unmarshal(state, &m) != nil {
		return append(bytes.TrimSpace(state), '\n')
	}
	if len(names) > 0 {
		for k := range m {
			if !slices.Contains(names, k) {
				delete(m, k)
			}
		}
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return append(b, '\n')
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
