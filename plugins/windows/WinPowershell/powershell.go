// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/check"
)

// shell starts a PowerShell program; the Windows build runs it, tests use a fake.
type shell interface {
	// Run starts exe with args in dir (empty: the task's own folder), writes stdin to it and returns its
	// output and exit code. err is set only when the program could not run.
	Run(exe string, args []string, dir string, stdin []byte) (stdout, stderr []byte, code int, err error)
}

// secret is one sensitive parameter: a SecureString, or a PSCredential when Credential is set.
type secret struct {
	Name       string `json:"name"`
	Value      string `json:"value"`
	Credential bool   `json:"credential,omitempty"`
	Username   string `json:"username,omitempty"`
}

// request is what the wrapper reads from standard input.
type request struct {
	Marker      string         `json:"marker"`
	Script      string         `json:"script"`
	Parameters  map[string]any `json:"parameters"`
	Sensitive   []secret       `json:"sensitive"`
	ErrorAction string         `json:"errorAction"`
	Depth       int            `json:"depth"`
	CheckMode   bool           `json:"checkMode"`
	DiffMode    bool           `json:"diffMode"`
	Verbose     bool           `json:"verbose"`
	Tmpdir      string         `json:"tmpdir"`
}

// psError is one error record of the script.
type psError struct {
	Message          string `json:"message"`
	ErrorID          string `json:"errorId,omitempty"`
	Category         string `json:"category,omitempty"`
	ScriptStackTrace string `json:"scriptStackTrace,omitempty"`
}

// envelope is the wrapper's one result line. Result and Output are JSON texts, made at the depth asked for.
type envelope struct {
	Changed     bool      `json:"changed"`
	Failed      bool      `json:"failed"`
	Result      string    `json:"result"`
	Output      string    `json:"output"`
	Error       []psError `json:"error"`
	Warning     []string  `json:"warning"`
	Verbose     []string  `json:"verbose"`
	Debug       []string  `json:"debug"`
	Information []string  `json:"information"`
	DiffBefore  *string   `json:"diffbefore"`
	DiffAfter   *string   `json:"diffafter"`
	Fatal       string    `json:"fatal"`
}

type inputs struct {
	script, label           string
	params                  map[string]any
	secrets                 []secret
	args                    []string
	exe                     string
	chdir, creates, removes string
	errorAction             string
	depth                   int
	diff                    bool
}

// maxOutputs is the most that result, output and the stream outputs may take together, escaped: a job's
// outputs are capped at 64 KiB in all, and the json output may take 16 KiB more. What does not fit is in resultFile.
const maxOutputs = 8 << 10

func run(r *task.Run, sh shell) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if skip, err := cmdrun.Skip(cmdrun.Cmd{Dir: in.chdir, Creates: in.creates, Removes: in.removes}); err != nil || skip {
		return err
	}
	checkMode := supportsCheckMode(in.script)
	if r.CheckOnly && !checkMode {
		// The script does not say it honours check mode, so it cannot run; a real run would run it.
		return r.Change("run "+in.label+" with "+in.exe, func() error { return nil })
	}
	root := os.Getenv("MZ_TEMP")
	if root == "" {
		root = os.TempDir()
	}
	tmp, err := os.MkdirTemp(root, "WinPowershell-")
	if err != nil {
		return fmt.Errorf("make the script's temporary folder: %w", err)
	}
	defer os.RemoveAll(tmp)
	marker, err := newMarker()
	if err != nil {
		return err
	}
	body, err := json.Marshal(request{Marker: marker, Script: in.script, Parameters: in.params, Sensitive: in.secrets,
		ErrorAction: in.errorAction, Depth: in.depth, CheckMode: r.CheckOnly, DiffMode: in.diff,
		Verbose: strings.EqualFold(os.Getenv("MZ_VAR_SYSTEM_DEBUG"), "true"), Tmpdir: tmp})
	if err != nil {
		return fmt.Errorf("encode the script's parameters: %w", err)
	}
	args := append([]string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass"}, in.args...)
	args = append(args, "-EncodedCommand", encodeCommand(wrapper))
	if r.CheckOnly {
		task.Log("Running %s with %s in check mode (checkOnly)", in.label, in.exe)
	} else {
		task.Log("Running %s with %s", in.label, in.exe)
	}
	stdout, stderr, code, err := sh.Run(in.exe, args, in.chdir, []byte(base64.StdEncoding.EncodeToString(body)))
	if err != nil {
		return err
	}
	env, err := parseOutput(stdout, marker)
	if err != nil || env == nil || env.Fatal != "" {
		// The script may have run, so a later step must not take it as unchanged.
		r.Changed = !r.CheckOnly
		switch {
		case err != nil:
			return err
		case env != nil:
			return fmt.Errorf("the PowerShell wrapper failed: %s", env.Fatal)
		}
		if msg := winps.PlainErrors(string(stderr)); msg != "" {
			return fmt.Errorf("%s ended without a result: %s", in.exe, msg)
		}
		return fmt.Errorf("%s ended without a result (exit code %d)", in.exe, code)
	}
	r.Changed = env.Changed
	report(env)
	if in.diff && env.DiffBefore != nil && env.DiffAfter != nil {
		textdiff.Log("script", []byte(*env.DiffBefore), []byte(*env.DiffAfter))
	}
	outErr := setOutputs(env)
	switch {
	case env.Failed:
		msg := "the script set $mz.Failed"
		if n := len(env.Error); n > 0 {
			msg = env.Error[n-1].Message
		}
		return fmt.Errorf("the script failed: %s", msg)
	case outErr != nil:
		return outErr
	case r.CheckOnly && env.Changed:
		task.Log("Would change: the script reports a change (checkOnly)")
	case env.Changed:
		task.Log("Changed: the script reports a change")
	}
	return nil
}

// readInputs checks every input before anything runs. The secrets are read and masked first.
func readInputs() (inputs, error) {
	var in inputs
	var err error
	if in.secrets, err = parseSecrets(os.Getenv("INPUT_SENSITIVEPARAMETERS")); err != nil {
		return in, err
	}
	if in.script, in.label, err = readScript(); err != nil {
		return in, err
	}
	if in.params, err = parseParameters(task.Input("parameters")); err != nil {
		return in, err
	}
	seen := map[string]bool{}
	for k := range in.params {
		seen[strings.ToLower(k)] = true
	}
	for _, s := range in.secrets {
		if seen[strings.ToLower(s.Name)] {
			return in, fmt.Errorf("the input sensitiveParameters names %s, which is already a parameter; give it once", s.Name)
		}
		seen[strings.ToLower(s.Name)] = true
	}
	for _, a := range strings.Split(task.Input("arguments"), "\n") {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if err := check.Line("arguments", a); err != nil {
			return in, err
		}
		in.args = append(in.args, a)
	}
	exe, err := task.Choice("executable", "powershell", "pwsh")
	if err != nil {
		return in, err
	}
	if exe == "" {
		exe = "powershell"
	}
	in.exe = exe + ".exe"
	if err := checkHostArgs(exe, in.args); err != nil {
		return in, err
	}
	if in.chdir = task.Input("chdir"); in.chdir != "" {
		if err := check.Path("chdir", in.chdir); err != nil {
			return in, err
		}
		if fi, err := os.Stat(in.chdir); err != nil || !fi.IsDir() {
			return in, fmt.Errorf("the input chdir is %q, which is not a folder on this agent", in.chdir)
		}
	}
	for _, g := range []struct {
		name string
		v    *string
	}{{"creates", &in.creates}, {"removes", &in.removes}} {
		*g.v = task.Input(g.name)
		if *g.v == "" {
			continue
		}
		if err := check.Line(g.name, *g.v); err != nil {
			return in, err
		}
		if _, err := filepath.Match(*g.v, ""); err != nil {
			return in, fmt.Errorf("the input %s is %q, which is not a valid path pattern", g.name, *g.v)
		}
	}
	ea, err := task.Choice("errorAction", "silently_continue", "continue", "stop")
	if err != nil {
		return in, err
	}
	in.errorAction = map[string]string{"": "Continue", "silently_continue": "SilentlyContinue", "continue": "Continue", "stop": "Stop"}[ea]
	if in.depth, err = task.Int("depth", 2); err != nil {
		return in, err
	}
	if in.depth < 1 || in.depth > 100 {
		return in, fmt.Errorf("the input depth is %d; give 1 to 100", in.depth)
	}
	if in.diff, _, err = task.Bool("diff"); err != nil {
		return in, err
	}
	return in, nil
}

// readScript returns the script text and how the log names it.
func readScript() (script, label string, err error) {
	script, path := task.Input("script"), task.Input("path")
	switch {
	case script != "" && path != "":
		return "", "", errors.New("the inputs script and path are both set; give one of them")
	case script != "":
		return script, "the inline script", nil
	case path == "":
		return "", "", errors.New("the input script or path is required")
	}
	if err := check.Line("path", path); err != nil {
		return "", "", err
	}
	abs := path
	if !filepath.IsAbs(path) {
		for _, seg := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return "", "", fmt.Errorf("the input path is %q; it cannot hold .. segments", path)
			}
		}
		wd, err := os.Getwd()
		if err != nil {
			return "", "", fmt.Errorf("the input path: %w", err)
		}
		abs = filepath.Join(wd, path)
	}
	if err := check.Path("path", abs); err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", "", fmt.Errorf("the input path is %q, which cannot be read: %v", path, err)
	}
	if script = strings.TrimSpace(decodeText(b)); script == "" {
		return "", "", fmt.Errorf("the input path is %q, which is an empty file", path)
	}
	return script, abs, nil
}

// decodeText reads a script file as PowerShell writes them: UTF-8, with or without a byte order mark, or UTF-16LE with one.
func decodeText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return string(utf16.Decode(u))
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}

// supportsCheckMode: a script runs in a check-only run only when a line of it is #mz:checkmode.
func supportsCheckMode(script string) bool {
	for l := range strings.Lines(script) {
		if strings.EqualFold(strings.TrimSpace(l), "#mz:checkmode") {
			return true
		}
	}
	return false
}

var (
	nameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	intRe   = regexp.MustCompile(`^[-+]?[0-9]+$`)
	floatRe = regexp.MustCompile(`^[-+]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][-+]?[0-9]+)?$`)
)

// parseParameters reads a JSON object, or Name: value lines with plain values (a small part of YAML).
func parseParameters(v string) (map[string]any, error) {
	out := map[string]any{}
	if v == "" {
		return out, nil
	}
	if strings.HasPrefix(v, "{") {
		dec := json.NewDecoder(strings.NewReader(v))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			return nil, fmt.Errorf("the input parameters is not a valid JSON object: %v", err)
		}
		if _, err := dec.Token(); err != io.EOF {
			return nil, errors.New("the input parameters has text after its JSON object")
		}
	} else {
		for n, line := range strings.Split(v, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			name, val, ok := strings.Cut(line, ":")
			name = strings.TrimSpace(name)
			if !ok {
				return nil, fmt.Errorf("the input parameters line %d is not Name: value; give a JSON object or Name: value lines", n+1)
			}
			if _, dup := out[name]; dup {
				return nil, fmt.Errorf("the input parameters sets %s twice", name)
			}
			x, err := scalar(strings.TrimSpace(val))
			if err != nil {
				return nil, fmt.Errorf("the input parameters line %d (%s): %v", n+1, name, err)
			}
			out[name] = x
		}
	}
	seen := map[string]bool{}
	for k := range out {
		if !nameRe.MatchString(k) {
			return nil, fmt.Errorf("the input parameters has the name %q; a parameter name is letters, digits and _, not starting with a digit", k)
		}
		if seen[strings.ToLower(k)] {
			return nil, fmt.Errorf("the input parameters sets %s twice (names do not depend on case)", k)
		}
		seen[strings.ToLower(k)] = true
	}
	return out, nil
}

// scalar reads one plain YAML value: quoted text, true, false, null, a number, or other text as written.
func scalar(v string) (any, error) {
	switch {
	case v == "" || v == "~" || strings.EqualFold(v, "null"):
		return nil, nil
	case strings.EqualFold(v, "true"):
		return true, nil
	case strings.EqualFold(v, "false"):
		return false, nil
	case strings.HasPrefix(v, `"`):
		var s string
		if err := json.Unmarshal([]byte(v), &s); err != nil {
			return nil, errors.New(`the value has a " quote that is not closed or a bad escape`)
		}
		return s, nil
	case strings.HasPrefix(v, "'"):
		if len(v) < 2 || !strings.HasSuffix(v, "'") {
			return nil, errors.New("the value has a ' quote that is not closed")
		}
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), nil
	case strings.HasPrefix(v, "[") || strings.HasPrefix(v, "{"):
		return nil, errors.New("lists and nested values need the JSON form of the input; quote the value to keep it text")
	case intRe.MatchString(v):
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return json.Number(strconv.FormatInt(n, 10)), nil
		}
	case floatRe.MatchString(v):
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		}
	}
	return v, nil
}

// parseSecrets reads the Name=value and Name:credential=user:password lines, masking every value before it
// checks the line, so no error or later log line can show one. Errors name lines and names, never values.
func parseSecrets(raw string) ([]secret, error) {
	out := []secret{}
	seen := map[string]bool{}
	for n, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			mask(strings.TrimSpace(line))
			return nil, fmt.Errorf("the input sensitiveParameters line %d is not Name=value", n+1)
		}
		mask(val)
		name, typ, _ := strings.Cut(strings.TrimSpace(key), ":")
		name, typ = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(typ))
		if !nameRe.MatchString(name) {
			return nil, fmt.Errorf("the input sensitiveParameters line %d has a name that is not letters, digits and _, not starting with a digit", n+1)
		}
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("the input sensitiveParameters sets %s twice", name)
		}
		seen[strings.ToLower(name)] = true
		s := secret{Name: name, Value: val}
		switch typ {
		case "":
		case "credential":
			user, pw, ok := strings.Cut(val, ":")
			mask(pw)
			if user = strings.TrimSpace(user); !ok || user == "" || pw == "" {
				return nil, fmt.Errorf("the input sensitiveParameters line %d (%s) is a credential; write it as %s:credential=user:password", n+1, name, name)
			}
			s = secret{Name: name, Value: pw, Credential: true, Username: user}
		default:
			return nil, fmt.Errorf("the input sensitiveParameters line %d (%s) has the type %q; leave it out for a SecureString or write credential", n+1, name, typ)
		}
		if s.Value == "" {
			return nil, fmt.Errorf("the input sensitiveParameters line %d (%s) has an empty value", n+1, name)
		}
		out = append(out, s)
	}
	return out, nil
}

func mask(s string) {
	if strings.TrimSpace(s) != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
	}
}

// hostSwitch is a PowerShell program switch the input arguments may give: its name as written in the
// help, whether it takes a value, and the executable values that take it.
type hostSwitch struct {
	name  string
	value bool
	hosts string
}

// hostSwitches is an allow-list: any other argument, a bare value above all, could make PowerShell run
// something other than the task's wrapper, as a bare value is read as the command.
var hostSwitches = map[string]hostSwitch{
	"sta":               {"-Sta", false, "powershell pwsh"},
	"mta":               {"-Mta", false, "powershell pwsh"},
	"windowstyle":       {"-WindowStyle", true, "powershell pwsh"},
	"configurationname": {"-ConfigurationName", true, "powershell pwsh"},
	"version":           {"-Version", true, "powershell"}, // pwsh -Version prints its version and exits
	"psconsolefile":     {"-PSConsoleFile", true, "powershell"},
	"login":             {"-Login", false, "pwsh"},
	"settingsfile":      {"-SettingsFile", true, "pwsh"},
	"workingdirectory":  {"-WorkingDirectory", true, "pwsh"},
	"custompipename":    {"-CustomPipeName", true, "pwsh"},
	"configurationfile": {"-ConfigurationFile", true, "pwsh"},
}

var hostLabel = map[string]string{"powershell": "Windows PowerShell 5.1 (powershell)", "pwsh": "PowerShell 7 (pwsh)"}

// checkHostArgs takes only the switches of hostSwitches that exe (the executable input) takes, by their
// full name as -Name or /Name, each with its value as -Name:value or on the next line.
func checkHostArgs(exe string, args []string) error {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a[0] != '-' && a[0] != '/' {
			return fmt.Errorf("the input arguments holds %q, a value that follows no switch taking one; PowerShell would run it as the command", a)
		}
		name, val, hasVal := strings.Cut(a[1:], ":")
		sw, ok := hostSwitches[strings.ToLower(name)]
		if !ok {
			return fmt.Errorf("the input arguments holds %q; give only these switches, by their full name, one per line: %s", a, allowedNames(exe))
		}
		if !slices.Contains(strings.Fields(sw.hosts), exe) {
			return fmt.Errorf("the input arguments holds %s, which only %s takes, and the input executable is %s", sw.name, hostLabel[sw.hosts], exe)
		}
		switch {
		case hasVal && !sw.value:
			return fmt.Errorf("the input arguments gives %s a value; it takes none", sw.name)
		case hasVal && val == "":
			return fmt.Errorf("the input arguments holds %s with no value after the colon", sw.name)
		case !hasVal && sw.value:
			// The task's own -EncodedCommand comes next, so a missing value would take it.
			if i+1 == len(args) || args[i+1][0] == '-' || args[i+1][0] == '/' {
				return fmt.Errorf("the input arguments holds %s with no value; give it as %s:value or on the next line", sw.name, sw.name)
			}
			i++
		}
	}
	return nil
}

func allowedNames(exe string) string {
	var names []string
	for _, sw := range hostSwitches {
		if slices.Contains(strings.Fields(sw.hosts), exe) {
			names = append(names, sw.name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

func newMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("make the PowerShell result marker: %w", err)
	}
	return "MZPS" + hex.EncodeToString(b), nil
}

// parseOutput finds the marker line and logs every other line of standard output.
func parseOutput(out []byte, marker string) (*envelope, error) {
	var env *envelope
	for _, line := range strings.Split(strings.TrimPrefix(string(out), "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if rest, ok := strings.CutPrefix(line, marker+":"); ok {
			env = &envelope{}
			if err := json.Unmarshal([]byte(rest), env); err != nil {
				return nil, fmt.Errorf("read the result of the PowerShell script: %w", err)
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			task.Log("%s", line)
		}
	}
	return env, nil
}

// report writes the output and the streams to the log.
func report(env *envelope) {
	var items []json.RawMessage
	if json.Unmarshal([]byte(env.Output), &items) == nil {
		for _, it := range items {
			task.Log("%s", short(plain(it)))
		}
	}
	for _, e := range env.Error {
		task.Log("ERROR: %s", e.Message)
	}
	for _, w := range env.Warning {
		task.Warning(w)
	}
	for _, s := range env.Verbose {
		task.Log("VERBOSE: %s", s)
	}
	for _, s := range env.Debug {
		task.Log("DEBUG: %s", s)
	}
	for _, s := range env.Information {
		task.Log("%s", s)
	}
}

// setOutputs sets failed, resultFile and json through infoout, then result, output and the streams in that
// order while they fit maxOutputs. result is the text itself when the script set a string.
func setOutputs(env *envelope) error {
	full := map[string]any{"changed": env.Changed, "failed": env.Failed, "result": raw(env.Result), "output": raw(env.Output),
		"error": orEmpty(env.Error), "warning": orEmpty(env.Warning), "verbose": orEmpty(env.Verbose),
		"debug": orEmpty(env.Debug), "information": orEmpty(env.Information)}
	err := infoout.Write("WinPowershell", full, map[string]string{"failed": strconv.FormatBool(env.Failed)})
	budget := maxOutputs
	for _, name := range []string{"result", "output", "error", "warning", "verbose", "debug", "information"} {
		b, _ := json.Marshal(full[name])
		v := string(b)
		if name == "result" {
			v = plain(b)
		}
		if n := len(task.Escape(v)); n > budget {
			task.Log("The %s output is left out, as result, output and the streams may take %d KiB in all; it is in resultFile", name, maxOutputs>>10)
		} else {
			budget -= n
			task.SetOutput(name, v)
		}
	}
	return err
}

// raw is a JSON text from the wrapper, or null when it is empty or not JSON.
func raw(s string) json.RawMessage {
	if s = strings.TrimSpace(s); s == "" || !json.Valid([]byte(s)) {
		return json.RawMessage("null")
	}
	var b bytes.Buffer
	if json.Compact(&b, []byte(s)) != nil {
		return json.RawMessage("null")
	}
	return b.Bytes()
}

// plain is a JSON string's text, or the JSON as it is.
func plain(j json.RawMessage) string {
	var s string
	if json.Unmarshal(j, &s) == nil {
		return s
	}
	return string(j)
}

func short(s string) string {
	if len(s) <= 500 {
		return s
	}
	n := 500
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + " ..."
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
