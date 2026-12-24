// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// runner runs a program with args and returns its stdout; tests pass a fake.
type runner func(name string, args ...string) (string, error)

// sys is the machine the task works on; tests pass a temp root and fakes.
type sys struct {
	root  string // "/" on the machine; every file below is read and written under it
	admin bool   // whether the task runs as root
	has   func(name string) bool
	run   runner
}

// validName is language[_territory][.codeset][@modifier]; it cannot start with - (an option).
var validName = regexp.MustCompile(`^[A-Za-z_]+(\.[A-Za-z0-9-]+)?(@[A-Za-z]+)?$`)

// builtIn are the locales glibc carries itself: always there, never removable.
var builtIn = map[string]bool{"c": true, "posix": true, "c.utf8": true}

// norm is a locale name as glibc compares it: no case, and the codeset without - (UTF-8 is utf8).
func norm(name string) string {
	base, mod, hasMod := strings.Cut(strings.ToLower(name), "@")
	lang, codeset, hasSet := strings.Cut(base, ".")
	if hasSet {
		lang += "." + strings.ReplaceAll(codeset, "-", "")
	}
	if hasMod {
		lang += "@" + mod
	}
	return lang
}

func run(r *task.Run, s sys) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if len(name) > 128 || !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a valid locale: use a name such as en_US.UTF-8 or de_DE@euro", name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	present := state != "absent"
	setDefault, _, err := task.Bool("setDefault")
	if err != nil {
		return err
	}
	if setDefault && !present {
		return errors.New("the input setDefault needs state present: an absent locale cannot be the default")
	}
	key := norm(name)
	if !present && builtIn[key] {
		return fmt.Errorf("the input name %s is built into the C library and cannot be removed", name)
	}

	if !s.has("locale") {
		return errors.New("locale is not on PATH: LinuxLocale needs the GNU C library's locale tools")
	}
	debian := s.has("locale-gen") && exists(s.path("etc/locale.gen"))
	if !builtIn[key] && !debian && !s.has("localedef") {
		return errors.New("LinuxLocale needs locale-gen with /etc/locale.gen (the locales package on Debian) or localedef (glibc-locale-source on Red Hat-like systems)")
	}
	listed, err := s.listed(key)
	if err != nil {
		return err
	}
	task.Log("Locale %s: %s", name, map[bool]string{true: "present", false: "absent"}[listed != ""])

	if !builtIn[key] {
		if debian {
			err = s.localeGen(r, name, key, present, listed != "")
		} else {
			err = s.localedef(r, name, key, present, listed)
		}
		if err != nil {
			return err
		}
	}
	if !setDefault {
		return nil
	}
	if listed == "" && !r.CheckOnly {
		if listed, err = s.listed(key); err != nil {
			return err
		}
	}
	return s.setDefault(r, langValue(name, listed), key, debian)
}

// langValue is name with the language and territory written as locale -a lists them, since glibc
// matches those exactly: en_us.UTF-8 becomes en_US.utf8 when locale -a lists en_US.utf8.
func langValue(name, listed string) string {
	base := func(s string) string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '@' })[0]
	}
	if listed == "" || base(listed) == base(name) {
		return name
	}
	return listed
}

// path is p under the root.
func (s sys) path(p string) string { return filepath.Join(s.root, filepath.FromSlash(p)) }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// change applies a change through r, failing first when the task cannot change the machine.
func (s sys) change(r *task.Run, what string, apply func() error) error {
	if !r.CheckOnly && !s.admin {
		return fmt.Errorf("%s needs root: run the agent as root", what)
	}
	return r.Change(what, apply)
}

// listed is the name locale -a lists for key, or "" when it lists none.
func (s sys) listed(key string) (string, error) {
	out, err := s.run("locale", "-a")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(out) {
		if l := strings.TrimSpace(line); norm(l) == key {
			return l, nil
		}
	}
	return "", nil
}

// recheck fails when locale -a does not show the result a change should have had.
func (s sys) recheck(r *task.Run, name, key string, present bool) error {
	if r.CheckOnly {
		return nil
	}
	l, err := s.listed(key)
	if err != nil {
		return err
	}
	if present && l == "" {
		return fmt.Errorf("locale -a does not list %s after generating it", name)
	}
	if !present && l != "" {
		return fmt.Errorf("locale -a still lists %s: it does not come from /etc/locale.gen or the locale archive (the locales-all package, or a folder in /usr/lib/locale)", l)
	}
	return nil
}

// supported finds key in /usr/share/i18n/SUPPORTED as its name and charset; found is false when the
// file does not list it, exists false when there is no file.
func (s sys) supported(key string) (loc, charset string, found, exists bool, err error) {
	data, err := os.ReadFile(s.path("usr/share/i18n/SUPPORTED"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", false, false, nil
	}
	if err != nil {
		return "", "", false, true, err
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) == 2 && norm(f[0]) == key {
			return f[0], f[1], true, true, nil
		}
	}
	return "", "", false, true, nil
}

// genEntry reads a line of /etc/locale.gen as a locale and charset, and whether it is commented out.
func genEntry(line string) (loc string, commented, ok bool) {
	t := strings.TrimSpace(line)
	commented = strings.HasPrefix(t, "#")
	f := strings.Fields(strings.TrimLeft(t, "# \t"))
	if len(f) != 2 || !validName.MatchString(f[0]) {
		return "", false, false
	}
	return f[0], commented, true
}

// localeGen enables or comments out the locale in /etc/locale.gen and runs locale-gen (Debian).
func (s sys) localeGen(r *task.Run, name, key string, present, listed bool) error {
	path := s.path("etc/locale.gen")
	doc, err := textfile.Read(path)
	if err != nil {
		return err
	}
	edited := false
	if present {
		loc, charset, found, _, err := s.supported(key)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("the input name %s is not listed in /usr/share/i18n/SUPPORTED, so locale-gen cannot generate it", name)
		}
		at, enabled := -1, false
		for i, line := range doc.Lines {
			if l, commented, ok := genEntry(line); ok && norm(l) == key {
				if !commented {
					enabled = true
					break
				}
				if at < 0 {
					at = i
				}
			}
		}
		if want := loc + " " + charset; !enabled {
			if at >= 0 {
				doc.Lines[at] = want
			} else {
				doc.Lines = append(doc.Lines, want)
			}
			edited = true
		}
	} else {
		for i, line := range doc.Lines {
			if l, commented, ok := genEntry(line); ok && !commented && norm(l) == key {
				doc.Lines[i] = "# " + strings.TrimSpace(line)
				edited = true
			}
		}
	}
	verb := map[bool]string{true: "enable", false: "comment out"}[present]
	if edited {
		if err := s.change(r, fmt.Sprintf("%s %s in /etc/locale.gen", verb, name), func() error {
			return textfile.Write(path, doc.Bytes())
		}); err != nil {
			return err
		}
	}
	if !edited && present == listed {
		return nil
	}
	verb = map[bool]string{true: "generate", false: "remove"}[present]
	if err := s.change(r, fmt.Sprintf("run locale-gen to %s %s", verb, name), func() error {
		out, err := s.run("locale-gen")
		if out = strings.TrimSpace(out); out != "" {
			task.Log("%s", out)
		}
		return err
	}); err != nil {
		return err
	}
	return s.recheck(r, name, key, present)
}

// localedef compiles the locale into the archive, or deletes it from there (Red Hat-like systems).
func (s sys) localedef(r *task.Run, name, key string, present bool, listed string) error {
	if !present {
		if listed == "" {
			return nil
		}
		if err := s.change(r, "remove "+listed+" from the locale archive", func() error {
			_, err := s.run("localedef", "--delete-from-archive", "--", listed)
			return err
		}); err != nil {
			return err
		}
		return s.recheck(r, name, key, false)
	}
	if listed != "" {
		return nil
	}
	loc, charset, found, inFile, err := s.supported(key)
	if err != nil {
		return err
	}
	if inFile && !found {
		return fmt.Errorf("the input name %s is not listed in /usr/share/i18n/SUPPORTED", name)
	}
	if !inFile {
		loc = name
		if _, charset, _ = strings.Cut(strings.SplitN(name, "@", 2)[0], "."); charset == "" {
			return fmt.Errorf("the input name %s needs a charset, such as %s.UTF-8, to be compiled with localedef", name, name)
		}
	}
	// The source file is the name without its codeset: en_US.UTF-8 is built from en_US, de_DE@euro from de_DE@euro.
	src, mod, hasMod := strings.Cut(loc, "@")
	src, _, _ = strings.Cut(src, ".")
	if hasMod {
		src += "@" + mod
	}
	if err := s.change(r, "generate "+loc+" with localedef", func() error {
		_, err := s.run("localedef", "-i", src, "-f", charset, "--", loc)
		return err
	}); err != nil {
		return err
	}
	return s.recheck(r, name, key, true)
}

// setDefault makes name the system's LANG: through localectl when systemd runs, else in the locale file.
func (s sys) setDefault(r *task.Run, name, key string, debian bool) error {
	if exists(s.path("run/systemd/system")) && s.has("localectl") {
		out, err := s.run("localectl", "status")
		if err != nil {
			return err
		}
		cur := ""
		for _, f := range strings.Fields(out) {
			if v, ok := strings.CutPrefix(f, "LANG="); ok {
				cur = v
			}
		}
		if norm(cur) == key {
			task.Log("LANG is %s", cur)
			return nil
		}
		return s.change(r, "set LANG="+name+" with localectl", func() error {
			_, err := s.run("localectl", "set-locale", "LANG="+name)
			return err
		})
	}
	file := "etc/locale.conf"
	if !exists(s.path(file)) && (debian || exists(s.path("etc/default/locale"))) {
		file = "etc/default/locale"
	}
	path := s.path(file)
	doc, err := textfile.Read(path)
	if err != nil {
		return err
	}
	found, edited := false, false
	for i, line := range doc.Lines {
		v, ok := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(line), "export "), "LANG=")
		if !ok {
			continue
		}
		found = true
		if norm(strings.Trim(strings.TrimSpace(v), `"'`)) != key {
			doc.Lines[i], edited = "LANG="+name, true
		}
	}
	if !found {
		doc.Lines, edited = append(doc.Lines, "LANG="+name), true
	}
	if !edited {
		task.Log("LANG is %s in /%s", name, file)
		return nil
	}
	return s.change(r, "set LANG="+name+" in /"+file, func() error { return textfile.Write(path, doc.Bytes()) })
}
