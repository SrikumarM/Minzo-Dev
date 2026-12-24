// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
)

// The Windows attribute bits this task reads.
const (
	readOnly = 0x1
	hidden   = 0x2
	system   = 0x4
)

// attrs reads a file's Windows attributes and adds bits to them; tests replace it.
type attrs interface {
	Get(path string) (uint32, error)
	Add(path string, bits uint32) error
}

// spec is the checked inputs of one run.
type spec struct {
	file  string
	names []string // the host name first, then the aliases; no two equal without case
	ip    netip.Addr
	hasIP bool
	state string // present or absent
	mode  string // set or add
}

// parse checks every input before anything is read. get returns an input's raw value; def is the
// machine's hosts file, empty when SystemRoot is not set.
func parse(get func(string) string, def string) (*spec, error) {
	in := func(name string) string { return strings.TrimSpace(get(name)) }
	s := &spec{}
	host := in("hostname")
	if host == "" {
		return nil, errors.New("the input hostname is required")
	}
	if why := badName(host); why != "" {
		return nil, fmt.Errorf("the input hostname is %q; %s", host, why)
	}
	s.names = []string{host}
	for _, a := range strings.FieldsFunc(get("aliases"), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	}) {
		if why := badName(a); why != "" {
			return nil, fmt.Errorf("the input aliases holds %q; %s", a, why)
		}
		if !hasName(s.names, a) {
			s.names = append(s.names, a)
		}
	}
	if v := in("ip"); v != "" {
		ip, err := netip.ParseAddr(v)
		if err != nil || ip.Zone() != "" {
			return nil, fmt.Errorf("the input ip is %q; give an IPv4 or IPv6 address without a zone, such as 10.0.0.5 or fd00::5", v)
		}
		s.ip, s.hasIP = ip, true
	}
	var err error
	if s.state, err = choice(in, "state", "present", "absent"); err != nil {
		return nil, err
	}
	if s.mode, err = choice(in, "mode", "set", "add"); err != nil {
		return nil, err
	}
	if s.state == "present" && !s.hasIP {
		return nil, errors.New("the input ip is required when the state is present")
	}
	s.file = in("file")
	if s.file == "" {
		if def == "" {
			return nil, errors.New("the environment variable SystemRoot is not set, so the hosts file is unknown; give the input file")
		}
		s.file = def
	}
	if err := check.Path("file", s.file); err != nil {
		return nil, err
	}
	return s, nil
}

// choice reads a pickList input without case; the first option when it is empty.
func choice(in func(string) string, name string, options ...string) (string, error) {
	v := in(name)
	if v == "" {
		return options[0], nil
	}
	for _, o := range options {
		if strings.EqualFold(o, v) {
			return o, nil
		}
	}
	return "", fmt.Errorf("the input %s is %q, not one of %s", name, v, strings.Join(options, ", "))
}

// badName says why s is not an RFC 1123 host name, or "" when it is one.
func badName(s string) string {
	const rule = "give a host name of letters, digits, hyphens and dots, such as app.example.local"
	if len(s) > 253 {
		return "it is longer than 253 characters"
	}
	labels := strings.Split(s, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return rule + ", with labels of 1 to 63 characters between the dots"
		}
		if l[0] == '-' || l[len(l)-1] == '-' {
			return rule + "; a label cannot start or end with a hyphen"
		}
		for i := 0; i < len(l); i++ {
			if c := l[i]; !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
				return rule
			}
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return rule + "; the last label cannot be only digits, as it would read as an address"
	}
	return ""
}

func hasName(names []string, n string) bool {
	for _, x := range names {
		if strings.EqualFold(x, n) {
			return true
		}
	}
	return false
}

// token is a field of a hosts line, as byte offsets into it.
type token struct{ start, end int }

// entry is a hosts line holding an address: the address and its names. Text after # is a comment.
type entry struct {
	ip    netip.Addr
	ipEnd int
	names []token
}

// parseLine reads l as an address and names; ok is false for comments, blank lines and anything else.
func parseLine(l string) (e entry, ok bool) {
	data := l
	if i := strings.IndexByte(l, '#'); i >= 0 {
		data = l[:i]
	}
	var toks []token
	for i := 0; i < len(data); {
		if isSpace(data[i]) {
			i++
			continue
		}
		j := i
		for j < len(data) && !isSpace(data[j]) {
			j++
		}
		toks = append(toks, token{i, j})
		i = j
	}
	if len(toks) == 0 {
		return e, false
	}
	ip, err := netip.ParseAddr(data[toks[0].start:toks[0].end])
	if err != nil {
		return e, false
	}
	return entry{ip: ip, ipEnd: toks[0].end, names: toks[1:]}, true
}

// isSpace is a field separator; a stray carriage return counts as one, so it never sticks to a name.
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

// edit applies s to lines and returns the new lines and what changed; no change gives nil.
func edit(s *spec, lines []string) ([]string, []string) {
	var out, what []string
	for _, l := range lines {
		e, ok := parseLine(l)
		strip := ok && (s.state == "absent" && (!s.hasIP || e.ip == s.ip) ||
			s.state == "present" && s.mode == "set" && e.ip != s.ip)
		if !strip {
			out = append(out, l)
			continue
		}
		var removed []string
		kept := 0
		nl := l
		for i := len(e.names) - 1; i >= 0; i-- { // from the end, so the offsets before stay right
			t := e.names[i]
			name := l[t.start:t.end]
			if !hasName(s.names, name) {
				kept++
				continue
			}
			removed = append([]string{name}, removed...)
			from := e.ipEnd // the space before the name goes with it
			if i > 0 {
				from = e.names[i-1].end
			}
			nl = nl[:from] + nl[t.end:]
		}
		switch {
		case len(removed) == 0:
			out = append(out, l)
		case kept == 0:
			what = append(what, fmt.Sprintf("remove the line %q", strings.TrimRight(l, "\r")))
		default:
			out = append(out, nl)
			what = append(what, fmt.Sprintf("remove %s from the line of %s", strings.Join(removed, " "), e.ip))
		}
	}
	if s.state == "present" {
		var missing []string
		at := -1 // the line of the address holding the host name, to add the aliases to
		for _, n := range s.names {
			found := false
			for i, l := range out {
				e, ok := parseLine(l)
				if !ok || e.ip != s.ip {
					continue
				}
				for _, t := range e.names {
					if strings.EqualFold(l[t.start:t.end], n) {
						found = true
						if n == s.names[0] && at < 0 {
							at = i
						}
					}
				}
			}
			if !found {
				missing = append(missing, n)
			}
		}
		switch {
		case len(missing) == 0:
		case at >= 0:
			l := out[at]
			e, _ := parseLine(l)
			end := e.names[len(e.names)-1].end
			out[at] = l[:end] + " " + strings.Join(missing, " ") + l[end:]
			what = append(what, fmt.Sprintf("add %s to the line of %s", strings.Join(missing, " "), s.ip))
		default:
			out = append(out, s.ip.String()+"\t"+strings.Join(missing, " "))
			what = append(what, fmt.Sprintf("add the line %s %s", s.ip, strings.Join(missing, " ")))
		}
	}
	if len(what) == 0 {
		return nil, nil
	}
	return out, what
}

func run(r *task.Run, a attrs, get func(string) string, def string) error {
	s, err := parse(get, def)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(s.file)
	switch {
	case errors.Is(err, fs.ErrNotExist) && s.state == "absent":
		task.Log("The file %s does not exist, so it holds no entry to remove", s.file)
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the hosts file %s does not exist; check the input file", s.file)
	case err != nil:
		return fmt.Errorf("read the hosts file %s: %w", s.file, err)
	}
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) || bytes.IndexByte(raw, 0) >= 0 {
		return fmt.Errorf("the file %s looks like UTF-16 or binary; WinHosts edits UTF-8 or ANSI text only and leaves it as it is", s.file)
	}
	d := textfile.Parse(raw)
	if !bytes.Contains(raw, []byte("\n")) { // an empty or one-line file has no line ending to keep
		d.EOL = "\r\n"
	}
	lines, what := edit(s, d.Lines)
	if what == nil {
		return nil
	}
	d.Lines = lines
	return save(r, a, s.file, d, raw, strings.Join(what, "; "))
}

// writeText is textfile.Write, atomic through a temporary file; tests replace it to fail a write as Windows
// does without rights.
var writeText = textfile.Write

// writeInPlace overwrites the existing file. Defender refuses to replace the real hosts file by a rename,
// even for an administrator, but allows writing into it, which also keeps its ACL and attributes.
// shortcut: not atomic, a crash mid-write can leave the file short; the hosts file is small, keep it unless a
// cut file is ever seen.
var writeInPlace = func(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// save writes d when its bytes differ from raw, through r so checkOnly changes nothing. A read-only file
// fails clearly; the new file gets the hidden and system attributes of the old one back.
func save(r *task.Run, a attrs, path string, d *textfile.Doc, raw []byte, what string) error {
	data := d.Bytes()
	if bytes.Equal(data, raw) {
		return nil
	}
	cur, err := a.Get(path)
	if err != nil {
		return fmt.Errorf("read the attributes of %s: %w", path, err)
	}
	if cur&readOnly != 0 {
		msg := fmt.Sprintf("the file %s is read-only; clear the attribute first, for example with WinFile and readonly false", path)
		if !r.CheckOnly {
			return errors.New(msg)
		}
		task.Warning(msg)
	}
	// Not textfile.Save: a Doc from Parse keeps no copy of the old bytes, so Save would skip a file left empty.
	err = r.Change("update "+path+": "+what, func() error {
		err := writeText(path, data)
		if errors.Is(err, fs.ErrPermission) && writeInPlace(path, data) == nil {
			return nil
		}
		return err
	})
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w; changing %s needs an agent running as administrator", err, path)
	}
	if err != nil || r.CheckOnly {
		return err
	}
	if keep := cur & (hidden | system); keep != 0 {
		return a.Add(path, keep)
	}
	return nil
}
