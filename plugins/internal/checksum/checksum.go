// SPDX-License-Identifier: Apache-2.0

// Package checksum hashes files and reads checksum inputs: "<algo>:<hex>", "<algo>:<url>" or a bare hex
// whose algorithm comes from a separate input.
package checksum

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strings"
)

// Algos are the algorithm names this package knows, in the order error messages list them.
var Algos = []string{"md5", "sha1", "sha224", "sha256", "sha384", "sha512"}

var news = map[string]func() hash.Hash{
	"md5": md5.New, "sha1": sha1.New, "sha224": sha256.New224,
	"sha256": sha256.New, "sha384": sha512.New384, "sha512": sha512.New,
}

// Checksum is an expected file checksum: a name from Algos and its value as lowercase hex.
type Checksum struct {
	Algo string // a name from Algos
	Hex  string // the expected value, lowercase hex
}

// New returns a fresh hash for algo, or an error that lists the known algorithms.
func New(algo string) (hash.Hash, error) {
	if f, ok := news[algo]; ok {
		return f(), nil
	}
	return nil, fmt.Errorf("unknown checksum algorithm %q; use %s", algo, strings.Join(Algos, ", "))
}

// Sum reads r to the end and returns its algo hash as lowercase hex. Callers that need a size limit wrap r.
func Sum(algo string, r io.Reader) (string, error) {
	h, err := New(algo)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify hashes the file at path and returns an error when it does not match c. Case is ignored.
func Verify(path string, c Checksum) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s for the checksum: %w", path, err)
	}
	defer f.Close()
	got, err := Sum(c.Algo, f)
	if err != nil {
		return fmt.Errorf("checksum of %s: %w", path, err)
	}
	if !strings.EqualFold(got, c.Hex) {
		return fmt.Errorf("the %s checksum of %s is %s, but %s was expected", c.Algo, path, got, strings.ToLower(c.Hex))
	}
	return nil
}

// Parse reads a checksum input. value is "<algo>:<hex>", "<algo>:<url>", a bare hex or a bare URL;
// a prefix in value wins over algo, which is only used when value has none. A URL is read through
// fetch and the line for name is picked with ParseList. name is the file name the checksum file lists,
// normally the last path segment of the download URL without its query, not the local destination path.
// fetch may be nil where URLs are not allowed.
func Parse(value, algo, name string, fetch func(url string) ([]byte, error)) (Checksum, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return Checksum{}, errors.New("the checksum is empty")
	}
	// "https://..." has no algo prefix; anything else before the first colon is one.
	if p, rest, ok := strings.Cut(v, ":"); ok && !strings.HasPrefix(rest, "//") {
		algo, v = p, strings.TrimSpace(rest)
	}
	algo = strings.ToLower(strings.TrimSpace(algo))
	if algo == "" {
		return Checksum{}, errors.New("the checksum has no algorithm: write it as <algo>:<value> or set the algorithm")
	}
	if _, err := New(algo); err != nil {
		return Checksum{}, err
	}
	if strings.Contains(v, "://") {
		if fetch == nil {
			return Checksum{}, errors.New("a checksum URL is not supported here; give the checksum as <algo>:<hex>")
		}
		body, err := fetch(v)
		if err != nil {
			return Checksum{}, fmt.Errorf("fetch the %s checksum file: %w", algo, err)
		}
		h, err := ParseList(body, algo, name)
		if err != nil {
			return Checksum{}, err
		}
		return Checksum{algo, h}, nil
	}
	if err := checkHex(algo, v); err != nil {
		return Checksum{}, err
	}
	return Checksum{algo, strings.ToLower(v)}, nil
}

// ParseList picks the algo checksum of the file name from the text of a checksum file and returns it as
// lowercase hex. Lines are "hex  name", "hex *name" or "ALGO (name) = hex"; blank and # lines are skipped.
// An exact name match wins over a base-name match ("./name", "dir/name"). A file whose only line is a
// bare hex, or a hex for "-" (made by sha256sum < file), is used for any name.
func ParseList(data []byte, algo, name string) (string, error) {
	if _, err := New(algo); err != nil {
		return "", err
	}
	type entry struct{ name, hex string }
	var all []entry
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if tag, n, h, ok := bsd(line); ok {
			if normTag(tag) == algo {
				all = append(all, entry{n, h})
			}
			continue
		}
		// shortcut: GNU's backslash-escaped names (a name holding \ or a newline) are matched unescaped, upgrade if a real file needs them.
		line = strings.TrimPrefix(line, "\\")
		h, n, _ := strings.Cut(line, " ")
		if i := strings.IndexByte(h, '\t'); i >= 0 {
			h, n = line[:i], line[i+1:]
		}
		if n != "" && (n[0] == ' ' || n[0] == '*') {
			n = n[1:]
		}
		all = append(all, entry{n, h})
	}

	pick := func(match func(string) bool) []entry {
		var out []entry
		for _, e := range all {
			if match(e.name) {
				out = append(out, e)
			}
		}
		return out
	}
	found := pick(func(n string) bool { return n == name })
	if len(found) == 0 && name != "" {
		found = pick(func(n string) bool { return base(n) == base(name) })
	}
	if len(found) == 0 && len(all) == 1 && (all[0].name == "" || all[0].name == "-" || name == "") {
		found = all
	}
	if len(found) == 0 {
		return "", fmt.Errorf("the checksum file has no %s line for %q", algo, name)
	}
	// Keep the lines whose value fits algo, so a file listing several algorithms still works.
	var good []string
	var firstErr error
	for _, e := range found {
		if err := checkHex(algo, e.hex); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		good = append(good, strings.ToLower(e.hex))
	}
	if len(good) == 0 {
		return "", fmt.Errorf("the checksum file line for %q: %w", name, firstErr)
	}
	for _, g := range good[1:] {
		if g != good[0] {
			return "", fmt.Errorf("the checksum file has different %s values for %q", algo, name)
		}
	}
	return good[0], nil
}

// bsd splits a "ALGO (name) = hex" line, also the "ALGO(name)= hex" spelling.
func bsd(line string) (tag, name, h string, ok bool) {
	open, end := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')')
	if open <= 0 || end < open {
		return "", "", "", false
	}
	rest := strings.TrimLeft(line[end+1:], " \t")
	tag = strings.TrimRight(line[:open], " \t")
	if !strings.HasPrefix(rest, "=") || tag == "" || strings.ContainsAny(tag, " \t") {
		return "", "", "", false
	}
	return tag, line[open+1 : end], strings.TrimSpace(rest[1:]), true
}

// normTag maps BSD and OpenSSL tags like SHA256, SHA-256 and SHA2-256 to an Algos name.
func normTag(tag string) string {
	t := strings.ReplaceAll(strings.ToLower(tag), "-", "")
	if len(t) == 7 && strings.HasPrefix(t, "sha2") {
		t = "sha" + t[4:]
	}
	return t
}

func base(n string) string {
	return path.Base(strings.ReplaceAll(n, "\\", "/"))
}

// checkHex reports whether h is a valid algo value: hex digits only, of the length algo gives.
func checkHex(algo, h string) error {
	hh, _ := New(algo)
	want := hh.Size() * 2
	if len(h) != want {
		return fmt.Errorf("the %s checksum must be %d hex characters, this one is %d", algo, want, len(h))
	}
	if _, err := hex.DecodeString(h); err != nil {
		return fmt.Errorf("the %s checksum has a character that is not 0-9 or a-f", algo)
	}
	return nil
}
