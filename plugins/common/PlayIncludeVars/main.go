// SPDX-License-Identifier: Apache-2.0

// PlayIncludeVars reads a YAML or JSON file, or a folder of them, and sets each top-level key as a
// job variable and a step output. It changes nothing on the machine, so changed is always false.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
)

func main() { task.Main(run) }

// The agent's limits (deploy/client/internal/protocol): a logging command line longer than
// lineMax is not applied, and a job whose outputs together pass outputsMax loses all of them.
const (
	lineMax    = 32 << 10
	outputsMax = 64 << 10
	maxDepth   = 1000
)

var (
	keyName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	extName    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	predefined = []string{"agent.", "build.", "system.", "pipeline.", "environment.", "strategy.", "resources."}
	// ownOutputs are this task's outputs, which a key may not replace.
	ownOutputs = []string{"changed", "includedVarFiles"}
)

type config struct {
	file, dir     string
	depth         int
	match         *regexp.Regexp
	ignore        []*regexp.Regexp
	exts          []string
	ignoreUnknown bool
	name          string
	merge         bool
}

func run(r *task.Run) error {
	c, err := readConfig()
	if err != nil {
		return err
	}
	files, err := c.files()
	if err != nil {
		return err
	}
	vars := map[string]any{}
	for _, f := range files {
		v, err := load(f)
		if err != nil {
			return err
		}
		task.Log("Read %s: %d keys", f, len(v))
		vars = combine(vars, v, c.merge)
	}
	if c.name != "" {
		vars = map[string]any{c.name: vars}
	}
	values, err := c.values(vars)
	if err != nil {
		return err
	}
	if files == nil {
		files = []string{}
	}
	list, err := text(files)
	if err != nil {
		return err
	}
	emit(values, list)
	return nil
}

func readConfig() (config, error) {
	var c config
	var err error
	c.file, c.dir = task.Input("file"), task.Input("dir")
	for _, in := range []struct{ name, v string }{{"file", c.file}, {"dir", c.dir}} {
		if strings.ContainsAny(in.v, "\x00\r\n") {
			return c, fmt.Errorf("the input %s holds a NUL or a line break", in.name)
		}
	}
	switch {
	case c.file == "" && c.dir == "":
		return c, errors.New("set the input file or the input dir")
	case c.file != "" && c.dir != "":
		return c, errors.New("the inputs file and dir cannot be used together")
	}
	if c.depth, err = task.Int("depth", 0); err != nil {
		return c, err
	}
	if c.depth < 0 || c.depth > maxDepth {
		return c, fmt.Errorf("the input depth is %d, not from 0 to %d", c.depth, maxDepth)
	}
	if s := task.Input("filesMatching"); s != "" {
		if c.match, err = regexp.Compile(s); err != nil {
			return c, fmt.Errorf("the input filesMatching is not a valid regular expression: %v", err)
		}
	}
	for _, s := range task.List("ignoreFiles") {
		re, err := regexp.Compile("(?:" + s + ")$")
		if err != nil {
			return c, fmt.Errorf("the input ignoreFiles holds %q, not a valid regular expression: %v", s, err)
		}
		c.ignore = append(c.ignore, re)
	}
	for _, s := range task.List("extensions") {
		s = strings.TrimPrefix(s, ".")
		if !extName.MatchString(s) {
			return c, fmt.Errorf("the input extensions holds %q: use letters, digits, - and _ only, such as yml", s)
		}
		c.exts = append(c.exts, s)
	}
	if c.ignoreUnknown, _, err = task.Bool("ignoreUnknownExtensions"); err != nil {
		return c, err
	}
	if c.file != "" {
		for _, in := range []struct {
			name string
			set  bool
		}{{"depth", c.depth != 0}, {"filesMatching", c.match != nil}, {"ignoreFiles", c.ignore != nil},
			{"extensions", c.exts != nil}, {"ignoreUnknownExtensions", c.ignoreUnknown}} {
			if in.set {
				return c, fmt.Errorf("the input %s works only with dir, not with file", in.name)
			}
		}
	}
	if c.exts == nil {
		c.exts = []string{"yaml", "yml", "json"}
	}
	if c.name = task.Input("name"); c.name != "" {
		if err := checkKey(c.name); err != nil {
			return c, fmt.Errorf("the input name: %w", err)
		}
	}
	hb, err := task.Choice("hashBehaviour", "replace", "merge")
	c.merge = hb == "merge"
	return c, err
}

// checkKey refuses a name the agent would not set as given, or that would replace this task's outputs.
func checkKey(k string) error {
	if !keyName.MatchString(k) {
		return fmt.Errorf("%q is not a usable variable name: use letters, digits, _, . and -, starting with a letter or _", k)
	}
	low := strings.ToLower(k)
	if low != "system.debug" && slices.ContainsFunc(predefined, func(p string) bool { return strings.HasPrefix(low, p) }) {
		return fmt.Errorf("%q is a predefined variable name, which a step cannot set", k)
	}
	if slices.ContainsFunc(ownOutputs, func(o string) bool { return strings.EqualFold(o, k) }) {
		return fmt.Errorf("%q is an output of this task itself: use the input name to put the keys under one variable", k)
	}
	return nil
}

// files returns the files to read, as absolute paths in reading order.
func (c config) files() ([]string, error) {
	in, p := "file", c.file
	if c.dir != "" {
		in, p = "dir", c.dir
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, fmt.Errorf("the input %s: %v", in, err)
	}
	st, err := os.Stat(abs)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("the input %s: %s does not exist", in, abs)
	case err != nil:
		return nil, fmt.Errorf("the input %s: %v", in, err)
	case c.file != "" && st.IsDir():
		return nil, fmt.Errorf("the input file: %s is a folder: use dir", abs)
	case c.file != "" && !st.Mode().IsRegular():
		return nil, fmt.Errorf("the input file: %s is not a regular file", abs)
	case c.file != "":
		return []string{abs}, nil
	case !st.IsDir():
		return nil, fmt.Errorf("the input dir: %s is not a folder: use file", abs)
	}
	var out []string
	if err := c.walk(abs, 1, &out); err != nil {
		return nil, err
	}
	if out == nil {
		task.Log("No files to read in %s", abs)
	}
	return out, nil
}

// walk adds the files of dir in name order, then walks its subfolders in name order.
func (c config) walk(dir string, level int, out *[]string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read the folder %s: %v", dir, err)
	}
	var subs []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			subs = append(subs, p)
			continue
		}
		st, err := os.Stat(p) // a link counts as what it points to; a link to a folder is not followed
		if err != nil || !st.Mode().IsRegular() || c.skip(e.Name()) {
			continue
		}
		ext := strings.TrimPrefix(filepath.Ext(e.Name()), ".")
		if !slices.ContainsFunc(c.exts, func(x string) bool { return strings.EqualFold(x, ext) }) {
			if c.ignoreUnknown {
				continue
			}
			return fmt.Errorf("%s does not have one of the extensions %s: set ignoreUnknownExtensions to skip it", p, strings.Join(c.exts, ", "))
		}
		*out = append(*out, p)
	}
	if c.depth != 0 && level >= c.depth {
		return nil
	}
	for _, s := range subs {
		if err := c.walk(s, level+1, out); err != nil {
			return err
		}
	}
	return nil
}

func (c config) skip(name string) bool {
	if c.match != nil && !c.match.MatchString(name) {
		return true
	}
	return slices.ContainsFunc(c.ignore, func(re *regexp.Regexp) bool { return re.MatchString(name) })
}

// load reads one file: JSON for .json, YAML otherwise. The top level must be a mapping, or empty.
func load(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %v", path, err)
	}
	var v any
	if strings.EqualFold(filepath.Ext(path), ".json") {
		v, err = parseJSON(b)
	} else {
		v, err = yamlite.Parse(b)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	switch v := v.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return v, nil
	}
	return nil, fmt.Errorf("%s must hold a mapping of names to values at its top level", path)
}

// parseJSON reads one JSON value. Numbers stay json.Number, so a value is written back as its exact text.
func parseJSON(b []byte) (any, error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("not valid JSON: %v", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("not valid JSON: text after the value")
	}
	return v, nil
}

// combine puts the keys of next over old. With merge, two mappings under one key are joined at
// every level; any other value replaces the old one. Neither map is changed.
func combine(old, next map[string]any, merge bool) map[string]any {
	out := maps.Clone(old)
	for k, v := range next {
		o, okOld := out[k].(map[string]any)
		n, okNew := v.(map[string]any)
		if merge && okOld && okNew {
			out[k] = combine(o, n, true)
		} else {
			out[k] = v
		}
	}
	return out
}

// values checks every key and turns each value into its variable text. With merge, a mapping
// is joined with the job variable of the same name when that holds a JSON object.
func (c config) values(vars map[string]any) (map[string]string, error) {
	out := map[string]string{}
	seen := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if err := checkKey(k); err != nil {
			return nil, fmt.Errorf("the key %w", err)
		}
		if prev, dup := seen[strings.ToLower(k)]; dup {
			return nil, fmt.Errorf("the keys %q and %q differ only in letter case, and variable names ignore case", prev, k)
		}
		seen[strings.ToLower(k)] = k
		v := vars[k]
		if n, ok := v.(map[string]any); ok && c.merge {
			if o, ok := existing(k); ok {
				task.Log("Merging %s with the variable of the same name", k)
				v = combine(o, n, true)
			}
		}
		s, err := text(v)
		if err != nil {
			return nil, fmt.Errorf("the value of %s: %v", k, err)
		}
		if n := len(setLine(k, s, true)); n > lineMax {
			return nil, fmt.Errorf("the value of %s is %d bytes once escaped, over the %d bytes a variable line can hold", k, n, lineMax)
		}
		out[k] = s
	}
	return out, nil
}

// existing reads the job variable k from the environment, where the agent maps it, as a JSON object.
func existing(k string) (map[string]any, bool) {
	s, ok := os.LookupEnv(task.EnvName(k))
	if !ok {
		return nil, false
	}
	v, err := parseJSON([]byte(s))
	m, isMap := v.(map[string]any)
	return m, err == nil && isMap
}

// text is a value as a variable holds it: a scalar as plain text (null as empty), anything else as compact JSON.
func text(v any) (string, error) {
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	}
	if bad(v) {
		return "", errors.New(".inf and .nan cannot be written as JSON: quote them to keep them as text")
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func bad(v any) bool {
	switch v := v.(type) {
	case float64:
		return math.IsInf(v, 0) || math.IsNaN(v)
	case []any:
		return slices.ContainsFunc(v, bad)
	case map[string]any:
		for _, e := range v {
			if bad(e) {
				return true
			}
		}
	}
	return false
}

func setLine(k, v string, output bool) string {
	props := "variable=" + task.Escape(k)
	if output {
		props += ";isOutput=true"
	}
	return "##mz[task.setvariable " + props + "]" + task.Escape(v)
}

// emit sets every value as a job variable and an output, in name order, then includedVarFiles.
func emit(values map[string]string, files string) {
	size := 0
	keys := slices.Sorted(maps.Keys(values))
	for _, k := range keys {
		fmt.Fprintln(task.Out, setLine(k, values[k], false))
		fmt.Fprintln(task.Out, setLine(k, values[k], true))
		size += len(k) + len(values[k])
	}
	if len(setLine("includedVarFiles", files, true)) > lineMax {
		task.Warning("The list of files read is over 32 KiB, so the output includedVarFiles is not set")
	} else {
		task.SetOutput("includedVarFiles", files)
	}
	if len(keys) == 0 {
		task.Log("No variables to set")
	} else {
		task.Log("Set %d variables: %s", len(keys), strings.Join(keys, ", "))
	}
	if size > outputsMax {
		task.Warning(fmt.Sprintf("These outputs hold about %d bytes, over the %d bytes a job's outputs can hold: when the job ends the agent drops every output of the job. Later steps of this job still read the variables; use fewer keys for outputs other jobs read.", size, outputsMax))
	}
}
