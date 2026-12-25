// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/ready"
)

// property is one resource setting. Type is string, bool, int or list; Value is then a string, a bool,
// a string of digits (so a big number keeps every digit) or a []string.
type property struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// request is what the PowerShell script reads from its environment. Method is Test or Set.
type request struct {
	Resource      string     `json:"resource"`
	Module        string     `json:"module"`
	ModuleVersion string     `json:"moduleVersion"`
	Method        string     `json:"method"`
	Properties    []property `json:"properties"`
}

// result is what Invoke-DscResource reported: InDesiredState for Test, RebootRequired for Set.
type result struct {
	InDesiredState bool `json:"inDesiredState"`
	RebootRequired bool `json:"rebootRequired"`
}

// dsc runs Invoke-DscResource; Test only reads, Set changes the machine.
type dsc interface {
	Invoke(req request) (result, error)
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

var (
	resourceRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	moduleRe   = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)
	versionRe  = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){1,3}$`)
	nameRe     = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// maxRequest keeps the request under the 32767 characters an environment variable can hold.
const maxRequest = 30000

func run(r *task.Run, d dsc) error {
	req, secret, err := inputs()
	if err != nil {
		return err
	}
	task.Log("DSC resource %s from %s%s: %s", req.Resource, req.Module, versionText(req.ModuleVersion), describe(req.Properties, secret))
	req.Method = "Test"
	have, err := d.Invoke(req)
	if err != nil {
		return fmt.Errorf("test the DSC resource %s: %w", req.Resource, err)
	}
	restart := false
	if have.InDesiredState {
		task.Log("The resource is in the desired state")
	} else {
		task.Log("The resource is not in the desired state")
		err = ready.Change(r, "apply the DSC resource "+req.Resource, d.Ready, func() error {
			req.Method = "Set"
			res, err := d.Invoke(req)
			restart = res.RebootRequired
			return err
		})
		if err != nil {
			return err
		}
	}
	if restart {
		task.Warning("the DSC resource " + req.Resource + " asks for a restart of the machine")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

// inputs reads and checks every input, masks the secret values and returns the request and the
// secret property names, by lower-case name. Errors name the input and never hold a property value.
func inputs() (request, map[string]bool, error) {
	var req request
	resource, err := task.Required("resource")
	if err != nil {
		return req, nil, err
	}
	if len(resource) > 255 || !resourceRe.MatchString(resource) {
		return req, nil, fmt.Errorf("the input resource is %q; give a resource name of letters, digits and _, such as File", resource)
	}
	module, err := task.Required("module")
	if err != nil {
		return req, nil, err
	}
	if len(module) > 255 || !moduleRe.MatchString(module) {
		return req, nil, fmt.Errorf("the input module is %q; give a module name of letters, digits, _ and dots, such as PSDesiredStateConfiguration", module)
	}
	version := task.Input("moduleVersion")
	if version != "" && !versionRe.MatchString(version) {
		return req, nil, fmt.Errorf("the input moduleVersion is %q; give a version of two to four numbers separated by dots, such as 1.1 or 9.1.0", version)
	}
	if _, err := task.Required("properties"); err != nil {
		return req, nil, err
	}
	// Read untrimmed, so the line numbers in errors match the input as written.
	props, err := parseProperties(os.Getenv("INPUT_PROPERTIES"))
	if err != nil {
		return req, nil, err
	}
	secret, err := secrets(task.List("secretProperties"), props)
	if err != nil {
		return req, nil, err
	}
	// Masked before the request reaches any log line or command.
	for _, p := range props {
		if secret[strings.ToLower(p.Name)] {
			mask(p.Value)
		}
	}
	req = request{Resource: resource, Module: module, ModuleVersion: version, Method: "Test", Properties: props}
	if b, err := encode(req); err != nil || len(b) > maxRequest {
		return req, nil, fmt.Errorf("the input properties is too long; the request must stay under %d characters", maxRequest)
	}
	return req, secret, nil
}

// parseProperties reads Name=Value lines, with Name:bool, Name:int, Name:list or Name:string for a type.
func parseProperties(text string) ([]property, error) {
	var props []property
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n := i + 1
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("the input properties line %d has no =; write one Name=Value per line", n)
		}
		name, typ, typed := strings.Cut(strings.TrimSpace(key), ":")
		name, typ = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(typ))
		if len(name) > 255 || !nameRe.MatchString(name) {
			return nil, fmt.Errorf("the input properties line %d names %q; a property name is letters, digits and _ only", n, name)
		}
		if !typed {
			typ = "string"
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return nil, fmt.Errorf("the input properties sets %s more than once (line %d)", name, n)
		}
		seen[lower] = true
		value = strings.TrimSpace(value)
		if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, fmt.Errorf("the input properties line %d (%s) holds a control character in its value", n, name)
		}
		p := property{Name: name, Type: typ}
		switch typ {
		case "string":
			p.Value = value
		case "bool":
			switch strings.ToLower(value) {
			case "true":
				p.Value = true
			case "false":
				p.Value = false
			default:
				return nil, fmt.Errorf("the input properties line %d (%s) is typed bool; its value must be true or false", n, name)
			}
		case "int":
			v, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("the input properties line %d (%s) is typed int; its value must be a whole number that fits in 64 bits", n, name)
			}
			p.Value = strconv.FormatInt(v, 10)
		case "list":
			items := []string{}
			for _, s := range strings.Split(value, ",") {
				if s = strings.TrimSpace(s); s != "" {
					items = append(items, s)
				}
			}
			p.Value = items
		default:
			return nil, fmt.Errorf("the input properties line %d (%s) has the type %q; use bool, int, list or string", n, name, typ)
		}
		props = append(props, p)
	}
	if len(props) == 0 {
		return nil, errors.New("the input properties is required")
	}
	return props, nil
}

// secrets checks that every secret name is a text or list property and returns the names in lower case.
func secrets(names []string, props []property) (map[string]bool, error) {
	types := map[string]string{}
	for _, p := range props {
		types[strings.ToLower(p.Name)] = p.Type
	}
	out := map[string]bool{}
	for _, n := range names {
		if !nameRe.MatchString(n) {
			return nil, fmt.Errorf("the input secretProperties holds %q; a property name is letters, digits and _ only", n)
		}
		switch types[strings.ToLower(n)] {
		case "":
			return nil, fmt.Errorf("the input secretProperties names %s, which the input properties does not set", n)
		case "bool", "int":
			return nil, fmt.Errorf("the input secretProperties names %s, which is typed %s; only text and list properties can be secret", n, types[strings.ToLower(n)])
		}
		out[strings.ToLower(n)] = true
	}
	return out, nil
}

// mask masks a secret value, and each item of a list, from the log.
func mask(v any) {
	vals := []string{}
	switch v := v.(type) {
	case string:
		vals = append(vals, v)
	case []string:
		vals = append(vals, strings.Join(v, ","))
		vals = append(vals, v...)
	}
	for _, s := range vals {
		if s != "" {
			fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
		}
	}
}

// describe writes the properties for the log, with *** for a secret value.
func describe(props []property, secret map[string]bool) string {
	var s []string
	for _, p := range props {
		v := fmt.Sprint(p.Value)
		if l, ok := p.Value.([]string); ok {
			v = "[" + strings.Join(l, ", ") + "]"
		}
		if secret[strings.ToLower(p.Name)] {
			v = "***"
		}
		s = append(s, p.Name+"="+v)
	}
	return strings.Join(s, ", ")
}

func versionText(v string) string {
	if v == "" {
		return ""
	}
	return " " + v
}

// encode writes the request as the script reads it.
func encode(req request) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(req); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// Exit codes of the script besides 0 and 1.
const (
	exitNoDsc    = 3
	exitNoModule = 4
)

// explain turns a failed script run into a plain error: code is its exit code, msg its error line.
func explain(code int, msg string, req request) error {
	switch code {
	case exitNoDsc:
		return errors.New("Invoke-DscResource is not available on this agent; it needs Windows PowerShell 5.1 with the PSDesiredStateConfiguration module, and the WinRM service set up for DSC")
	case exitNoModule:
		return fmt.Errorf("the module %s%s is not installed on this agent; install it first, for example with Install-Module", req.Module, versionText(req.ModuleVersion))
	}
	if msg == "" {
		return fmt.Errorf("powershell.exe exited with code %d", code)
	}
	msg = plainErrors(msg)
	if strings.Contains(msg, "WS-Management") {
		msg += "; Invoke-DscResource needs the WinRM service: run winrm quickconfig on the agent's machine as administrator"
	}
	return errors.New(msg)
}

// clixmlError is one error line of PowerShell's serialized error stream.
var clixmlError = regexp.MustCompile(`<S S="Error">(.*?)</S>`)

// plainErrors turns PowerShell's "#< CLIXML" error stream into its plain error text; other text is kept.
func plainErrors(msg string) string {
	if !strings.HasPrefix(msg, "#< CLIXML") {
		return msg
	}
	var b strings.Builder
	for _, m := range clixmlError.FindAllStringSubmatch(msg, -1) {
		b.WriteString(strings.ReplaceAll(html.UnescapeString(m[1]), "_x000D__x000A_", " "))
	}
	if s := strings.TrimSpace(b.String()); s != "" {
		return s
	}
	return strings.TrimSpace(strings.TrimPrefix(msg, "#< CLIXML"))
}
