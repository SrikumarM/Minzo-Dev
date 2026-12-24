// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// Faked by the tests.
var (
	lookupUser = user.Lookup
	chown      = os.Chown
	write      = textfile.Write
	salt       = func(b []byte) { rand.Read(b) }
)

var keyTypes = []string{
	"ssh-ed25519", "ssh-rsa", "ssh-dss", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521",
	"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com",
}

var (
	labelRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,62})$`)
	userRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}\$?$`)
)

// target is the file to change and, for a user's own file, who must own what the task creates.
type target struct {
	path, user string
	uid, gid   int // -1 for a path given as is
}

func run(r *task.Run) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	host, err := normHost(name)
	if err != nil {
		return fmt.Errorf("the input name %q is not a host name, an IP address or [host]:port: %w", name, err)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	typ, blob, err := parseKey(task.Input("key"), host)
	if err != nil {
		return err
	}
	if state == "present" && typ == "" {
		return errors.New("the input key is required when the state is present")
	}
	hashHost, _, err := task.Bool("hashHost")
	if err != nil {
		return err
	}
	t, err := findTarget()
	if err != nil {
		return err
	}

	needDir, err := t.check()
	if err != nil {
		return err
	}
	d, err := textfile.Read(t.path)
	if err != nil {
		return rights(err)
	}
	lines, what := update(d.Lines, host, state == "present", typ, blob, hashHost)
	if slices.Equal(lines, d.Lines) {
		return nil
	}
	created := !d.Exists
	d.Lines = lines
	verb := "update "
	if created {
		verb = "create "
	}
	return r.Change(verb+t.path+": "+strings.Join(what, ", "), func() error {
		if needDir {
			dir := filepath.Dir(t.path)
			if err := os.Mkdir(dir, 0o700); err != nil {
				return rights(err)
			}
			if err := os.Chmod(dir, 0o700); err != nil { // the umask may have taken bits
				return err
			}
			if err := chown(dir, t.uid, t.gid); err != nil {
				return rights(err)
			}
		}
		if err := write(t.path, d.Bytes()); err != nil {
			return rights(err)
		}
		if created && t.uid >= 0 {
			return rights(chown(t.path, t.uid, t.gid))
		}
		return nil
	})
}

// rights explains a permission error; nil stays nil.
func rights(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (this needs root, or an agent running as the file's owner)", err)
	}
	return err
}

// findTarget reads user and path: the path as given, or <home>/.ssh/known_hosts of the user (root when both are empty).
func findTarget() (target, error) {
	name, path := task.Input("user"), task.Input("path")
	if name != "" && path != "" {
		return target{}, errors.New("the inputs user and path cannot both be set: give the user, or the path of the file")
	}
	if path != "" {
		if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
			return target{}, fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
		}
		return target{path: path, uid: -1, gid: -1}, nil
	}
	if name == "" {
		name = "root"
	}
	if !userRe.MatchString(name) {
		return target{}, fmt.Errorf("the input user %q is not a valid user name", name)
	}
	// shortcut: os/user without cgo reads /etc/passwd only, so LDAP or SSSD users need the path input.
	u, err := lookupUser(name)
	if err != nil {
		return target{}, fmt.Errorf("the input user %q is not a user on this machine", name)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || !filepath.IsAbs(u.HomeDir) {
		return target{}, fmt.Errorf("the user %q has no usable id or home folder (%q)", name, u.HomeDir)
	}
	return target{path: filepath.Join(u.HomeDir, ".ssh", "known_hosts"), user: name, uid: uid, gid: gid}, nil
}

// check makes sure the file is a regular file, or missing in a folder that exists; needDir is a missing ~/.ssh.
// A user's .ssh and known_hosts must not be links: the agent may run as root, and a link would let
// the user point the write at any file of the machine.
func (t target) check() (needDir bool, err error) {
	stat := os.Stat
	if t.user != "" {
		stat = os.Lstat
	}
	dir := filepath.Dir(t.path)
	fi, err := stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist) && t.user != "":
		if _, err := os.Stat(filepath.Dir(dir)); err != nil {
			return false, fmt.Errorf("the home folder of %s cannot be used: %w", t.user, rights(err))
		}
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("the folder of the input path %s does not exist", t.path)
	case err != nil:
		return false, rights(err)
	case !fi.IsDir():
		return false, fmt.Errorf("%s is not a folder", dir)
	}
	fi, err = stat(t.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, rights(err)
	case !fi.Mode().IsRegular():
		return false, fmt.Errorf("%s is not a regular file (a folder, a link or a device)", t.path)
	}
	return false, nil
}

// normHost gives the host as known_hosts holds it: lower case, an IP address in its short form,
// [host]:port for a port other than 22 and the bare host for 22, as ssh looks it up.
func normHost(s string) (string, error) {
	if !strings.HasPrefix(s, "[") {
		return normBare(s)
	}
	h, p, err := net.SplitHostPort(s)
	if err != nil || s != "["+h+"]:"+p {
		return "", errors.New("write a port as [host]:port")
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != p {
		return "", fmt.Errorf("the port %q is not a number from 1 to 65535", p)
	}
	if h, err = normBare(h); err != nil {
		return "", err
	}
	if port == 22 {
		return h, nil
	}
	return "[" + h + "]:" + p, nil
}

func normBare(s string) (string, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Zone() != "" {
			return "", errors.New("an address with a zone cannot be used")
		}
		return a.String(), nil
	}
	s = strings.ToLower(s)
	if len(s) == 0 || len(s) > 253 {
		return "", errors.New("a host name has 1 to 253 characters")
	}
	for _, l := range strings.Split(s, ".") {
		if !labelRe.MatchString(l) {
			return "", fmt.Errorf("the part %q may hold only letters, digits, - and _, not start with -, and have at most 63 characters", l)
		}
	}
	return s, nil
}

// parseKey reads the key input: "<type> <base64> [comment]" or "<hosts> <type> <base64> [comment]",
// where hosts must list host. It gives "" for an empty input. A comment is not kept.
func parseKey(s, host string) (typ, blob string, err error) {
	if s == "" {
		return "", "", nil
	}
	if len(s) > 16384 {
		return "", "", errors.New("the input key is longer than 16384 characters")
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", "", errors.New("the input key must be one line, without a line break")
	}
	f := strings.Fields(s)
	if len(f) == 0 {
		return "", "", errors.New("the input key holds only spaces")
	}
	if strings.HasPrefix(f[0], "@") {
		return "", "", fmt.Errorf("the input key starts with the marker %q, which this task does not write", f[0])
	}
	if !slices.Contains(keyTypes, f[0]) {
		if len(f) < 3 {
			return "", "", fmt.Errorf("the input key %q is not a known_hosts line: %q is not a key type (%s)", short(s), short(f[0]), strings.Join(keyTypes, ", "))
		}
		if !slices.ContainsFunc(strings.Split(f[0], ","), func(h string) bool { return matches(h, host) }) {
			return "", "", fmt.Errorf("the input key is for %q, not for the input name %s", short(f[0]), host)
		}
		f = f[1:]
	}
	if len(f) < 2 {
		return "", "", errors.New("the input key has a type but no key data")
	}
	typ, blob = f[0], f[1]
	if !slices.Contains(keyTypes, typ) {
		return "", "", fmt.Errorf("the input key has the type %q, not one of %s", short(typ), strings.Join(keyTypes, ", "))
	}
	data, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", "", fmt.Errorf("the input key data is not valid base64: %w", err)
	}
	if len(data) < 4 || uint64(binary.BigEndian.Uint32(data)) > uint64(len(data)-4) || string(data[4:4+binary.BigEndian.Uint32(data)]) != typ {
		return "", "", fmt.Errorf("the input key data is not a %s key", typ)
	}
	return typ, blob, nil
}

func short(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// matches reports whether a host pattern of a known_hosts line is exactly host: the same name,
// or a |1|salt|hash entry of it. Wildcards and negations are never matched.
func matches(pattern, host string) bool {
	if rest, ok := strings.CutPrefix(pattern, "|1|"); ok {
		s, h, ok := strings.Cut(rest, "|")
		saltB, err1 := base64.StdEncoding.DecodeString(s)
		hashB, err2 := base64.StdEncoding.DecodeString(h)
		return ok && err1 == nil && err2 == nil && hmac.Equal(hashB, hostHash(saltB, host))
	}
	if strings.EqualFold(pattern, host) {
		return true
	}
	n, err := normHost(pattern)
	return err == nil && n == host
}

func hostHash(salt []byte, host string) []byte {
	m := hmac.New(sha1.New, salt)
	m.Write([]byte(host))
	return m.Sum(nil)
}

// hashed is host as a new |1|salt|hash entry.
func hashed(host string) string {
	s := make([]byte, sha1.Size)
	salt(s)
	return "|1|" + base64.StdEncoding.EncodeToString(s) + "|" + base64.StdEncoding.EncodeToString(hostHash(s, host))
}

// update gives the lines with the host's entries changed, and what changed. Present keeps one entry
// of the key and drops the host from other entries of the same type; absent drops the host from every
// entry. A line keeps its other hosts. Comments, blank lines and @ marker lines stay as they are.
func update(lines []string, host string, present bool, typ, blob string, hashHost bool) ([]string, []string) {
	var out, what []string
	found, at, dropped := false, -1, 0
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 3 || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "@") {
			out = append(out, line)
			continue
		}
		var keep []string
		hit := false
		for _, h := range strings.Split(f[0], ",") {
			switch {
			case !matches(h, host), present && f[1] != typ:
				keep = append(keep, h)
			case present && f[2] == blob && !found && (!hashHost || strings.HasPrefix(h, "|1|")):
				found = true
				keep = append(keep, h)
			default:
				hit = true
			}
		}
		if !hit {
			out = append(out, line)
			continue
		}
		dropped++
		if at < 0 {
			at = len(out)
		}
		if len(keep) > 0 {
			i := strings.Index(line, f[0])
			out = append(out, line[:i]+strings.Join(keep, ",")+line[i+len(f[0]):])
		}
	}
	if dropped > 0 {
		what = append(what, fmt.Sprintf("remove %s from %d line(s)", host, dropped))
	}
	if present && !found {
		h := host
		if hashHost {
			h = hashed(host)
		}
		if at < 0 {
			at = len(out)
		}
		out = slices.Insert(out, at, h+" "+typ+" "+blob)
		what = append(what, fmt.Sprintf("add the %s key of %s", typ, host))
	}
	return out, what
}
