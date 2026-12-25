// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

func run(r *task.Run) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	expr := textfile.Input("regexp")
	if expr == "" {
		return errors.New("the input regexp is required")
	}
	re, err := regexp.Compile("(?m)" + expr)
	if err != nil {
		return fmt.Errorf("the input regexp %q is not a valid regular expression: %w", expr, err)
	}
	replace := textfile.Input("replace")
	section, group, err := sectionPattern(textfile.Input("after"), textfile.Input("before"))
	if err != nil {
		return err
	}
	decode, encode, err := codec(task.Input("encoding"))
	if err != nil {
		return err
	}
	w, err := fileattrs.ReadSaver()
	if err != nil {
		return err
	}
	w.Encode = encode

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the file %s does not exist", path)
	}
	if err != nil {
		return err
	}
	text, err := decode(raw)
	if err != nil {
		return fmt.Errorf("the file %s: %w", path, err)
	}
	d := textfile.Parse(text)
	// Match over "\n"-joined lines, so $ never sees the \r of a CRLF file.
	all := d.Text()
	start, end := 0, len(all)
	if section != nil {
		m := section.FindStringSubmatchIndex(all)
		if m == nil {
			task.Log("The after or before pattern matches nothing in %s, so nothing is replaced", path)
			return w.Save(r, path, true, text, text, "")
		}
		start, end = m[2*group], m[2*group+1]
	}
	part := all[start:end]
	n := len(re.FindAllStringIndex(part, -1))
	d.SetText(all[:start] + re.ReplaceAllString(part, replace) + all[end:])
	return w.Save(r, path, true, text, d.Bytes(), fmt.Sprintf("replace %d match(es)", n))
}

// sectionPattern is the expression that finds the part of the file between after and before, and the
// number of its group that holds that part; nil when both are empty. As in the source module, . matches
// a line break too and ^ is only the start of the file: after starts at its first match and runs to the
// end, or to the first match of before; before alone runs from the start to its last match.
func sectionPattern(after, before string) (*regexp.Regexp, int, error) {
	var groups int
	for _, p := range []struct{ name, expr string }{{"after", after}, {"before", before}} {
		if p.expr == "" {
			continue
		}
		re, err := regexp.Compile("(?s)" + p.expr)
		if err != nil {
			return nil, 0, fmt.Errorf("the input %s %q is not a valid regular expression: %w", p.name, p.expr, err)
		}
		if p.name == "after" {
			groups = re.NumSubexp()
		}
	}
	var expr string
	switch {
	case after != "" && before != "":
		expr = "(?s)(?:" + after + ")(.*?)(?:" + before + ")"
	case after != "":
		expr = "(?s)(?:" + after + ")(.*)"
	case before != "":
		expr = "(?s)(.*)(?:" + before + ")"
	default:
		return nil, 0, nil
	}
	re, err := regexp.Compile(expr)
	return re, groups + 1, err
}

// codec gives the functions that turn the file's bytes in the encoding name into UTF-8 text and back;
// encode is nil for UTF-8, which needs no change.
// shortcut: the standard library has no other code pages; add them (UTF-16, cp1252) if users need them.
func codec(name string) (decode func([]byte) ([]byte, error), encode func([]byte) ([]byte, error), err error) {
	same := func(b []byte) ([]byte, error) { return b, nil }
	switch strings.ReplaceAll(strings.ToLower(name), "_", "-") {
	case "", "utf-8", "utf8":
		return same, nil, nil
	case "latin-1", "latin1", "iso-8859-1", "iso8859-1":
		return byteRunes(0xFF), runeBytes(0xFF, "latin-1"), nil
	case "ascii", "us-ascii":
		return byteRunes(0x7F), runeBytes(0x7F, "ascii"), nil
	}
	return nil, nil, fmt.Errorf("the input encoding %q is not one of utf-8, latin-1 or ascii", name)
}

// byteRunes decodes a one-byte encoding whose bytes up to top are the same Unicode code points.
func byteRunes(top byte) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		var out strings.Builder
		for _, c := range b {
			if c > top {
				return nil, fmt.Errorf("the byte 0x%02X does not fit the input encoding", c)
			}
			out.WriteRune(rune(c))
		}
		return []byte(out.String()), nil
	}
}

// runeBytes encodes UTF-8 text in a one-byte encoding that holds the code points up to top.
func runeBytes(top rune, name string) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		out := make([]byte, 0, len(b))
		for _, c := range string(b) {
			if c > top {
				return nil, fmt.Errorf("the new text has %q, which %s cannot hold", c, name)
			}
			out = append(out, byte(c))
		}
		return out, nil
	}
}
