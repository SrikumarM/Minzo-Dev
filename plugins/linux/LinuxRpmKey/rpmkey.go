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

// key is one primary key of a key file: its fingerprint and id, and the fingerprints of it and its subkeys.
type key struct {
	fpr, id string
	fprs    []string // primary first
}

type system struct {
	rpm   func(args ...string) (string, error) // stdout, also on a failure
	keys  func(path string) ([]key, error)     // the public keys in a key file, read by gpg
	fetch func(url string, insecure bool) ([]byte, error)
	root  func() bool
}

// maxKey is the most bytes a key file or download may have.
const maxKey = 1 << 20

var errNoRoot = errors.New("needs root: run the agent as root")

var (
	validID  = regexp.MustCompile(`^(0[xX])?([0-9A-Fa-f]{8}|[0-9A-Fa-f]{16}|[0-9A-Fa-f]{40}|[0-9A-Fa-f]{64})$`)
	validFpr = regexp.MustCompile(`^([0-9A-F]{40}|[0-9A-F]{64})$`)
	// installedKey is one line of the rpm query: the key's id (or fingerprint) and its creation time, in hex.
	installedKey = regexp.MustCompile(`^[0-9a-fA-F]{8,64}-[0-9a-fA-F]{1,16}$`)
)

type inputs struct {
	url, file, id, state string
	insecure             bool
	fprs                 []string
}

func read() (inputs, error) {
	var in inputs
	k, err := task.Required("key")
	if err != nil {
		return in, err
	}
	switch {
	case strings.HasPrefix(k, "http://"):
		return in, fmt.Errorf("the input key %q is an http URL: give an https URL, as a key fetched without TLS could be swapped on the way", k)
	case strings.HasPrefix(k, "https://"):
		u, err := url.Parse(k)
		if err != nil || u.Host == "" || strings.ContainsFunc(k, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
			return in, fmt.Errorf("the input key %q is not a valid https URL", k)
		}
		in.url = k
	case strings.HasPrefix(k, "/"):
		if filepath.Clean(k) != k || k == "/" || strings.ContainsFunc(k, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return in, fmt.Errorf("the input key %q must be an absolute, clean path to a key file", k)
		}
		in.file = k
	case validID.MatchString(k):
		in.id = strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(k, "0x"), "0X"))
	default:
		return in, fmt.Errorf("the input key %q is not an https URL, an absolute file path or a key id of 8, 16, 40 or 64 hex digits", k)
	}
	if in.state, err = task.Choice("state", "present", "absent"); err != nil {
		return in, err
	}
	if in.state == "" {
		in.state = "present"
	}
	validate, set, err := task.Bool("validateCerts")
	if err != nil {
		return in, err
	}
	in.insecure = set && !validate
	for _, f := range task.List("fingerprint") {
		n := strings.ToUpper(strings.ReplaceAll(f, " ", ""))
		if !validFpr.MatchString(n) {
			return in, fmt.Errorf("the input fingerprint %q is not a fingerprint of 40 or 64 hex digits", f)
		}
		in.fprs = append(in.fprs, n)
	}
	if len(in.fprs) > 0 && in.id != "" {
		return in, errors.New("the input fingerprint needs a key URL or file, not a key id")
	}
	return in, nil
}

func run(r *task.Run, s system) error {
	in, err := read()
	if err != nil {
		return err
	}
	have, err := installed(s)
	if err != nil {
		return err
	}
	if in.id != "" {
		return byID(r, s, in, have)
	}

	path := in.file
	if in.url != "" {
		task.Log("Downloading the key from %s", in.url)
		b, err := s.fetch(in.url, in.insecure)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp("", "mz-rpmkey-*.asc")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(b)
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		path = f.Name()
	} else if err := checkFile(path); err != nil {
		return err
	}
	from := in.url + in.file
	ks, err := s.keys(path)
	if err != nil {
		return fmt.Errorf("the key from %s: %w", from, err)
	}
	if len(ks) == 0 {
		return fmt.Errorf("%s holds no public key", from)
	}
	var all, primaries []string
	for _, k := range ks {
		all = append(all, k.fprs...)
		primaries = append(primaries, k.fpr)
	}
	for _, f := range in.fprs {
		if !slices.Contains(all, f) {
			return fmt.Errorf("the key from %s has the fingerprints %s, not %s", from, strings.Join(all, ", "), f)
		}
	}
	task.SetOutput("fingerprint", strings.Join(primaries, ","))

	if in.state == "absent" {
		var drop []string
		for _, h := range have {
			if slices.ContainsFunc(ks, func(k key) bool { return holds(k, h) }) {
				drop = append(drop, h)
			}
		}
		return erase(r, s, drop, strings.Join(primaries, ", "))
	}
	var missing []string
	for _, k := range ks {
		if !slices.ContainsFunc(have, func(h string) bool { return holds(k, h) }) {
			missing = append(missing, k.fpr)
		}
	}
	if len(missing) == 0 {
		task.Log("The rpm database has the key %s", strings.Join(primaries, ", "))
		return nil
	}
	if !r.CheckOnly && !s.root() {
		return errNoRoot
	}
	return r.Change(fmt.Sprintf("import the key %s from %s", strings.Join(missing, ", "), from), func() error {
		_, err := s.rpm("--import", "--", path)
		return err
	})
}

// byID handles a key given by its id, which must already be in the rpm database for state present.
func byID(r *task.Run, s system, in inputs, have []string) error {
	var match []string
	for _, h := range have {
		v, _, _ := strings.Cut(h, "-")
		a, b := strings.ToUpper(v), in.id
		if len(a) < len(b) {
			a, b = b, a
		}
		if strings.HasSuffix(a, b) {
			match = append(match, h)
		}
	}
	if in.state == "present" {
		if len(match) == 0 {
			return fmt.Errorf("the rpm database has no key %s: give its URL or file to import it", in.id)
		}
		task.Log("The rpm database has the key %s (gpg-pubkey-%s)", in.id, strings.Join(match, ", gpg-pubkey-"))
		return nil
	}
	return erase(r, s, match, in.id)
}

// holds says whether the installed entry h ("<id>-<time>") is the key k.
func holds(k key, h string) bool {
	v, _, _ := strings.Cut(h, "-")
	v = strings.ToUpper(v)
	return strings.HasSuffix(k.fpr, v) || strings.HasSuffix(k.id, v)
}

// erase removes the installed entries drop (each "<id>-<time>").
func erase(r *task.Run, s system, drop []string, name string) error {
	if len(drop) == 0 {
		task.Log("The rpm database has no key %s", name)
		return nil
	}
	if !r.CheckOnly && !s.root() {
		return errNoRoot
	}
	for _, h := range drop {
		if err := r.Change("remove the key gpg-pubkey-"+h, func() error {
			_, err := s.rpm("-e", "--allmatches", "--", "gpg-pubkey-"+h)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// installed lists the keys in the rpm database as "<id>-<time>", in lower case as rpm writes them.
func installed(s system) ([]string, error) {
	out, err := s.rpm("-q", "gpg-pubkey", "--qf", "%{VERSION}-%{RELEASE}\n")
	if err != nil {
		if strings.Contains(out, "is not installed") {
			return nil, nil
		}
		return nil, err
	}
	var have []string
	for line := range strings.Lines(out) {
		if l := strings.TrimSpace(line); installedKey.MatchString(l) {
			have = append(have, strings.ToLower(l))
		}
	}
	return have, nil
}

func checkFile(p string) error {
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return fmt.Errorf("the input key: %w", err)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("the input key %s is not a regular file", p)
	case fi.Size() > maxKey:
		return fmt.Errorf("the input key %s is larger than %d bytes", p, maxKey)
	}
	return nil
}
