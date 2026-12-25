// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
)

// sys is the machine the task works on; tests pass a temp root and fakes.
type sys struct {
	root   string // "/" on the machine; every path below is read and written under it
	isRoot func() bool
	get    func(url string) ([]byte, error)
}

const (
	sourcesDir = "/etc/apt/sources.list.d"
	keyringDir = "/etc/apt/keyrings"
	beginKey   = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	endKey     = "-----END PGP PUBLIC KEY BLOCK-----"
)

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._+()-]*$`)
	modeRe   = regexp.MustCompile(`^[0-7]{3,4}$`)
	schemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
	fprRe    = regexp.MustCompile(`^([0-9A-Fa-f]{40}|[0-9A-Fa-f]{64})!?$`) // a v4 or v5 key fingerprint
	// words is the pattern each word of a list input must match.
	words = map[string]*regexp.Regexp{
		"suites":        regexp.MustCompile(`^[A-Za-z0-9._+~][A-Za-z0-9._+~/-]*$`),
		"components":    regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~/-]*$`),
		"architectures": regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`),
		"languages":     regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]*$`),
		"targets":       regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*$`),
		"include":       regexp.MustCompile(`^[a-z0-9][a-z0-9+.:-]*$`),
		"exclude":       regexp.MustCompile(`^[a-z0-9][a-z0-9+.:-]*$`),
		"inreleasePath": regexp.MustCompile(`^[A-Za-z0-9._+~][A-Za-z0-9._+~/-]*$`),
	}
	// uriBad are the characters an address may not hold: they would end the word for apt, or only make
	// sense to a shell.
	uriBad = "[]#\"'`\\$;|&<>{}^"
)

// signer is the signedBy input: inline key text, a URL to download, or the words for Signed-By.
type signer struct {
	inline string // the armored key, written into the file
	url    string // an https URL of the key
	words  string // absolute paths or fingerprints, as Signed-By takes them
}

// field is one deb822 field; an empty value leaves it out.
type field struct{ name, value string }

// config is the inputs, checked.
type config struct {
	name, slug string
	present    bool
	types      []string
	uris       []string
	suites     []string
	comps      []string
	signer     signer
	fields     []field // the optional fields, in file order around Signed-By
	mode       fs.FileMode
	modeSet    bool
	diff       bool
}

func inputs() (config, error) {
	var c config
	var err error
	if c.name, err = task.Required("name"); err != nil {
		return c, err
	}
	if !nameRe.MatchString(c.name) || len(c.name) > 200 {
		return c, fmt.Errorf("the input name %q is not valid: use letters, digits, spaces and . _ + - ( ), starting with a letter or digit", c.name)
	}
	if c.slug = slug(c.name); c.slug == "" {
		return c, fmt.Errorf("the input name %q has no letter or digit to name the file after", c.name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return c, err
	}
	c.present = state != "absent"

	c.types = list("types")
	if len(c.types) == 0 {
		c.types = []string{"deb"}
	}
	for _, t := range c.types {
		if t != "deb" && t != "deb-src" {
			return c, fmt.Errorf("the input types has %q: use deb, deb-src or both", t)
		}
	}
	c.uris = list("uris")
	for _, u := range c.uris {
		if err := checkURI(u); err != nil {
			return c, err
		}
	}
	lists := map[string][]string{}
	for _, in := range []string{"suites", "components", "architectures", "languages", "targets", "include", "exclude", "inreleasePath"} {
		lists[in] = list(in)
		for _, w := range lists[in] {
			if !words[in].MatchString(strings.ReplaceAll(w, "$(ARCH)", "a")) {
				return c, fmt.Errorf("the input %s has %q, which holds a character it may not", in, w)
			}
		}
	}
	if len(lists["inreleasePath"]) > 1 {
		return c, errors.New("the input inreleasePath is one path, without spaces")
	}
	c.suites, c.comps = lists["suites"], lists["components"]
	flat := 0
	for _, s := range c.suites {
		if strings.HasSuffix(s, "/") {
			flat++
		}
	}
	switch {
	case flat > 0 && flat < len(c.suites):
		return c, errors.New("the input suites mixes exact paths (ending in /) with code names: use one kind")
	case flat > 0 && len(c.comps) > 0:
		return c, errors.New("the input components must be empty when the suites are exact paths (ending in /)")
	case c.present && len(c.suites) > 0 && flat == 0 && len(c.comps) == 0:
		return c, errors.New("the input components is required unless the suites are exact paths (ending in /)")
	case c.present && len(c.uris) == 0:
		return c, errors.New("the input uris is required when the state is present")
	case c.present && len(c.suites) == 0:
		return c, errors.New("the input suites is required when the state is present")
	}
	if c.signer, err = parseSigner(task.Input("signedBy")); err != nil {
		return c, err
	}

	yesNo := func(in string) (string, error) {
		v, set, err := task.Bool(in)
		if err != nil || !set {
			return "", err
		}
		return map[bool]string{true: "yes", false: "no"}[v], nil
	}
	var flags = map[string]string{}
	for _, in := range []string{"pdiffs", "byHash", "allowInsecure", "allowWeak", "allowDowngradeToInsecure", "trusted",
		"checkValidUntil", "checkDate", "enabled"} {
		if flags[in], err = yesNo(in); err != nil {
			return c, err
		}
	}
	future := ""
	if task.Input("dateMaxFuture") != "" {
		n, err := task.Int("dateMaxFuture", 0)
		if err != nil {
			return c, err
		}
		if n < 0 || n > 1<<31-1 {
			return c, fmt.Errorf("the input dateMaxFuture is %d, not from 0 to %d seconds", n, 1<<31-1)
		}
		future = strconv.Itoa(n)
	}
	join := func(in string) string { return strings.Join(lists[in], " ") }
	c.fields = []field{
		{"Architectures", join("architectures")}, {"Languages", join("languages")}, {"Targets", join("targets")},
		{"PDiffs", flags["pdiffs"]}, {"By-Hash", flags["byHash"]}, {"Allow-Insecure", flags["allowInsecure"]},
		{"Allow-Weak", flags["allowWeak"]}, {"Allow-Downgrade-To-Insecure", flags["allowDowngradeToInsecure"]},
		{"Trusted", flags["trusted"]}, {"Signed-By", ""}, {"Check-Valid-Until", flags["checkValidUntil"]},
		{"Check-Date", flags["checkDate"]}, {"Date-Max-Future", future}, {"InRelease-Path", join("inreleasePath")},
		{"Include", join("include")}, {"Exclude", join("exclude")}, {"Enabled", flags["enabled"]},
	}

	if m := task.Input("mode"); m != "" {
		if !modeRe.MatchString(m) {
			return c, fmt.Errorf("the input mode %q is not an octal mode such as 0644", m)
		}
		n, _ := strconv.ParseUint(m, 8, 32)
		if n > 0o777 {
			return c, fmt.Errorf("the input mode %q sets setuid, setgid or sticky bits, which a sources file does not need", m)
		}
		c.mode, c.modeSet = fs.FileMode(n), true
	}
	if c.diff, _, err = task.Bool("diff"); err != nil {
		return c, err
	}
	return c, nil
}

// list reads a list input: words separated by spaces, commas or new lines.
func list(name string) []string { return strings.Fields(strings.Join(task.List(name), " ")) }

// parseSigner reads signedBy: an armored key block, an https URL, or absolute paths and fingerprints.
func parseSigner(v string) (signer, error) {
	switch {
	case v == "":
		return signer{}, nil
	case strings.HasPrefix(v, beginKey):
		if !strings.HasSuffix(v, endKey) || strings.Count(v, beginKey) != 1 {
			return signer{}, errors.New("the input signedBy starts a key block but does not end with " + endKey)
		}
		if strings.ContainsFunc(v, func(r rune) bool { return (r < ' ' && r != '\n' && r != '\r' && r != '\t') || r == 0x7f }) {
			return signer{}, errors.New("the input signedBy holds a control character")
		}
		return signer{inline: strings.ReplaceAll(v, "\r\n", "\n")}, nil
	case strings.Contains(v, "://"):
		u, err := url.Parse(v)
		switch {
		case err != nil || strings.ContainsAny(v, "\"'`<>\\{}^|") || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }):
			return signer{}, fmt.Errorf("the input signedBy %q is not a valid URL", v)
		case u.Scheme != "https" || u.Host == "":
			return signer{}, fmt.Errorf("the input signedBy must be an https URL with a host, not %q: a key fetched without TLS could be swapped on the way", v)
		case u.User != nil:
			return signer{}, errors.New("the input signedBy must not hold a user name or password")
		}
		return signer{url: v}, nil
	}
	// apt splits Signed-By at commas, and takes the spaces out of a fingerprint written in groups.
	var out []string
	for _, w := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if w = strings.TrimSpace(w); w == "" {
			continue
		}
		if fpr := strings.Join(strings.Fields(w), ""); !strings.HasPrefix(w, "/") && fprRe.MatchString(fpr) {
			out = append(out, fpr)
			continue
		}
		if !strings.HasPrefix(w, "/") || len(w) == 1 || path.Clean(w) != w || strings.ContainsAny(w, uriBad) ||
			strings.ContainsFunc(w, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
			return signer{}, fmt.Errorf("the input signedBy has %q, which is not an https URL, an absolute path, a key fingerprint or a key block", w)
		}
		out = append(out, w)
	}
	return signer{words: strings.Join(out, ",")}, nil
}

// checkURI refuses an address without a scheme, with a user name or password (which would land in a file
// anyone can read: use /etc/apt/auth.conf.d), or with a character apt would take apart.
func checkURI(v string) error {
	if strings.ContainsAny(v, uriBad) || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return fmt.Errorf("the input uris has %q, which holds a character an address may not: %s", v, uriBad)
	}
	scheme, _, ok := strings.Cut(v, ":")
	if !ok || !schemeRe.MatchString(scheme) {
		return fmt.Errorf("the input uris has %q, which is not a URI such as https://repo.example.com/apt", v)
	}
	if u, err := url.Parse(v); err != nil {
		return fmt.Errorf("the input uris has %q, which is not a valid URI", v)
	} else if u.User != nil {
		return errors.New("the input uris must not hold a user name or password: put them in /etc/apt/auth.conf.d")
	}
	return nil
}

// slug is the file name for name: lower case, each run of other characters than letters and digits as one -.
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if 'a' <= r && r <= 'z' || '0' <= r && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func run(r *task.Run, s sys) error {
	c, err := inputs()
	if err != nil {
		return err
	}
	dest := sourcesDir + "/" + c.slug + ".sources"
	asc, gpg := keyringDir+"/"+c.slug+".asc", keyringDir+"/"+c.slug+".gpg"

	for _, w := range strings.Fields(strings.ReplaceAll(c.signer.words, ",", " ")) {
		if _, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(w))); strings.HasPrefix(w, "/") && err != nil {
			task.Warning(fmt.Sprintf("the keyring %s of signedBy is not on this machine: apt cannot check the repository until it is", w))
		}
	}

	type want struct {
		show string
		data []byte // nil: the file must not exist
	}
	var wants []want // in the order they are changed: a key before the file that names it
	keyFile, text := "", ""
	if c.present {
		signedBy := c.signer.words
		if c.signer.inline != "" {
			signedBy = c.signer.inline
		}
		if c.signer.url != "" {
			key, err := s.get(c.signer.url)
			if err != nil {
				return fmt.Errorf("download the key of signedBy: %w", err)
			}
			// apt reads a .asc key as armored text and a .gpg key as binary, so the name follows the content.
			other := asc
			keyFile = gpg
			if t := bytes.TrimSpace(key); bytes.HasPrefix(t, []byte(beginKey)) {
				keyFile, other = asc, gpg
				key = append(t, '\n')
			} else if len(key) == 0 || key[0]&0x80 == 0 {
				return fmt.Errorf("%s did not return an OpenPGP public key", c.signer.url)
			}
			wants = append(wants, want{keyFile, key}, want{other, nil})
			signedBy = keyFile
		}
		text = render(c, signedBy)
		wants = append(wants, want{dest, []byte(text)})
	} else {
		wants = append(wants, want{dest, nil}, want{asc, nil}, want{gpg, nil})
	}

	// Work out every change first, so a run without root fails before the first one.
	var changes []change
	for _, w := range wants {
		full := filepath.Join(s.root, filepath.FromSlash(w.show))
		fi, err := os.Lstat(full)
		exists := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if exists && fi.Mode()&fs.ModeSymlink != 0 {
			if fi, err = os.Stat(full); err != nil {
				fi, exists = nil, false // a dangling link: written through, as textfile does
			}
		}
		if exists && !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", w.show)
		}
		var have []byte
		if exists {
			if have, err = os.ReadFile(full); err != nil {
				return err
			}
		}
		isDest := w.show == dest
		switch {
		case w.data == nil && exists:
			show := w.show
			changes = append(changes, change{"remove " + show, func() error { return os.Remove(full) },
				func() {
					if isDest {
						textdiff.Log(show, have, nil)
					}
				}})
		case w.data == nil:
		case !exists || !bytes.Equal(have, w.data):
			data, show, verb := w.data, w.show, "update "
			if !exists {
				verb = "create "
			}
			changes = append(changes, change{verb + show, func() error {
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					return err
				}
				if err := textfile.Write(full, data); err != nil {
					return err
				}
				if isDest && c.modeSet && !exists {
					return os.Chmod(full, c.mode)
				}
				return nil
			}, func() {
				if isDest {
					textdiff.Log(show, have, data)
				}
			}})
			if isDest && c.modeSet && exists && fi.Mode().Perm() != c.mode {
				changes = append(changes, modeChange(show, full, fi.Mode().Perm(), c.mode))
			}
		case isDest && c.modeSet && fi.Mode().Perm() != c.mode:
			changes = append(changes, modeChange(w.show, full, fi.Mode().Perm(), c.mode))
		}
	}
	if len(changes) > 0 && !r.CheckOnly && !s.isRoot() {
		return errors.New("needs root: run the agent as root")
	}
	for _, ch := range changes {
		if c.diff && ch.diff != nil {
			ch.diff()
		}
		if err := r.Change(ch.what, ch.apply); err != nil {
			return err
		}
	}
	task.SetOutput("dest", dest)
	task.SetOutput("keyFilename", keyFile)
	task.SetOutput("repo", text)
	return nil
}

// change is one change of a run: what it does, how, and the diff to log first.
type change struct {
	what  string
	apply func() error
	diff  func()
}

func modeChange(show, full string, from, to fs.FileMode) change {
	return change{fmt.Sprintf("set the mode of %s from %04o to %04o", show, from, to), func() error { return os.Chmod(full, to) }, nil}
}

// render is the .sources file: the fixed fields, then the optional ones that are set.
func render(c config, signedBy string) string {
	var b strings.Builder
	put := func(name, value string) {
		if value == "" {
			return
		}
		if !strings.Contains(value, "\n") {
			fmt.Fprintf(&b, "%s: %s\n", name, value)
			return
		}
		// A value of several lines: each continuation line starts with a space, an empty one is " .".
		fmt.Fprintf(&b, "%s:\n", name)
		for _, l := range strings.Split(value, "\n") {
			if l = strings.TrimRight(l, " \t"); l == "" {
				l = "."
			}
			fmt.Fprintf(&b, " %s\n", l)
		}
	}
	put("X-Repolib-Name", c.name)
	put("Types", strings.Join(c.types, " "))
	put("URIs", strings.Join(c.uris, " "))
	put("Suites", strings.Join(c.suites, " "))
	put("Components", strings.Join(c.comps, " "))
	for _, f := range c.fields {
		if f.name == "Signed-By" {
			f.value = signedBy
		}
		put(f.name, f.value)
	}
	return b.String()
}
