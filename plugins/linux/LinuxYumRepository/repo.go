// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
)

// kind is how an option's value is read, checked, written and compared.
type kind int

const (
	kBool     kind = iota // written 1 or 0
	kInt                  // a whole number between min and max
	kChoice               // one of choices
	kText                 // one line of any text
	kSecret               // one line, masked in the log and the diff
	kURL                  // one URL
	kURLs                 // URLs, written separated by spaces
	kURLPath              // a URL or an absolute path
	kPath                 // an absolute path
	kPatterns             // package names or globs, written separated by spaces
	kRate                 // a number with an optional k, M or G
	kThrottle             // a rate or a percentage
	kExpire               // seconds, or a number with s, m, h or d, or -1 or never
	kProxy                // a proxy URL or _none_
	kWords                // variable names separated by spaces
)

// option is one setting of a repository section: the task input and the key in the file.
type option struct {
	input, key string
	kind       kind
	min, max   int
	choices    []string
}

const maxInt = 1<<31 - 1

// options is every setting the task writes, in the order a new section lists them.
var options = []option{
	{input: "description", key: "name", kind: kText},
	{input: "baseurl", key: "baseurl", kind: kURLs},
	{input: "metalink", key: "metalink", kind: kURL},
	{input: "mirrorlist", key: "mirrorlist", kind: kURL},
	{input: "enabled", key: "enabled", kind: kBool},
	{input: "gpgcheck", key: "gpgcheck", kind: kBool},
	{input: "gpgkey", key: "gpgkey", kind: kURLs},
	{input: "repoGpgcheck", key: "repo_gpgcheck", kind: kBool},
	{input: "async", key: "async", kind: kBool},
	{input: "bandwidth", key: "bandwidth", kind: kRate},
	{input: "cost", key: "cost", kind: kInt, max: maxInt},
	{input: "countme", key: "countme", kind: kBool},
	{input: "deltarpmPercentage", key: "deltarpm_percentage", kind: kInt, max: 100},
	{input: "deltarpmMetadataPercentage", key: "deltarpm_metadata_percentage", kind: kInt, max: 100},
	{input: "enablegroups", key: "enablegroups", kind: kBool},
	{input: "exclude", key: "exclude", kind: kPatterns},
	{input: "failovermethod", key: "failovermethod", kind: kChoice, choices: []string{"roundrobin", "priority"}},
	{input: "gpgcakey", key: "gpgcakey", kind: kURL},
	{input: "httpCaching", key: "http_caching", kind: kChoice, choices: []string{"all", "packages", "none"}},
	{input: "include", key: "include", kind: kURLPath},
	{input: "includepkgs", key: "includepkgs", kind: kPatterns},
	{input: "ipResolve", key: "ip_resolve", kind: kChoice, choices: []string{"4", "6", "IPv4", "IPv6", "whatever"}},
	{input: "keepalive", key: "keepalive", kind: kBool},
	{input: "keepcache", key: "keepcache", kind: kBool},
	{input: "metadataExpire", key: "metadata_expire", kind: kExpire},
	{input: "metadataExpireFilter", key: "metadata_expire_filter", kind: kChoice,
		choices: []string{"never", "read-only:past", "read-only:present", "read-only:future"}},
	{input: "mirrorlistExpire", key: "mirrorlist_expire", kind: kExpire},
	{input: "moduleHotfixes", key: "module_hotfixes", kind: kBool},
	{input: "password", key: "password", kind: kSecret},
	{input: "priority", key: "priority", kind: kInt, min: 1, max: 99},
	{input: "protect", key: "protect", kind: kBool},
	{input: "proxy", key: "proxy", kind: kProxy},
	{input: "proxyPassword", key: "proxy_password", kind: kSecret},
	{input: "proxyUsername", key: "proxy_username", kind: kText},
	{input: "retries", key: "retries", kind: kInt, max: maxInt},
	{input: "s3Enabled", key: "s3_enabled", kind: kBool},
	{input: "skipIfUnavailable", key: "skip_if_unavailable", kind: kBool},
	{input: "sslCheckCertPermissions", key: "ssl_check_cert_permissions", kind: kBool},
	{input: "sslcacert", key: "sslcacert", kind: kPath},
	{input: "sslclientcert", key: "sslclientcert", kind: kPath},
	{input: "sslclientkey", key: "sslclientkey", kind: kPath},
	{input: "sslverify", key: "sslverify", kind: kBool},
	{input: "throttle", key: "throttle", kind: kThrottle},
	{input: "timeout", key: "timeout", kind: kInt, max: maxInt},
	{input: "uiRepoidVars", key: "ui_repoid_vars", kind: kWords},
	{input: "username", key: "username", kind: kText},
}

// secretKeys are the keys whose values the diff hides, in every section of the file.
var secretKeys = []string{"password", "proxy_password"}

var (
	validID    = regexp.MustCompile(`^[A-Za-z0-9_:][A-Za-z0-9_.:-]{0,99}$`)
	validFile  = regexp.MustCompile(`^[A-Za-z0-9_:@+][A-Za-z0-9_.:@+-]{0,199}$`)
	validRate  = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[kKmMgG]?$`)
	validPct   = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?%$`)
	validExp   = regexp.MustCompile(`^(-1|never|[0-9]+[smhd]?)$`)
	validWords = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*( +[A-Za-z_][A-Za-z0-9_]*)*$`)
	validOwner = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}\$?$`)
	validGlob  = regexp.MustCompile(`^[A-Za-z0-9_.+*?:~^\[\]@%{}/-]+$`)
)

// setting is a key and the value the task writes for it.
type setting struct {
	opt   *option
	value string
}

// inputs are the checked inputs of one run.
type inputs struct {
	id, state, dir, path string
	diff                 bool
	settings             []setting
	mode                 fs.FileMode
	hasMode              bool
	uid, gid             int // -1: keep
}

// geteuid and getegid are os.Geteuid and os.Getegid; tests replace them.
var geteuid, getegid = os.Geteuid, os.Getegid

func run(r *task.Run) error {
	// Mask the secrets before anything can log them, also when an input is bad.
	for _, in := range []string{"password", "proxyPassword"} {
		if v := task.Input(in); v != "" {
			fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(v))
		}
	}
	in, err := readInputs()
	if err != nil {
		return err
	}
	task.SetOutput("repo", in.id)
	task.SetOutput("repoFile", in.path)
	task.SetOutput("state", in.state)
	return apply(r, in)
}

// readInputs checks every input before anything is read or changed.
func readInputs() (*inputs, error) {
	in := &inputs{uid: -1, gid: -1}
	var err error
	if in.id, err = task.Required("name"); err != nil {
		return nil, err
	}
	if !validID.MatchString(in.id) {
		return nil, errors.New("the input name is not a valid repository id: use letters, digits, - _ . and :, at most 100, not starting with - or a dot")
	}
	if in.state, err = task.Choice("state", "present", "absent"); err != nil {
		return nil, err
	}
	if in.state == "" {
		in.state = "present"
	}
	file := task.Input("file")
	if file == "" {
		file = in.id
	}
	if !validFile.MatchString(file) {
		return nil, errors.New("the input file is not a valid file name: use letters, digits and - _ . : @ +, without / and not starting with - or a dot")
	}
	in.dir = task.Input("reposdir")
	if in.dir == "" {
		in.dir = "/etc/yum.repos.d"
	}
	if err := checkPath("reposdir", in.dir); err != nil {
		return nil, err
	}
	in.dir = filepath.Clean(in.dir)
	in.path = filepath.Join(in.dir, file+".repo")
	if in.diff, _, err = task.Bool("diff"); err != nil {
		return nil, err
	}
	if m := task.Input("mode"); m != "" {
		if in.mode, err = parseMode(m); err != nil {
			return nil, err
		}
		in.hasMode = true
	}
	if in.uid, err = lookupID("owner", func(n string) (string, error) {
		u, err := user.Lookup(n)
		if err != nil {
			return "", err
		}
		return u.Uid, nil
	}); err != nil {
		return nil, err
	}
	if in.gid, err = lookupID("group", func(n string) (string, error) {
		g, err := user.LookupGroup(n)
		if err != nil {
			return "", err
		}
		return g.Gid, nil
	}); err != nil {
		return nil, err
	}
	for i := range options {
		o := &options[i]
		v, set, err := readOption(o)
		if err != nil {
			return nil, err
		}
		if set {
			in.settings = append(in.settings, setting{o, v})
		}
	}
	return in, nil
}

// readOption reads and checks one option's input; set is false when it is empty.
func readOption(o *option) (value string, set bool, err error) {
	switch o.kind {
	case kBool:
		b, set, err := task.Bool(o.input)
		if err != nil || !set {
			return "", false, err
		}
		return map[bool]string{true: "1", false: "0"}[b], true, nil
	case kInt:
		if task.Input(o.input) == "" {
			return "", false, nil
		}
		n, err := task.Int(o.input, 0)
		if err != nil {
			return "", false, err
		}
		if n < o.min || n > o.max {
			return "", false, fmt.Errorf("the input %s is %d, not between %d and %d", o.input, n, o.min, o.max)
		}
		return strconv.Itoa(n), true, nil
	case kChoice:
		v, err := task.Choice(o.input, o.choices...)
		return v, v != "", err
	case kURLs, kPatterns:
		items := task.List(o.input)
		for _, it := range items {
			if err := oneLine(o.input, it); err != nil {
				return "", false, err
			}
			if o.kind == kURLs {
				if err := checkURL(o.input, it); err != nil {
					return "", false, err
				}
			} else if !validGlob.MatchString(it) || strings.HasPrefix(it, "-") {
				return "", false, fmt.Errorf("the input %s holds %q, not a package name or glob", o.input, it)
			}
		}
		return strings.Join(items, " "), len(items) > 0, nil
	}
	v := task.Input(o.input)
	if v == "" {
		return "", false, nil
	}
	if err := oneLine(o.input, v); err != nil {
		return "", false, err
	}
	switch o.kind {
	case kURL:
		err = checkURL(o.input, v)
	case kURLPath:
		if strings.HasPrefix(v, "/") {
			err = checkPath(o.input, v)
		} else {
			err = checkURL(o.input, v)
		}
	case kPath:
		err = checkPath(o.input, v)
	case kProxy:
		if v != "_none_" {
			err = checkURL(o.input, v)
		}
	case kRate:
		if !validRate.MatchString(v) {
			err = fmt.Errorf("the input %s is %q, not a rate such as 0, 512k or 10M", o.input, v)
		}
	case kThrottle:
		if !validRate.MatchString(v) && !validPct.MatchString(v) {
			err = fmt.Errorf("the input %s is %q, not a rate such as 1M or a percentage such as 50%%", o.input, v)
		}
	case kExpire:
		if !validExp.MatchString(v) {
			err = fmt.Errorf("the input %s is %q, not a time such as 3600, 90m, 6h, 2d, -1 or never", o.input, v)
		}
	case kWords:
		if !validWords.MatchString(v) {
			err = fmt.Errorf("the input %s is %q, not variable names separated by spaces", o.input, v)
		}
	}
	return v, err == nil, err
}

// oneLine fails when v holds a line break or another control character, which could start a new key or
// section in the file. The value is not repeated: it may be a password.
func oneLine(input, v string) error {
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }) {
		return fmt.Errorf("the input %s must be one line without control characters", input)
	}
	return nil
}

// checkURL accepts an http, https, ftp or file URL, with a host where the scheme needs one, no spaces and no
// user name or password in it.
func checkURL(input, v string) error {
	u, err := url.Parse(v)
	schemes := []string{"http", "https", "ftp", "file"}
	if input == "proxy" {
		schemes = []string{"http", "https", "socks4", "socks4a", "socks5", "socks5h"}
	}
	switch {
	case err != nil || strings.ContainsAny(v, " \t") || !slices.Contains(schemes, strings.ToLower(u.Scheme)):
		return fmt.Errorf("the input %s holds %q, not a URL starting with %s://", input, v, strings.Join(schemes, ":// or "))
	case u.User != nil:
		return fmt.Errorf("the input %s must not hold a user name or password; use the username and password inputs", input)
	case u.Scheme != "file" && u.Host == "":
		return fmt.Errorf("the input %s holds %q, a URL without a host", input, v)
	case u.Scheme == "file" && !strings.HasPrefix(u.Path, "/"):
		return fmt.Errorf("the input %s holds %q, a file URL without an absolute path", input, v)
	}
	return nil
}

// checkPath accepts an absolute path without .. parts.
func checkPath(input, v string) error {
	if err := oneLine(input, v); err != nil {
		return err
	}
	if !strings.HasPrefix(v, "/") || slices.Contains(strings.Split(v, "/"), "..") {
		return fmt.Errorf("the input %s %q must be an absolute path without .. parts", input, v)
	}
	return nil
}

// lookupID reads the input name as a numeric id or a name lookup finds; -1 when it is empty.
func lookupID(name string, lookup func(string) (string, error)) (int, error) {
	v := task.Input(name)
	if v == "" {
		return -1, nil
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 || n > maxInt-1 {
			return 0, fmt.Errorf("the input %s is %d, not a valid id", name, n)
		}
		return n, nil
	}
	if !validOwner.MatchString(v) {
		return 0, fmt.Errorf("the input %s %q is not a valid name", name, v)
	}
	s, err := lookup(v)
	if err != nil {
		return 0, fmt.Errorf("the input %s: %q does not exist on this machine", name, v)
	}
	return strconv.Atoi(s)
}

// parseMode reads an octal mode such as 0644 into Go's mode bits.
func parseMode(s string) (fs.FileMode, error) {
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, fmt.Errorf("the input mode %q is not an octal mode such as 0644", s)
	}
	m := fs.FileMode(n & 0o777)
	for bit, flag := range map[uint64]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if n&bit != 0 {
			m |= flag
		}
	}
	return m, nil
}

// octal writes Go's mode bits as the number chmod takes.
func octal(m fs.FileMode) uint32 {
	n := uint32(m.Perm())
	for bit, flag := range map[uint32]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if m&flag != 0 {
			n |= bit
		}
	}
	return n
}

const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// apply brings the file to the inputs.
func apply(r *task.Run, in *inputs) error {
	if fi, err := os.Stat(in.dir); err != nil || !fi.IsDir() {
		if in.state == "absent" && errors.Is(err, fs.ErrNotExist) {
			return nil // no folder, so no section to remove
		}
		return fmt.Errorf("the input reposdir %q is not an existing folder", in.dir)
	}
	if fi, err := os.Stat(in.path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", in.path)
	}
	d, err := textfile.Read(in.path)
	if err != nil {
		return rootErr(err)
	}
	old := d.Bytes()
	secs := parse(d.Lines)
	sec, err := find(secs, in.id)
	if err != nil {
		return fmt.Errorf("%s: %w", in.path, err)
	}

	if in.state == "absent" {
		if sec == nil {
			return nil
		}
		// The header through the last key, and the blank lines after it. Comments after the last key stay:
		// a comment just above the next header belongs to that section.
		end := sec.start + 1
		if n := len(sec.entries); n > 0 {
			end = sec.entries[n-1].last + 1
		}
		for end < sec.end && strings.TrimSpace(d.Lines[end]) == "" {
			end++
		}
		d.Lines = slices.Delete(d.Lines, sec.start, end)
		if len(parse(d.Lines)) == 0 {
			logDiff(in, old, nil)
			return r.Change(fmt.Sprintf("remove %s: its last section [%s] goes", in.path, in.id), func() error {
				return rootErr(os.Remove(in.path))
			})
		}
		return save(r, in, d, old, fmt.Sprintf("remove the section [%s]", in.id))
	}

	var what string
	if sec == nil {
		d.Lines, what = addSection(d.Lines, in.id, in.settings), fmt.Sprintf("add the section [%s]", in.id)
	} else {
		var keys []string
		d.Lines, keys = editSection(d.Lines, *sec, in.settings)
		what = fmt.Sprintf("set %s in [%s]", strings.Join(keys, ", "), in.id)
	}
	// The section as it would be must be usable by dnf: a name and somewhere to read packages from.
	after, _ := find(parse(d.Lines), in.id)
	if !after.has("name") {
		return fmt.Errorf("the input description is required: the section [%s] has no name yet", in.id)
	}
	if !after.has("baseurl") && !after.has("metalink") && !after.has("mirrorlist") {
		return fmt.Errorf("the input baseurl, metalink or mirrorlist is required: the section [%s] has none of them yet", in.id)
	}
	if err := save(r, in, d, old, what); err != nil {
		return err
	}
	if err := attrs(r, in, d.Exists); err != nil {
		return err
	}
	if after.has("password") || after.has("proxy_password") {
		if fi, err := os.Stat(in.path); err == nil && fi.Mode()&0o004 != 0 {
			task.Warning(fmt.Sprintf("%s holds a password and every user can read it; set mode to 0600", in.path))
		}
	}
	return nil
}

// save writes the lines of d when its bytes differ from old. A new file with a mode is created with that
// mode before the content goes in, so the password is never in a file others can read.
func save(r *task.Run, in *inputs, d *textfile.Doc, old []byte, what string) error {
	data := d.Bytes()
	if d.Exists && string(data) == string(old) {
		return nil
	}
	logDiff(in, old, data)
	verb := "update "
	if !d.Exists {
		verb = "create "
	}
	return r.Change(verb+in.path+": "+what, func() error {
		if !d.Exists && in.hasMode {
			f, err := os.OpenFile(in.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, in.mode.Perm()&0o600)
			if err != nil {
				return rootErr(err)
			}
			f.Close()
			err = os.Chmod(in.path, in.mode)
			if err == nil {
				err = textfile.Write(in.path, data)
			}
			if err != nil {
				os.Remove(in.path) // the empty file made above
			}
			return rootErr(err)
		}
		return rootErr(textfile.Write(in.path, data))
	})
}

// attrs sets the mode, owner and group of the file that differ. existed is false when save created it,
// or would create it in a checkOnly run.
func attrs(r *task.Run, in *inputs, existed bool) error {
	if !in.hasMode && in.uid < 0 && in.gid < 0 {
		return nil
	}
	fi, err := os.Stat(in.path)
	if err != nil {
		if r.CheckOnly && !existed {
			// The file is not there yet; it would be created, then given what was asked.
			none := func() error { return nil }
			if in.hasMode && in.mode != 0o644 {
				r.Change(fmt.Sprintf("set the mode of %s to %04o", in.path, octal(in.mode)), none)
			}
			if in.uid >= 0 && in.uid != geteuid() || in.gid >= 0 && in.gid != getegid() {
				r.Change(fmt.Sprintf("set the owner of %s", in.path), none)
			}
			return nil
		}
		return rootErr(err)
	}
	if cur := fi.Mode() & modeBits; in.hasMode && cur != in.mode {
		if err := r.Change(fmt.Sprintf("set the mode of %s to %04o (was %04o)", in.path, octal(in.mode), octal(cur)),
			func() error { return rootErr(os.Chmod(in.path, in.mode)) }); err != nil {
			return err
		}
	}
	uid, gid, ok := textfile.Owner(fi)
	if !ok {
		return nil
	}
	wantUID, wantGID := in.uid, in.gid
	if wantUID < 0 {
		wantUID = uid
	}
	if wantGID < 0 {
		wantGID = gid
	}
	if wantUID != uid || wantGID != gid {
		return r.Change(fmt.Sprintf("set the owner of %s to %d:%d (was %d:%d)", in.path, wantUID, wantGID, uid, gid),
			func() error { return rootErr(os.Chown(in.path, wantUID, wantGID)) })
	}
	return nil
}

// rootErr names the cause when a change failed for lack of rights.
func rootErr(err error) error {
	if err != nil && errors.Is(err, fs.ErrPermission) && geteuid() != 0 {
		return fmt.Errorf("needs root: run the agent as root (%w)", err)
	}
	return err
}

// logDiff logs the change of the file as a diff with every password replaced by a marker.
func logDiff(in *inputs, old, new []byte) {
	if !in.diff {
		return
	}
	m := masker{}
	o, n := m.mask(string(old)), m.mask(string(new))
	if o == n {
		task.Log("A hidden value in %s changes", in.path)
		return
	}
	textdiff.Log(in.path, []byte(o), []byte(n))
}

// masker gives each secret value a marker; the same value gets the same marker in both texts, so the diff
// shows that a password changed without showing it.
type masker map[string]string

func (m masker) mask(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		k, v, ok := splitKey(strings.TrimSuffix(l, "\r"))
		if !ok || !slices.Contains(secretKeys, k) {
			continue
		}
		mark, seen := m[v]
		if !seen {
			mark = fmt.Sprintf("<hidden %d>", len(m)+1)
			m[v] = mark
		}
		lines[i] = k + "=" + mark
	}
	return strings.Join(lines, "\n")
}
