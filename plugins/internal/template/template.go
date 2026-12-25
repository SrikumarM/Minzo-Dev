// SPDX-License-Identifier: Apache-2.0

// Package template is what LinuxTemplate and WinTemplate share: the template inputs, the variables a template
// sees, and rendering and encoding the result.
package template

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"minzo.dev/plugins/internal/jinja"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
)

// maxSrc is the largest template file read, the same as the engine's output limit.
const maxSrc = 32 << 20

// Template is the checked template inputs of one run.
type Template struct {
	src  string // the template file, an absolute path
	vars map[string]any
	opt  jinja.Options
	enc  string // utf-8, utf-16, utf-16-le or utf-16-be
}

// Read reads and checks the template inputs; src is the checked absolute path. It reads no file.
func Read(src string) (Template, error) {
	t := Template{src: src, vars: map[string]any{"vars": jobVars()}}
	for _, d := range []struct {
		name string
		p    *string
	}{{"blockStartString", &t.opt.BlockStart}, {"blockEndString", &t.opt.BlockEnd},
		{"variableStartString", &t.opt.VariableStart}, {"variableEndString", &t.opt.VariableEnd},
		{"commentStartString", &t.opt.CommentStart}, {"commentEndString", &t.opt.CommentEnd}} {
		v := task.Input(d.name)
		if strings.ContainsFunc(v, unicode.IsControl) || !utf8.ValidString(v) {
			return t, fmt.Errorf("the input %s %q must be one line of UTF-8 text without control characters", d.name, v)
		}
		*d.p = v
	}
	trim, set, err := task.Bool("trimBlocks")
	if err != nil {
		return t, err
	}
	t.opt.TrimBlocks = trim || !set // on unless set to false, as in the source module
	if t.opt.LstripBlocks, _, err = task.Bool("lstripBlocks"); err != nil {
		return t, err
	}
	// Read as given: task.Input would trim a real line break away.
	switch nl := os.Getenv("INPUT_NEWLINESEQUENCE"); strings.Trim(nl, " \t") {
	case "", `\n`, "\n":
		t.opt.NewlineSequence = "\n"
	case `\r\n`, "\r\n":
		t.opt.NewlineSequence = "\r\n"
	case `\r`, "\r":
		t.opt.NewlineSequence = "\r"
	default:
		return t, fmt.Errorf(`the input newlineSequence is %q; give \n, \r\n or \r`, nl)
	}
	if _, err := jinja.Render("", nil, t.opt); err != nil {
		return t, fmt.Errorf("the delimiter inputs: %w", err)
	}
	if t.enc, err = task.Choice("outputEncoding", "utf-8", "utf-16", "utf-16-le", "utf-16-be"); err != nil {
		return t, err
	}
	if t.enc == "" {
		t.enc = "utf-8"
	}
	raw := os.Getenv("INPUT_VARIABLES")
	if strings.TrimSpace(raw) == "" {
		return t, nil
	}
	v, err := yamlite.Parse([]byte(raw))
	if err != nil {
		return t, fmt.Errorf("the input variables is not a YAML or JSON mapping: %w", err)
	}
	m, ok := v.(map[string]any)
	if v != nil && !ok {
		return t, errors.New("the input variables must be a mapping of names to values, such as port: 8080")
	}
	for k, val := range m {
		if k == "vars" {
			return t, errors.New("the input variables has the key vars, which is the name of the job's variables; rename it")
		}
		t.vars[k] = val
	}
	return t, nil
}

// jobVars is the job's non-secret variables by their environment names, such as BUILD_BUILDNUMBER.
// A name the agent also passes as a secret is left out, as PlayDebug masks it.
func jobVars() map[string]any {
	m := map[string]any{}
	for _, kv := range os.Environ() {
		name, val, _ := strings.Cut(kv, "=")
		name, ok := strings.CutPrefix(name, "MZ_VAR_")
		if !ok || name == "" {
			continue
		}
		if _, secret := os.LookupEnv("MZ_SECRET_" + name); !secret {
			m[name] = val
		}
	}
	return m
}

// Render reads the template file and returns the encoded result and the file's mode, for mode preserve.
// The result and the variables never go to the log.
func (t Template) Render() ([]byte, fs.FileMode, error) {
	fi, err := os.Stat(t.src)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, 0, fmt.Errorf("the input src %s does not exist", t.src)
	case err != nil:
		return nil, 0, fmt.Errorf("the input src %s: %w", t.src, err)
	case !fi.Mode().IsRegular():
		return nil, 0, fmt.Errorf("the input src %s is not a file", t.src)
	case fi.Size() > maxSrc:
		return nil, 0, fmt.Errorf("the input src %s is larger than %d bytes", t.src, maxSrc)
	}
	b, err := os.ReadFile(t.src)
	if err != nil {
		return nil, 0, err
	}
	if !utf8.Valid(b) {
		return nil, 0, fmt.Errorf("the template %s is not UTF-8 text", t.src)
	}
	out, err := jinja.Render(string(b), t.vars, t.opt)
	if err != nil {
		return nil, 0, fmt.Errorf("the template %s: %w", t.src, err)
	}
	return encode(out, t.enc), fi.Mode(), nil
}

// encode writes s in enc; utf-16 has a byte order mark and little-endian order, as Python writes it.
func encode(s, enc string) []byte {
	if enc == "utf-8" {
		return []byte(s)
	}
	var b []byte
	var order binary.AppendByteOrder = binary.LittleEndian
	if enc == "utf-16-be" {
		order = binary.BigEndian
	}
	u := utf16.Encode([]rune(s))
	if enc == "utf-16" {
		u = append([]uint16{0xFEFF}, u...)
	}
	for _, c := range u {
		b = order.AppendUint16(b, c)
	}
	return b
}
