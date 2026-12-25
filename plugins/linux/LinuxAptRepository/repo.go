// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
)

// sys is the machine the task works on; tests pass a temp root and fakes.
type sys struct {
	root   string // "/" on the machine; every path below is read and written under it
	isRoot func() bool
	has    func(name string) bool
	update func() error // one apt-get update
	sleep  func(time.Duration)
	get    func(url string, insecure bool) ([]byte, error)
}

const (
	sourcesList = "/etc/apt/sources.list"
	sourcesDir  = "/etc/apt/sources.list.d"
	keyringDir  = "/etc/apt/keyrings"
	ppaHost     = "https://ppa.launchpadcontent.net"
	// The PPA's key fingerprint comes from the Launchpad API, the key from the Ubuntu key server.
	launchpadAPI = "https://launchpad.net/api/1.0"
	keyServer    = "https://keyserver.ubuntu.com/pks/lookup?op=get&options=mr&search=0x"
)

var (
	safeName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	codenameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*$`)
	modeRe      = regexp.MustCompile(`^[0-7]{3,4}$`)
	fingerprint = regexp.MustCompile(`^([0-9A-Fa-f]{40}|[0-9A-Fa-f]{64})$`)
)

// config is the inputs, checked.
type config struct {
	repo        string
	present     bool
	filename    string // without .list; empty: from the address
	mode        fs.FileMode
	modeSet     bool
	updateCache bool
	retries     int
	maxDelay    time.Duration
	insecure    bool
	codename    string
	diff        bool
}

func inputs() (config, error) {
	var c config
	var err error
	if c.repo, err = task.Required("repo"); err != nil {
		return c, err
	}
	if strings.ContainsFunc(c.repo, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return c, errors.New("the input repo must be one line, without control characters")
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return c, err
	}
	c.present = state != "absent"
	if c.filename = task.Input("filename"); c.filename != "" {
		c.filename = strings.TrimSuffix(c.filename, ".list")
		if !safeName.MatchString(c.filename) || len(c.filename) > 200 {
			return c, fmt.Errorf("the input filename %q is not valid: use letters, digits, dot, dash and underscore, starting with a letter or digit", task.Input("filename"))
		}
	}
	if m := task.Input("mode"); m != "" {
		if !modeRe.MatchString(m) {
			return c, fmt.Errorf("the input mode %q is not an octal mode such as 0644", m)
		}
		n, _ := strconv.ParseUint(m, 8, 32)
		c.mode, c.modeSet = fs.FileMode(n)&fs.ModePerm, true
		if n > 0o777 {
			return c, fmt.Errorf("the input mode %q sets setuid, setgid or sticky bits, which a source file does not need", m)
		}
	}
	update, set, err := task.Bool("updateCache")
	if err != nil {
		return c, err
	}
	c.updateCache = update || !set
	if c.retries, err = task.Int("updateCacheRetries", 5); err != nil {
		return c, err
	}
	if c.retries < 1 || c.retries > 100 {
		return c, fmt.Errorf("the input updateCacheRetries is %d, not from 1 to 100", c.retries)
	}
	delay, err := task.Int("updateCacheRetryMaxDelay", 12)
	if err != nil {
		return c, err
	}
	if delay < 0 || delay > 3600 {
		return c, fmt.Errorf("the input updateCacheRetryMaxDelay is %d, not from 0 to 3600", delay)
	}
	c.maxDelay = time.Duration(delay) * time.Second
	validate, set, err := task.Bool("validateCerts")
	if err != nil {
		return c, err
	}
	c.insecure = set && !validate
	if c.codename = task.Input("codename"); c.codename != "" && !codenameRe.MatchString(c.codename) {
		return c, fmt.Errorf("the input codename %q is not a release code name such as noble", c.codename)
	}
	if c.diff, _, err = task.Bool("diff"); err != nil {
		return c, err
	}
	return c, nil
}

// file is one file the task reads and may change. old is nil when it did not exist.
type file struct {
	show    string // the path on the machine
	full    string // the path under root
	old     []byte
	oldMode fs.FileMode
	doc     *textfile.Doc
	remove  bool
}

// plan is the changes one run makes.
type plan struct {
	files   map[string]*file // by show path
	key     *keyChange
	modeOf  string // the file whose mode is set, when mode is
	added   []string
	removed []string
}

// keyChange is the PPA key to download (fetch set) or to remove.
type keyChange struct {
	show, full string
	fetch      func() ([]byte, error)
}

func run(r *task.Run, s sys) error {
	c, err := inputs()
	if err != nil {
		return err
	}
	e, pp, isPPA, err := wanted(c.repo)
	if err != nil {
		return err
	}
	if !s.has("apt-get") {
		return errors.New("apt-get was not found on PATH: LinuxAptRepository needs a Debian or Ubuntu machine")
	}
	filename := c.filename
	var keyShow string
	if isPPA {
		cn := c.codename
		if cn == "" {
			if cn = osCodename(s.root); cn == "" {
				return errors.New("set the input codename: /etc/os-release has no UBUNTU_CODENAME or VERSION_CODENAME")
			}
		}
		base := pp.owner + "-ubuntu-" + pp.name
		keyShow = keyringDir + "/" + fileSafe(base) + ".asc"
		e = entry{typ: "deb", options: []string{"signed-by=" + keyShow},
			uri: ppaHost + "/" + pp.owner + "/" + pp.name + "/ubuntu", suite: cn, comps: []string{"main"}}
		if filename == "" {
			filename = fileSafe(base + "-" + cn)
		}
	}
	if filename == "" {
		filename = nameFromURI(e.uri)
	}
	target := sourcesDir + "/" + filename + ".list"

	p, err := load(s.root, target)
	if err != nil {
		return err
	}
	if c.present {
		p.present(e, target, c)
		if isPPA {
			full := under(s.root, keyShow)
			if _, err := os.Lstat(full); errors.Is(err, fs.ErrNotExist) {
				p.key = &keyChange{show: keyShow, full: full, fetch: func() ([]byte, error) { return ppaKey(s, pp, c.insecure) }}
			} else if err != nil {
				return err
			}
		}
	} else {
		p.absent(e)
		if isPPA {
			full := under(s.root, keyShow)
			if _, err := os.Lstat(full); err == nil {
				p.key = &keyChange{show: keyShow, full: full}
			}
		}
	}

	// Everything the run would change is known: refuse before the first change when we are not root.
	modeChange := c.modeSet && p.modeOf != "" && p.files[p.modeOf].old != nil && p.files[p.modeOf].oldMode != c.mode
	contentChanges := p.changed()
	if (len(contentChanges) > 0 || p.key != nil || modeChange) && !r.CheckOnly && !s.isRoot() {
		return errors.New("needs root: run the agent as root")
	}

	var done []*file // the files changed so far, to put back when the cache update fails
	// A new key goes first, so no source line names a key that is not there; an old one goes last.
	if k := p.key; k != nil && k.fetch != nil {
		if err := r.Change("download the PPA key to "+k.show, func() error {
			data, err := k.fetch()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(k.full), 0o755); err != nil {
				return err
			}
			return textfile.Write(k.full, data)
		}); err != nil {
			return err
		}
		if !r.CheckOnly {
			done = append(done, &file{show: k.show, full: k.full})
		}
	}
	for _, f := range contentChanges {
		if c.diff {
			textdiff.Log(f.show, f.old, f.new())
		}
		if err := apply(r, f, c); err != nil {
			return err
		}
		if !r.CheckOnly {
			done = append(done, f)
		}
	}
	if modeChange {
		f := p.files[p.modeOf]
		if err := r.Change(fmt.Sprintf("set the mode of %s from %04o to %04o", f.show, f.oldMode, c.mode), func() error {
			return os.Chmod(f.full, c.mode)
		}); err != nil {
			return err
		}
	}
	if k := p.key; k != nil && k.fetch == nil {
		if err := r.Change("remove the PPA key "+k.show, func() error { return os.Remove(k.full) }); err != nil {
			return err
		}
	}

	// A mode change alone does not change what apt reads; a new or removed key does.
	if (len(contentChanges) > 0 || p.key != nil) && c.updateCache {
		if r.CheckOnly {
			task.Log("Would update the package cache (checkOnly)")
		} else if err := updateCache(s, c); err != nil {
			if rerr := restore(done); rerr != nil {
				return fmt.Errorf("%w; putting the source files back failed too: %v", err, rerr)
			}
			return fmt.Errorf("%w; the source files were put back as they were", err)
		}
	}
	task.SetOutput("repo", e.String())
	task.SetOutput("sourcesAdded", jsonList(p.added))
	task.SetOutput("sourcesRemoved", jsonList(p.removed))
	return nil
}

// wanted reads the repo input as an entry, or as a PPA to expand once the code name is known.
func wanted(repo string) (entry, ppa, bool, error) {
	pp, isPPA, err := parsePPA(repo)
	if err != nil || isPPA {
		return entry{}, pp, isPPA, err
	}
	if strings.Contains(repo, "#") {
		return entry{}, pp, false, errors.New("the input repo must not hold #, which starts a comment for apt")
	}
	e, ok := parseEntry(repo)
	if !ok {
		return e, pp, false, fmt.Errorf("the input repo %q is not a source line such as deb https://repo.example.com/apt stable main, or ppa:owner/name", repo)
	}
	return e, pp, false, checkEntry(e)
}

// load reads /etc/apt/sources.list and every sources.list.d/*.list, and target when it is not one of them.
// The deb822 .sources files are not this task's.
func load(root, target string) (*plan, error) {
	p := &plan{files: map[string]*file{}}
	names := []string{sourcesList}
	list, err := filepath.Glob(filepath.Join(under(root, sourcesDir), "*.list"))
	if err != nil {
		return nil, err
	}
	for _, l := range list {
		names = append(names, sourcesDir+"/"+filepath.Base(l))
	}
	if !slices.Contains(names, target) {
		names = append(names, target)
	}
	for _, n := range names {
		f := &file{show: n, full: under(root, n)}
		fi, err := os.Stat(f.full)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			f.doc, _ = textfile.Read(f.full)
		case err != nil:
			return nil, err
		case !fi.Mode().IsRegular():
			if n == target {
				return nil, fmt.Errorf("%s is not a regular file", n)
			}
			continue
		default:
			if f.old, err = os.ReadFile(f.full); err != nil {
				return nil, err
			}
			f.oldMode = fi.Mode().Perm()
			f.doc = textfile.Parse(f.old)
		}
		p.files[n] = f
	}
	return p, nil
}

// order is the files in the order they are read and changed: sources.list first.
func (p *plan) order() []*file {
	var fs []*file
	for _, f := range p.files {
		fs = append(fs, f)
	}
	slices.SortFunc(fs, func(a, b *file) int { return strings.Compare(a.show, b.show) })
	return fs
}

// present makes e active: found on, nothing; found commented out, the first such line is uncommented;
// else it is added to target.
func (p *plan) present(e entry, target string, c config) {
	k := e.key()
	var off *file
	offAt := -1
	for _, f := range p.order() {
		for i, l := range f.doc.Lines {
			le, on, ok := parseLine(l)
			if !ok || le.key() != k {
				continue
			}
			if on {
				p.modeOf = f.show
				return
			}
			if off == nil {
				off, offAt = f, i
			}
		}
	}
	if off != nil {
		off.doc.Lines[offAt] = strings.TrimLeft(strings.TrimSpace(off.doc.Lines[offAt]), "# \t")
		p.modeOf = off.show
		return
	}
	f := p.files[target]
	f.doc.Lines = append(f.doc.Lines, e.String())
	f.doc.FinalEOL = true
	p.modeOf = target
	if f.old == nil {
		p.added = append(p.added, target)
	}
}

// absent removes every line of e, on or commented out. A file in sources.list.d left without an entry or
// a comment is removed; sources.list is kept.
func (p *plan) absent(e entry) {
	k := e.key()
	for _, f := range p.order() {
		if f.old == nil {
			continue
		}
		kept := f.doc.Lines[:0:0]
		for _, l := range f.doc.Lines {
			if le, _, ok := parseLine(l); ok && le.key() == k {
				continue
			}
			kept = append(kept, l)
		}
		if len(kept) == len(f.doc.Lines) {
			continue
		}
		f.doc.Lines = kept
		if f.show != sourcesList && strings.TrimSpace(strings.Join(kept, "")) == "" {
			f.remove = true
			p.removed = append(p.removed, f.show)
		}
	}
}

// new is the file's wanted content; nil when it is removed.
func (f *file) new() []byte {
	if f.remove {
		return nil
	}
	return f.doc.Bytes()
}

// changed is the files whose content differs from what is on disk.
func (p *plan) changed() []*file {
	var out []*file
	for _, f := range p.order() {
		switch {
		case f.remove:
			out = append(out, f)
		case f.old == nil && len(f.doc.Lines) > 0, f.old != nil && !bytes.Equal(f.doc.Bytes(), f.old):
			out = append(out, f)
		}
	}
	return out
}

// apply writes or removes f.
func apply(r *task.Run, f *file, c config) error {
	switch {
	case f.remove:
		return r.Change("remove "+f.show, func() error { return os.Remove(f.full) })
	case f.old == nil:
		return r.Change("create "+f.show, func() error {
			if err := os.MkdirAll(filepath.Dir(f.full), 0o755); err != nil {
				return err
			}
			if err := textfile.Write(f.full, f.doc.Bytes()); err != nil {
				return err
			}
			if c.modeSet {
				return os.Chmod(f.full, c.mode)
			}
			return nil
		})
	}
	return r.Change("update "+f.show, func() error { return textfile.Write(f.full, f.doc.Bytes()) })
}

// restore puts the changed files back: a created file is removed, a changed or removed one rewritten.
func restore(files []*file) error {
	var errs []error
	for _, f := range files {
		var err error
		if f.old == nil {
			err = os.Remove(f.full)
		} else if err = textfile.Write(f.full, f.old); err == nil {
			err = os.Chmod(f.full, f.oldMode)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// updateCache runs apt-get update up to c.retries times, waiting 1, 2, 4 ... seconds (at most c.maxDelay) between.
func updateCache(s sys, c config) error {
	var err error
	for i := range c.retries {
		task.Log("Updating the package cache")
		if err = s.update(); err == nil {
			return nil
		}
		if i == c.retries-1 {
			break
		}
		wait := min(time.Second<<min(i, 20), c.maxDelay)
		task.Log("apt-get update failed (try %d of %d): %v; trying again in %s", i+1, c.retries, err, wait)
		s.sleep(wait)
	}
	return fmt.Errorf("apt-get update failed %d times: %w", c.retries, err)
}

// ppaKey is the PPA's signing key: its fingerprint from Launchpad, then the key from the Ubuntu key server.
func ppaKey(s sys, pp ppa, insecure bool) ([]byte, error) {
	b, err := s.get(launchpadAPI+"/~"+pp.owner+"/+archive/"+pp.name, insecure)
	if err != nil {
		return nil, fmt.Errorf("look up ppa:%s/%s on Launchpad: %w", pp.owner, pp.name, err)
	}
	var info struct {
		Fingerprint string `json:"signing_key_fingerprint"`
	}
	if err := json.Unmarshal(b, &info); err != nil || !fingerprint.MatchString(info.Fingerprint) {
		return nil, fmt.Errorf("Launchpad gave no signing key fingerprint for ppa:%s/%s", pp.owner, pp.name)
	}
	key, err := s.get(keyServer+info.Fingerprint, insecure)
	if err != nil {
		return nil, fmt.Errorf("download the key %s of ppa:%s/%s: %w", info.Fingerprint, pp.owner, pp.name, err)
	}
	t := bytes.TrimSpace(key)
	if !bytes.HasPrefix(t, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) || !bytes.HasSuffix(t, []byte("-----END PGP PUBLIC KEY BLOCK-----")) {
		return nil, fmt.Errorf("the key server did not return an OpenPGP public key for %s", info.Fingerprint)
	}
	return append(t, '\n'), nil
}

// osCodename reads UBUNTU_CODENAME, else VERSION_CODENAME, from /etc/os-release.
func osCodename(root string) string {
	b, _ := os.ReadFile(under(root, "/etc/os-release"))
	vals := map[string]string{}
	for line := range strings.Lines(string(b)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			vals[k] = strings.Trim(v, `"'`)
		}
	}
	for _, k := range []string{"UBUNTU_CODENAME", "VERSION_CODENAME"} {
		if v := vals[k]; codenameRe.MatchString(v) {
			return v
		}
	}
	return ""
}

// nameFromURI is the default file name: the address without its scheme, each run of other characters than
// letters, digits and dash as one _, such as repo_example_com_apt for https://repo.example.com/apt/.
func nameFromURI(uri string) string {
	_, rest, _ := strings.Cut(uri, ":")
	if n := fileSafe(strings.TrimLeft(rest, "/")); n != "" {
		return n
	}
	return "repository"
}

// fileSafe maps every run of characters other than letters, digits and dash to one _, trimmed, at most 100.
func fileSafe(s string) string {
	var b strings.Builder
	under := false
	for _, r := range s {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '-' {
			b.WriteRune(r)
			under = false
		} else if !under {
			b.WriteByte('_')
			under = true
		}
	}
	out := strings.Trim(b.String(), "_-")
	if len(out) > 100 {
		out = strings.TrimRight(out[:100], "_-")
	}
	return out
}

// under is p (a path on the machine) below root.
func under(root, p string) string { return filepath.Join(root, filepath.FromSlash(path.Clean(p))) }

func jsonList(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l)
	return string(b)
}
