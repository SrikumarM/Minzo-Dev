// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// key is one primary key of a keyring: its fingerprint, and the ids and fingerprints of it and its subkeys.
type key struct {
	fpr  string
	ids  []string // 16 hex digits each, primary first
	fprs []string // primary first
}

// keyTool is what the task needs from gpg; tests pass a fake.
type keyTool interface {
	// keys lists the public keys in a keyring or key file.
	keys(data []byte) ([]key, error)
	// merge makes one keyring of the keys keep (fingerprints) found in parts.
	merge(parts [][]byte, keep []string, armor bool) ([]byte, error)
	// recv gets the key id from a key server, as a binary keyring.
	recv(server, id string) ([]byte, error)
}

type system struct {
	gpg   keyTool
	fetch func(url string, insecure bool) ([]byte, error)
	root  func() bool
}

// The keyrings apt trusts for every source; tests change them.
var (
	trustedFile = "/etc/apt/trusted.gpg"
	trustedDir  = "/etc/apt/trusted.gpg.d"
)

// maxKey is the most bytes a key file or download may have.
const maxKey = 1 << 20

var errNoRoot = errors.New("needs root: run the agent as root")

var (
	validID       = regexp.MustCompile(`^(0[xX])?([0-9A-Fa-f]{8}|[0-9A-Fa-f]{16}|[0-9A-Fa-f]{40}|[0-9A-Fa-f]{64})$`)
	validServer   = regexp.MustCompile(`^((hkps?|https?|ldap)://)?[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?(:[0-9]{1,5})?/?$`)
	armorStart    = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	keyringSuffix = []string{".gpg", ".pgp", ".asc"}
)

type inputs struct {
	id, url, data, file, keyserver, keyring, state string

	insecure bool
}

func read() (inputs, error) {
	var in inputs
	var err error
	if in.state, err = task.Choice("state", "present", "absent"); err != nil {
		return in, err
	}
	if in.state == "" {
		in.state = "present"
	}
	if id := task.Input("id"); id != "" {
		if !validID.MatchString(id) {
			return in, fmt.Errorf("the input id %q is not a key id: give 8, 16, 40 or 64 hex digits, with or without 0x", id)
		}
		in.id = strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(id, "0x"), "0X"))
	}
	if in.url = task.Input("url"); in.url != "" {
		u, err := url.Parse(in.url)
		if err != nil || u.Scheme != "https" || u.Host == "" || strings.ContainsFunc(in.url, badRune) {
			return in, fmt.Errorf("the input url %q is not an https URL: a key fetched without TLS could be swapped on the way", in.url)
		}
	}
	if in.data = task.Input("data"); in.data != "" && !strings.HasPrefix(in.data, armorStart) {
		return in, fmt.Errorf("the input data is not an armored public key: it must start with %s", armorStart)
	}
	if in.file = task.Input("file"); in.file != "" {
		if err := checkPath("file", in.file); err != nil {
			return in, err
		}
	}
	if in.keyserver = task.Input("keyserver"); in.keyserver != "" && !validServer.MatchString(in.keyserver) {
		return in, fmt.Errorf("the input keyserver %q is not a host name or a hkp, hkps, http, https or ldap URL", in.keyserver)
	}
	if in.keyring = task.Input("keyring"); in.keyring != "" {
		if err := checkPath("keyring", in.keyring); err != nil {
			return in, err
		}
		if !slices.Contains(keyringSuffix, filepath.Ext(in.keyring)) {
			return in, fmt.Errorf("the input keyring %q must end in .gpg, .pgp or .asc", in.keyring)
		}
	}
	validate, set, err := task.Bool("validateCerts")
	if err != nil {
		return in, err
	}
	in.insecure = set && !validate

	var sources []string
	for _, s := range [][2]string{{"url", in.url}, {"data", in.data}, {"file", in.file}, {"keyserver", in.keyserver}} {
		if s[1] != "" {
			sources = append(sources, s[0])
		}
	}
	switch {
	case in.state == "absent" && in.id == "":
		return in, errors.New("the input id is required for state absent")
	case in.state == "absent" && len(sources) > 0:
		return in, fmt.Errorf("state absent takes only id and keyring, not %s", strings.Join(sources, ", "))
	case in.state == "present" && len(sources) == 0:
		return in, errors.New("state present needs one of the inputs url, data, file and keyserver")
	case len(sources) > 1:
		return in, fmt.Errorf("give only one of the inputs %s", strings.Join(sources, ", "))
	case in.keyserver != "" && in.id == "":
		return in, errors.New("the input id is required with keyserver")
	}
	return in, nil
}

// badRune is a control character or a space, which no URL or path here may hold.
func badRune(r rune) bool { return r < 0x20 || r == 0x7f || r == ' ' }

func checkPath(name, p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("the input %s %q must be an absolute, clean path to a file", name, p)
	}
	return nil
}

func run(r *task.Run, s system) error {
	in, err := read()
	if err != nil {
		return err
	}
	if in.state == "absent" {
		return remove(r, s, in)
	}
	return add(r, s, in)
}

// matches says whether id (upper case hex) names k or one of its subkeys.
func matches(k key, id string) bool {
	if len(id) > 16 {
		return slices.Contains(k.fprs, id)
	}
	return slices.ContainsFunc(k.ids, func(kid string) bool { return strings.HasSuffix(kid, id) })
}

// targets are the keyrings to look in: the keyring input, else every keyring apt trusts. Only existing files.
func targets(in inputs) ([]string, error) {
	if in.keyring != "" {
		if _, err := os.Stat(in.keyring); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return []string{in.keyring}, nil
	}
	var out []string
	if _, err := os.Stat(trustedFile); err == nil {
		out = append(out, trustedFile)
	}
	for _, ext := range keyringSuffix {
		m, err := filepath.Glob(filepath.Join(trustedDir, "*"+ext))
		if err != nil {
			return nil, err
		}
		out = append(out, m...)
	}
	slices.Sort(out)
	return out, nil
}

// readKeys reads the keys of a keyring file. Without the keyring input a file gpg cannot read is skipped with a
// warning, as it is not ours to change.
func readKeys(s system, in inputs, file string) ([]key, []byte, error) {
	data, err := readFile(file)
	if err == nil {
		var ks []key
		if ks, err = s.gpg.keys(data); err == nil {
			return ks, data, nil
		}
	}
	if in.keyring != "" || errors.Is(err, errNoGPG) {
		return nil, nil, fmt.Errorf("the keyring %s: %w", file, err)
	}
	task.Warning(fmt.Sprintf("skipping the keyring %s: %v", file, err))
	return nil, nil, nil
}

func readFile(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	} else if fi.Size() > maxKey {
		return nil, fmt.Errorf("%s is larger than %d bytes", p, maxKey)
	}
	return os.ReadFile(p)
}

func fprsOf(ks []key) []string {
	var out []string
	for _, k := range ks {
		out = append(out, k.fpr)
	}
	return out
}

func add(r *task.Run, s system, in inputs) error {
	files, err := targets(in)
	if err != nil {
		return err
	}
	have := map[string][]string{} // fingerprint -> files holding it
	for _, f := range files {
		ks, _, err := readKeys(s, in, f)
		if err != nil {
			return err
		}
		for _, k := range ks {
			if in.id != "" && matches(k, in.id) {
				task.Log("The key %s is already in %s", k.fpr, f)
				setOutputs([]string{k.fpr}, []string{f})
				return nil
			}
			have[k.fpr] = append(have[k.fpr], f)
		}
	}

	material, from, err := fetchKey(s, in)
	if err != nil {
		return err
	}
	ks, err := s.gpg.keys(material)
	if err != nil {
		return fmt.Errorf("the key from %s: %w", from, err)
	}
	if in.id != "" {
		ks = slices.DeleteFunc(ks, func(k key) bool { return !matches(k, in.id) })
		if len(ks) == 0 {
			return fmt.Errorf("the key from %s does not hold the id %s", from, in.id)
		}
	}
	if len(ks) == 0 {
		return fmt.Errorf("%s holds no public key", from)
	}
	want := fprsOf(ks)
	var missing, holders []string
	for _, f := range want {
		if len(have[f]) == 0 {
			missing = append(missing, f)
		} else {
			holders = append(holders, have[f]...)
		}
	}
	if len(missing) == 0 {
		task.Log("The key %s is already trusted", strings.Join(want, ", "))
		setOutputs(want, uniq(holders))
		return nil
	}

	target := in.keyring
	if target == "" {
		target = filepath.Join(trustedDir, ks[0].ids[0]+".gpg")
	}
	if !r.CheckOnly && !s.root() {
		return errNoRoot
	}
	var parts [][]byte
	keep := missing
	if _, err := os.Lstat(target); err == nil {
		old, oldData, err := readKeys(s, inputs{keyring: target}, target)
		if err != nil {
			return err
		}
		parts = append(parts, oldData)
		keep = append(fprsOf(old), missing...)
	}
	parts = append(parts, material)
	err = r.Change(fmt.Sprintf("add the key %s to %s", strings.Join(missing, ", "), target), func() error {
		out, err := s.gpg.merge(parts, keep, filepath.Ext(target) == ".asc")
		if err != nil {
			return err
		}
		return writeFile(target, out)
	})
	setOutputs(want, uniq(append(holders, target)))
	return err
}

// fetchKey gets the key from the one source given and says where it came from.
func fetchKey(s system, in inputs) ([]byte, string, error) {
	switch {
	case in.data != "":
		return []byte(in.data + "\n"), "the input data", nil
	case in.file != "":
		b, err := readFile(in.file)
		if err != nil {
			return nil, "", fmt.Errorf("the input file: %w", err)
		}
		return b, in.file, nil
	case in.url != "":
		task.Log("Downloading the key from %s", in.url)
		b, err := s.fetch(in.url, in.insecure)
		return b, in.url, err
	default:
		task.Log("Looking up %s on %s", in.id, in.keyserver)
		b, err := s.gpg.recv(in.keyserver, in.id)
		return b, in.keyserver, err
	}
}

func remove(r *task.Run, s system, in inputs) error {
	files, err := targets(in)
	if err != nil {
		return err
	}
	var gone, from []string
	for _, f := range files {
		ks, data, err := readKeys(s, in, f)
		if err != nil {
			return err
		}
		var drop, keep []string
		for _, k := range ks {
			if matches(k, in.id) {
				drop = append(drop, k.fpr)
			} else {
				keep = append(keep, k.fpr)
			}
		}
		if len(drop) == 0 {
			continue
		}
		if !r.CheckOnly && !s.root() {
			return errNoRoot
		}
		gone, from = append(gone, drop...), append(from, f)
		what := fmt.Sprintf("remove the key %s from %s", strings.Join(drop, ", "), f)
		if len(keep) == 0 {
			what = fmt.Sprintf("delete %s, which holds only the key %s", f, strings.Join(drop, ", "))
		}
		err = r.Change(what, func() error {
			if len(keep) == 0 {
				return os.Remove(f)
			}
			out, err := s.gpg.merge([][]byte{data}, keep, filepath.Ext(f) == ".asc")
			if err != nil {
				return err
			}
			return writeFile(f, out)
		})
		if err != nil {
			setOutputs(uniq(gone), from)
			return err
		}
	}
	if len(gone) == 0 {
		task.Log("No keyring holds the key %s", in.id)
	}
	setOutputs(uniq(gone), from)
	return nil
}

func setOutputs(fprs, files []string) {
	task.SetOutput("fingerprint", strings.Join(fprs, ","))
	task.SetOutput("keyring", strings.Join(files, ","))
}

func uniq(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return slices.Compact(s)
}

// writeFile replaces p with data through a temporary file in the same folder; a new file is 0644, so apt can
// read it, an old one keeps its mode. A link is replaced by a file.
func writeFile(p string, data []byte) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".mz-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
