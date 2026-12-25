// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs git. read runs it in checkOnly too and keeps its output out of the log; change
// runs it through cmdrun, which logs it, counts it as a change and skips it in checkOnly.
type runner interface {
	read(args ...string) (stdout, stderr string, err error)
	change(r *task.Run, args ...string) error
}

// maker finds git and returns a runner for the checked inputs; tests pass a fake.
type maker func(in inputs) (runner, error)

type inputs struct {
	repo       string // as git gets it: a password in the URL is taken out
	user, pass string // from the URL, given to git through GIT_ASKPASS
	dest       string
	version    string
	remote     string
	refspec    string
	depth      int
	single     bool
	singleSet  bool
	clone      bool
	update     bool
	force      bool
	bare       bool
	recursive  bool
	track      bool
	reference  string
	sepGitDir  string
	umask      int // -1 leaves the agent's umask
	sshArgs    []string
	exe        string
	verify     bool
	allow      []string
	archive    string
	format     string
	prefix     string
	diff       bool
}

// target is the version resolved against the repo: a branch, a tag or a commit, and its commit.
type target struct {
	kind, name, sha string // sha is short when the version is a short commit id
}

// outcome is what the output variables report.
type outcome struct {
	before, after string
	urlChanged    bool
}

var (
	validRef    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+@-]{0,254}$`)
	validRemote = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	validSpec   = regexp.MustCompile(`^\+?[A-Za-z0-9][A-Za-z0-9._/*@-]*(:[A-Za-z0-9][A-Za-z0-9._/*@-]*)?$`)
	validHex    = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
	validFpr    = regexp.MustCompile(`^[0-9A-F]{8,64}$`)
	validExe    = regexp.MustCompile(`^[A-Za-z0-9._+][A-Za-z0-9._+-]*$`)
	validUmask  = regexp.MustCompile(`^[0-7]{3,4}$`)
	scpLike     = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._-]*@)?([A-Za-z0-9][A-Za-z0-9.-]*|\[[0-9A-Fa-f:.]+\]):[^:]`)
	schemes     = []string{"http", "https", "ssh", "git", "file", "git+ssh", "ssh+git"}
	formats     = map[string]string{".zip": "zip", ".tar": "tar", ".tar.gz": "tar.gz", ".tgz": "tgz"}
)

func run(r *task.Run, mk maker) error {
	in, err := read()
	if err != nil {
		return err
	}
	g, err := mk(in)
	if err != nil {
		return err
	}
	if in.umask >= 0 {
		setUmask(in.umask)
	}
	var o outcome
	err = apply(r, g, in, &o)
	task.SetOutput("before", o.before)
	task.SetOutput("after", o.after)
	task.SetOutput("remoteUrlChanged", strconv.FormatBool(o.urlChanged))
	return err
}

// read masks the password in repo, then reads and checks every input before git runs.
func read() (inputs, error) {
	in := inputs{umask: -1}
	raw, err := task.Required("repo")
	if err != nil {
		return in, err
	}
	if in.repo, in.user, in.pass, err = parseRepo(raw); err != nil {
		return in, err
	}
	if in.dest, err = absPath("dest", true); err != nil {
		return in, err
	}
	if in.version = task.Input("version"); in.version == "" {
		in.version = "HEAD"
	}
	if !validRef.MatchString(in.version) || badRef(in.version) {
		return in, fmt.Errorf("the input version %q is not a branch, tag or commit name", in.version)
	}
	if in.remote = task.Input("remote"); in.remote == "" {
		in.remote = "origin"
	}
	if !validRemote.MatchString(in.remote) {
		return in, fmt.Errorf("the input remote %q is not a remote name: use letters, digits and . _ -", in.remote)
	}
	if in.refspec = task.Input("refspec"); in.refspec != "" && (!validSpec.MatchString(in.refspec) || strings.Contains(in.refspec, "..")) {
		return in, fmt.Errorf("the input refspec %q is not a refspec such as +refs/pull/*:refs/remotes/origin/pull/*", in.refspec)
	}
	if task.Input("depth") != "" {
		if in.depth, err = task.Int("depth", 0); err != nil {
			return in, err
		}
		if in.depth < 1 || in.depth > 1<<30 {
			return in, fmt.Errorf("the input depth is %d: give 1 or more, or leave it empty for the whole history", in.depth)
		}
	}
	bools := []struct {
		name string
		p    *bool
		def  bool
	}{{"clone", &in.clone, true}, {"update", &in.update, true}, {"force", &in.force, false}, {"bare", &in.bare, false},
		{"recursive", &in.recursive, true}, {"trackSubmodules", &in.track, false}, {"verifyCommit", &in.verify, false},
		{"diff", &in.diff, false}}
	for _, b := range bools {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return in, err
		}
		*b.p = v || !set && b.def
	}
	if in.single, in.singleSet, err = task.Bool("singleBranch"); err != nil {
		return in, err
	}
	if in.reference, err = absPath("reference", false); err != nil {
		return in, err
	}
	if in.sepGitDir, err = absPath("separateGitDir", false); err != nil {
		return in, err
	}
	if in.bare && in.sepGitDir != "" {
		return in, errors.New("the inputs bare and separateGitDir cannot be used together: a bare repo is its own git folder")
	}
	if in.sepGitDir == in.dest && in.dest != "" {
		return in, errors.New("the input separateGitDir must be another folder than dest")
	}
	if u := task.Input("umask"); u != "" {
		if !validUmask.MatchString(u) {
			return in, fmt.Errorf("the input umask %q is not an octal mask such as 0022", u)
		}
		n, _ := strconv.ParseUint(u, 8, 32)
		if n > 0o777 {
			return in, fmt.Errorf("the input umask %q is more than 0777", u)
		}
		in.umask = int(n)
	}
	if in.sshArgs, err = sshArgs(); err != nil {
		return in, err
	}
	if in.exe = task.Input("executable"); in.exe == "" {
		in.exe = "git"
	} else if bad(in.exe) || !filepath.IsAbs(in.exe) && !validExe.MatchString(in.exe) {
		return in, fmt.Errorf("the input executable %q must be an absolute path or a program name", in.exe)
	}
	for _, f := range task.List("gpgAllowlist") {
		f = strings.ToUpper(strings.ReplaceAll(f, " ", ""))
		if !validFpr.MatchString(f) {
			return in, fmt.Errorf("the input gpgAllowlist holds %q, not a key fingerprint in hex", f)
		}
		in.allow = append(in.allow, f)
	}
	if len(in.allow) > 0 && !in.verify {
		return in, errors.New("the input gpgAllowlist needs verifyCommit true")
	}
	if in.archive, err = absPath("archive", false); err != nil {
		return in, err
	}
	if in.archive != "" {
		for ext, f := range formats {
			if strings.HasSuffix(strings.ToLower(in.archive), ext) {
				in.format = f
			}
		}
		if in.format == "" {
			return in, fmt.Errorf("the input archive %s must end in .zip, .tar, .tar.gz or .tgz", in.archive)
		}
		if fi, err := os.Stat(filepath.Dir(in.archive)); err != nil || !fi.IsDir() {
			return in, fmt.Errorf("the input archive: the folder %s does not exist", filepath.Dir(in.archive))
		}
	}
	if in.prefix = task.Input("archivePrefix"); in.prefix != "" {
		if in.archive == "" {
			return in, errors.New("the input archivePrefix needs archive")
		}
		if bad(in.prefix) || strings.HasPrefix(in.prefix, "/") || slices.Contains(strings.Split(in.prefix, "/"), "..") {
			return in, fmt.Errorf("the input archivePrefix %q must be a relative folder name such as app/", in.prefix)
		}
	}
	return in, nil
}

// parseRepo checks repo and takes the credentials out of it, masking them first: a password, or a
// token given alone in an http or https URL. It returns the URL without them, and the user name and
// password for GIT_ASKPASS. Its errors never show the URL, as it may hold a secret parseRepo missed.
func parseRepo(raw string) (repo, user, pass string, err error) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		if bad(raw) {
			return "", "", "", errors.New("the input repo holds a control character")
		}
		if strings.HasPrefix(raw, "/") {
			return raw, "", "", nil
		}
		// A : before the first @, as in user:password@host:path or the typo https:/user:token@host, is a password
		// that would be logged unmasked, as user@host:path holds none.
		if before, _, at := strings.Cut(raw, "@"); at && strings.Contains(before, ":") {
			return "", "", "", errors.New("the input repo looks like it holds a password before an @: give it as an https URL, or use ssh:// for a path with an @")
		}
		if scpLike.MatchString(raw) && !strings.ContainsAny(raw, " \t") {
			return raw, "", "", nil
		}
		return "", "", "", errors.New("the input repo must be a URL, user@host:path or an absolute path")
	}
	auth, path, slash := strings.Cut(rest, "/")
	if slash {
		path = "/" + path
	}
	repo = raw
	web := strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
	if i := strings.LastIndex(auth, "@"); i >= 0 {
		name, pw, hasPw := strings.Cut(auth[:i], ":")
		if hasPw || web {
			if hasPw {
				mask(pw)
				repo = scheme + "://" + name + "@" + auth[i+1:] + path
			} else {
				mask(name) // a token alone, such as https://TOKEN@host/repo.git
				repo = scheme + "://" + auth[i+1:] + path
			}
			user, err = url.PathUnescape(name)
			if err == nil {
				pass, err = url.PathUnescape(pw)
			}
			if err != nil || user == "" {
				return "", "", "", errors.New("the input repo has a user name or password that is empty or not valid URL encoding")
			}
		}
	}
	if bad(repo) || strings.ContainsAny(repo, " \t") {
		return "", "", "", errors.New("the input repo holds a space or a control character")
	}
	u, perr := url.Parse(repo)
	if perr != nil || !slices.Contains(schemes, strings.ToLower(scheme)) || u.Host == "" && !strings.EqualFold(scheme, "file") {
		return "", "", "", errors.New("the input repo is not an http, https, ssh, git or file URL with a host")
	}
	if strings.HasPrefix(u.Hostname(), "-") || strings.HasPrefix(u.User.Username(), "-") {
		return "", "", "", errors.New("the input repo has a host or user name that starts with -")
	}
	return repo, user, pass, nil
}

// mask tells the agent to hide s, as written and URL-decoded, in every later log line.
func mask(s string) {
	if s == "" {
		return
	}
	fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
	if d, err := url.PathUnescape(s); err == nil && d != s && d != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(d))
	}
}

// absPath reads a path input: absolute, without .. and not the root folder.
func absPath(name string, required bool) (string, error) {
	p := task.Input(name)
	if p == "" {
		if required {
			return "", fmt.Errorf("the input %s is required", name)
		}
		return "", nil
	}
	if bad(p) || !filepath.IsAbs(p) || slices.Contains(strings.Split(p, "/"), "..") || filepath.Clean(p) == "/" {
		return "", fmt.Errorf("the input %s %q must be an absolute path, without .., and not /", name, p)
	}
	return filepath.Clean(p), nil
}

// sshArgs reads the ssh inputs into the options the ssh helper passes to ssh.
func sshArgs() ([]string, error) {
	acceptAll, _, err := task.Bool("acceptHostkey")
	if err != nil {
		return nil, err
	}
	acceptNew, _, err := task.Bool("acceptNewhostkey")
	if err != nil {
		return nil, err
	}
	if acceptAll && acceptNew {
		return nil, errors.New("the inputs acceptHostkey and acceptNewhostkey cannot both be true")
	}
	key, err := absPath("keyFile", false)
	if err != nil {
		return nil, err
	}
	if key != "" {
		if fi, err := os.Stat(key); err != nil || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("the input keyFile: %s is not a file", key)
		}
	}
	opts := task.Input("sshOpts")
	if bad(opts) {
		return nil, errors.New("the input sshOpts must be one line")
	}
	extra := strings.Fields(opts)
	if len(extra) > 0 && !strings.HasPrefix(extra[0], "-") {
		return nil, fmt.Errorf("the input sshOpts must start with an option such as -o, not %q", extra[0])
	}
	var a []string
	switch {
	case acceptAll:
		a = append(a, "-o", "StrictHostKeyChecking=no")
	case acceptNew:
		a = append(a, "-o", "StrictHostKeyChecking=accept-new")
	}
	if key != "" {
		a = append(a, "-i", key, "-o", "IdentitiesOnly=yes")
	}
	return append(a, extra...), nil
}

// bad reports a control character, such as a line break or NUL, which no input here may hold.
func bad(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// badRef catches what git refuses in a ref name beyond the characters validRef allows.
func badRef(s string) bool {
	return strings.Contains(s, "..") || strings.Contains(s, "//") || strings.Contains(s, "@{") || strings.Contains(s, "/.") ||
		strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, ".lock")
}

// apply brings dest to the version: a clone when it is missing, else an update.
func apply(r *task.Run, g runner, in inputs, o *outcome) error {
	repo, err := inspect(in)
	if err != nil {
		return err
	}
	t, err := resolve(g, in)
	if err != nil {
		return err
	}
	if !repo {
		return cloneRepo(r, g, in, t, o)
	}
	return updateRepo(r, g, in, t, o)
}

// inspect reports whether dest is a repo of the wanted kind, and fails when it is something else.
func inspect(in inputs) (bool, error) {
	fi, err := os.Stat(in.dest)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the input dest: %w", err)
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("the input dest: %s is a file, not a folder", in.dest)
	}
	_, errGit := os.Lstat(filepath.Join(in.dest, ".git"))
	_, errHead := os.Stat(filepath.Join(in.dest, "HEAD"))
	_, errObj := os.Stat(filepath.Join(in.dest, "objects"))
	work, bare := errGit == nil, errHead == nil && errObj == nil
	switch {
	case work && in.bare:
		return false, fmt.Errorf("%s is a clone with a working tree, but bare is true", in.dest)
	case bare && !work && !in.bare:
		return false, fmt.Errorf("%s is a bare repo, but bare is false", in.dest)
	case work || bare:
		return true, nil
	}
	if entries, err := os.ReadDir(in.dest); err != nil || len(entries) > 0 {
		return false, fmt.Errorf("%s exists and is not a git repo: give an empty or missing folder", in.dest)
	}
	return false, nil
}

// resolve reads the repo's branches and tags and finds the version among them; a version that is
// none of them is taken as a commit id.
func resolve(g runner, in inputs) (target, error) {
	out, _, err := g.read("ls-remote", "--symref", "--", in.repo)
	if err != nil {
		return target{}, fmt.Errorf("cannot read the repo %s: %w", in.repo, err)
	}
	refs, head := map[string]string{}, ""
	for line := range strings.Lines(out) {
		sha, name, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if !ok {
			continue
		}
		if ref, ok := strings.CutPrefix(sha, "ref: "); ok {
			if name == "HEAD" {
				head = strings.TrimPrefix(ref, "refs/heads/")
			}
			continue
		}
		refs[name] = strings.ToLower(sha)
	}
	v := in.version
	if v == "HEAD" {
		switch {
		case head != "":
			v = head
		case refs["HEAD"] != "":
			return target{"sha", "HEAD", refs["HEAD"]}, nil
		default:
			return target{}, fmt.Errorf("the repo %s has no commits", in.repo)
		}
	}
	if sha, ok := refs["refs/heads/"+v]; ok {
		return target{"branch", v, sha}, nil
	}
	if sha, ok := refs["refs/tags/"+v+"^{}"]; ok {
		return target{"tag", v, sha}, nil
	}
	if sha, ok := refs["refs/tags/"+v]; ok {
		return target{"tag", v, sha}, nil
	}
	if validHex.MatchString(v) {
		return target{"sha", v, strings.ToLower(v)}, nil
	}
	return target{}, fmt.Errorf("the input version: %s is not a branch, tag or commit of %s", v, in.repo)
}

func cloneRepo(r *task.Run, g runner, in inputs, t target, o *outcome) error {
	if !in.clone {
		task.Log("%s is not a clone and clone is false: nothing to do", in.dest)
		o.after = t.sha
		return nil
	}
	args := []string{"clone"}
	if in.bare {
		args = append(args, "--bare")
	} else {
		args = append(args, "--no-checkout") // the version is checked out below, after its signature check
	}
	if in.remote != "origin" {
		args = append(args, "--origin", in.remote)
	}
	if in.depth > 0 {
		args = append(args, "--depth", strconv.Itoa(in.depth))
	}
	if in.singleSet {
		args = append(args, map[bool]string{true: "--single-branch", false: "--no-single-branch"}[in.single])
	}
	if t.kind != "sha" {
		args = append(args, "--branch", t.name)
	}
	if in.reference != "" {
		args = append(args, "--reference", in.reference)
	}
	if in.sepGitDir != "" {
		args = append(args, "--separate-git-dir", in.sepGitDir)
	}
	if err := g.change(r, append(args, "--", in.repo, in.dest)...); err != nil {
		return err
	}
	o.after = t.sha
	if in.recursive && !in.bare && r.CheckOnly {
		task.Log("Would also check out its submodules, if it has any (checkOnly)")
	}
	if r.CheckOnly {
		return archive(r, g, in, "")
	}
	if t.kind == "sha" {
		// A shallow clone may not hold the commit; fetch also brings the extra refspec.
		if err := fetch(r, g, in, t); err != nil {
			return err
		}
	} else if in.refspec != "" {
		if err := g.change(r, fetchArgs(in, in.refspec)...); err != nil {
			return err
		}
	}
	return land(r, g, in, t, o, true)
}

func updateRepo(r *task.Run, g runner, in inputs, t target, o *outcome) error {
	if in.sepGitDir != "" {
		dir, _, err := g.read("-C", in.dest, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return err
		}
		if filepath.Clean(strings.TrimSpace(dir)) != in.sepGitDir {
			if err := g.change(r, "-C", in.dest, "init", "--separate-git-dir="+in.sepGitDir); err != nil {
				return err
			}
		}
	}
	before, onBranch := current(g, in, t)
	o.before, o.after = before, before
	have, _, err := g.read("-C", in.dest, "remote", "get-url", "--", in.remote)
	o.urlChanged = strings.TrimSpace(have) != in.repo
	if !in.update {
		task.Log("update is false: %s stays at %s", in.dest, before)
		return nil
	}
	if o.urlChanged {
		verb := "set-url"
		if err != nil {
			verb = "add" // no such remote yet
		}
		if err := g.change(r, "-C", in.dest, "remote", verb, "--", in.remote, in.repo); err != nil {
			return err
		}
	}
	if !in.bare {
		mods, _, err := g.read("-C", in.dest, "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=all")
		if err != nil {
			return err
		}
		if strings.TrimSpace(mods) != "" {
			if !in.force {
				return fmt.Errorf("%s has local changes: commit them, or set force to true to discard them", in.dest)
			}
			if err := g.change(r, "-C", in.dest, "reset", "--hard", "--quiet"); err != nil {
				return err
			}
		}
	}
	if before != "" && strings.HasPrefix(before, t.sha) && (in.bare || t.kind != "branch" || onBranch == t.name) {
		if err := checkSignature(g, in, t, before); err != nil {
			return err
		}
		if err := submodules(r, g, in, false); err != nil {
			return err
		}
		return archive(r, g, in, before)
	}
	o.after = t.sha
	if err := fetch(r, g, in, t); err != nil {
		return err
	}
	if r.CheckOnly {
		if !in.bare { // the fetch may have nothing to get, but the checkout still moves
			r.Change("check out "+t.name+" in "+in.dest, func() error { return nil })
		}
		return archive(r, g, in, "")
	}
	return land(r, g, in, t, o, false)
}

// current is the commit dest is at, and the branch its working tree is on. In a bare repo it is the
// commit of the version's own ref, as a bare repo has no working tree.
func current(g runner, in inputs, t target) (sha, branch string) {
	ref := "HEAD"
	if in.bare {
		ref = map[string]string{"branch": "refs/heads/", "tag": "refs/tags/", "sha": ""}[t.kind] + t.name
	}
	sha = revParse(g, in, ref)
	if !in.bare {
		b, _, _ := g.read("-C", in.dest, "symbolic-ref", "--quiet", "--short", "HEAD")
		branch = strings.TrimSpace(b)
	}
	return sha, branch
}

// revParse is the full commit id of ref in dest, empty when it is not there.
func revParse(g runner, in inputs, ref string) string {
	out, _, err := g.read("-C", in.dest, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// fetchArgs is a fetch from the remote with the depth, of the refspecs given.
func fetchArgs(in inputs, specs ...string) []string {
	args := []string{"-C", in.dest, "fetch", "--quiet"}
	if in.depth > 0 {
		args = append(args, "--depth", strconv.Itoa(in.depth))
	}
	return append(append(args, "--", in.remote), specs...)
}

// fetch gets the version's ref, and for a commit id that is not in dest yet, every branch and tag.
func fetch(r *task.Run, g runner, in inputs, t target) error {
	heads := "refs/remotes/" + in.remote + "/"
	if in.bare {
		heads = "refs/heads/"
	}
	var specs []string
	switch t.kind {
	case "branch":
		specs = []string{"+refs/heads/" + t.name + ":" + heads + t.name}
	case "tag":
		specs = []string{"+refs/tags/" + t.name + ":refs/tags/" + t.name}
	default:
		if revParse(g, in, t.sha) != "" {
			break
		}
		if in.depth > 0 && len(t.sha) >= 40 {
			specs = []string{t.sha} // a shallow fetch of every branch may still miss it
		} else {
			specs = []string{"+refs/heads/*:" + heads + "*", "+refs/tags/*:refs/tags/*"}
		}
	}
	if in.refspec != "" {
		specs = append(specs, in.refspec)
	}
	if len(specs) == 0 {
		return nil
	}
	if err := g.change(r, fetchArgs(in, specs...)...); err != nil {
		return err
	}
	// A commit no branch or tag holds may still be fetched by its full id, where the server allows it.
	if t.kind == "sha" && !r.CheckOnly && revParse(g, in, t.sha) == "" && len(t.sha) >= 40 && in.depth == 0 {
		return g.change(r, fetchArgs(in, t.sha)...)
	}
	return nil
}

// land checks out the fetched version in a working tree, after its signature check.
func land(r *task.Run, g runner, in inputs, t target, o *outcome, fresh bool) error {
	sha := revParse(g, in, t.sha)
	if t.kind != "sha" {
		sha = revParse(g, in, map[string]string{"branch": "refs/remotes/" + in.remote + "/", "tag": "refs/tags/"}[t.kind]+t.name)
		if in.bare && t.kind == "branch" {
			sha = revParse(g, in, "refs/heads/"+t.name)
		}
	}
	if sha == "" {
		return fmt.Errorf("the version %s is not in %s after the fetch", t.name, in.dest)
	}
	if err := checkSignature(g, in, t, sha); err != nil {
		return err
	}
	o.after = sha
	if in.bare {
		return archive(r, g, in, sha)
	}
	args := []string{"-C", in.dest, "checkout", "--quiet"}
	if fresh || in.force {
		args = append(args, "--force")
	}
	if t.kind == "branch" {
		args = append(args, "-B", t.name, "refs/remotes/"+in.remote+"/"+t.name)
	} else {
		args = append(args, "--detach", sha)
	}
	if err := g.change(r, append(args, "--")...); err != nil {
		return err
	}
	if in.diff && o.before != "" && o.before != sha {
		out, _, err := g.read("-C", in.dest, "diff", "--stat", "--summary", o.before, sha)
		if err != nil {
			return err
		}
		task.Log("Changes from %s to %s:", o.before, sha)
		var l task.LineLog
		l.Write([]byte(out))
		l.Flush()
	}
	if err := submodules(r, g, in, true); err != nil {
		return err
	}
	return archive(r, g, in, sha)
}

// checkSignature fails unless the version's tag, or else its commit, has a good signature, made by a
// key of the allowlist when one is given.
func checkSignature(g runner, in inputs, t target, sha string) error {
	if !in.verify {
		return nil
	}
	args := []string{"-C", in.dest, "verify-commit", "--raw", "--", sha}
	what := "commit " + sha
	if t.kind == "tag" {
		args = []string{"-C", in.dest, "verify-tag", "--raw", "--", t.name}
		what = "tag " + t.name
	}
	_, status, err := g.read(args...)
	if err != nil {
		return fmt.Errorf("the %s has no good signature: %w", what, err)
	}
	if len(in.allow) == 0 {
		return nil
	}
	for line := range strings.Lines(status) {
		// [GNUPG:] VALIDSIG <signing key fingerprint> ... <primary key fingerprint>
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "[GNUPG:]" && f[1] == "VALIDSIG" &&
			(slices.Contains(in.allow, strings.ToUpper(f[2])) || slices.Contains(in.allow, strings.ToUpper(f[len(f)-1]))) {
			return nil
		}
	}
	return fmt.Errorf("the %s is not signed by a key of gpgAllowlist", what)
}

// submodules checks out the submodules at the commits the repo records, or with trackSubmodules
// at the latest commit of their branches.
func submodules(r *task.Run, g runner, in inputs, moved bool) error {
	if in.bare || !in.recursive {
		return nil
	}
	if _, err := os.Stat(filepath.Join(in.dest, ".gitmodules")); err != nil {
		return nil
	}
	status := func() (string, error) {
		out, _, err := g.read("-C", in.dest, "submodule", "status", "--recursive")
		return out, err
	}
	before, err := status()
	if err != nil {
		return err
	}
	need := moved
	for line := range strings.Lines(before) {
		// - not checked out, + at another commit than recorded, U in a merge conflict
		if strings.HasPrefix(line, "-") || !in.track && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "U")) {
			need = true
		}
	}
	if moved {
		if err := g.change(r, "-C", in.dest, "submodule", "sync", "--quiet", "--recursive"); err != nil {
			return err
		}
	}
	if !in.track {
		if !need {
			return nil
		}
		return g.change(r, "-C", in.dest, "submodule", "update", "--init", "--recursive", "--quiet")
	}
	if r.CheckOnly {
		// shortcut: checkOnly does not fetch the submodules' remotes, so it cannot see new commits there.
		task.Log("checkOnly does not fetch the submodules, so it cannot tell whether trackSubmodules would move them")
		if need {
			return g.change(r, "-C", in.dest, "submodule", "update", "--init", "--recursive", "--remote", "--quiet")
		}
		return nil
	}
	// Run as a read, then counted as a change only when a submodule moved, so a second run is no change.
	if _, _, err := g.read("-C", in.dest, "submodule", "update", "--init", "--recursive", "--remote", "--quiet"); err != nil {
		return fmt.Errorf("git submodule update --remote: %w", err)
	}
	after, err := status()
	if err != nil {
		return err
	}
	if after != before || need {
		return r.Change("move the submodules to the latest commit of their branches", func() error { return nil })
	}
	return nil
}

// archive writes the version as a zip or tar file, only when the file would differ. sha is empty when
// the commit is not in dest yet (checkOnly).
func archive(r *task.Run, g runner, in inputs, sha string) error {
	if in.archive == "" {
		return nil
	}
	if sha == "" {
		return r.Change("write the archive "+in.archive, func() error { return nil })
	}
	dir := filepath.Dir(in.archive)
	if r.CheckOnly {
		dir = "" // the system temp folder, so checkOnly leaves the archive's folder as it is
	}
	tmp, err := os.CreateTemp(dir, ".mz-git-archive-*")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	args := []string{"-C", in.dest, "archive", "--format=" + in.format, "--output=" + tmp.Name()}
	if in.prefix != "" {
		args = append(args, "--prefix="+in.prefix)
	}
	if _, _, err := g.read(append(args, sha)...); err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	built, err := os.ReadFile(tmp.Name())
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(in.archive); err == nil && bytes.Equal(old, built) {
		return nil
	}
	return r.Change("write the archive "+in.archive, func() error {
		if err := os.Chmod(tmp.Name(), 0o644); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), in.archive)
	})
}
