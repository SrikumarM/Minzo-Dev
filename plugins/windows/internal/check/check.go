// SPDX-License-Identifier: Apache-2.0

// Package check holds the input checks the Windows tasks share, run before they read or change anything.
package check

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Line fails when v, the value of input, holds a control character such as a new line or a tab.
func Line(input, v string) error {
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("the input %s is %q; it cannot hold a new line or another control character", input, v)
	}
	return nil
}

// Path fails when p, the value of input, is not a plain absolute local path: relative, a \\.\ or \\?\
// device path, or with a . or .. segment, a device name such as CON or NUL, a reserved character,
// or a name longer than 255 characters.
func Path(input, p string) error {
	bad := func(why string) error { return fmt.Errorf("the input %s is %q; %s", input, p, why) }
	if err := Line(input, p); err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		return bad(`give an absolute path, such as C:\Data\app.conf`)
	}
	if s := strings.ReplaceAll(p, "/", `\`); strings.HasPrefix(s, `\\.\`) || strings.HasPrefix(s, `\\?\`) {
		return bad(`device paths starting \\.\ or \\?\ are refused`)
	}
	for _, seg := range strings.FieldsFunc(p[len(filepath.VolumeName(p)):], func(r rune) bool { return r == '\\' || r == '/' }) {
		switch {
		case seg == "." || seg == "..":
			return bad("it cannot hold . or .. segments")
		case len(seg) > 255:
			return bad("a name in it is longer than 255 characters")
		case strings.ContainsAny(seg, `<>:"|?*`):
			return bad(`a name in it holds one of < > : " | ? *`)
		case device(seg):
			return bad(fmt.Sprintf("%s is a device name, such as CON or NUL", seg))
		}
	}
	return nil
}

// device reports a name Windows opens as a device whatever folder it is in, also with an extension.
func device(seg string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9'
}

// Account fails when v, a local user or group name given in input, holds a character Windows refuses in
// one or a control character, is only dots and spaces, or is longer than max characters.
func Account(input, v string, max int) error {
	if strings.ContainsAny(v, `\/[]:|<>+=;?*,"@`) || Line(input, v) != nil || utf8.RuneCountInString(v) > max || strings.Trim(v, ". ") == "" {
		return fmt.Errorf(`the input %s holds %q, which is not valid: at most %d characters, none of \ / [ ] : | < > + = ; ? * , " @ or a control character, and not only dots and spaces`, input, v, max)
	}
	return nil
}
