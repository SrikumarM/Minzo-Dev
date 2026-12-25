// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// sys is the machine the task works on; tests pass a temp root and fakes.
type sys struct {
	root string // "/" on the machine; every path below is read and written under it
	has  func(name string) bool
	run  func(name string, args ...string) error
	get  func(url string) ([]byte, error)
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func run(r *task.Run, s sys) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !safeName.MatchString(name) {
		return fmt.Errorf("the name %q is not valid: use letters, digits, dot, dash and underscore", name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	present := state != "absent"
	enabled, enabledSet, err := task.Bool("enabled")
	if err != nil {
		return err
	}
	enabled = enabled || !enabledSet
	updateCache, _, err := task.Bool("updateCache")
	if err != nil {
		return err
	}
	// Each value lands on one line of a repository file, so none may hold a space or a line break.
	for _, in := range []string{"uri", "suite", "keyUrl", "baseurl", "gpgkey"} {
		if strings.ContainsFunc(task.Input(in), unicode.IsSpace) {
			return fmt.Errorf("the input %s must not contain spaces or line breaks", in)
		}
		if v := task.Input(in); v != "" && in != "suite" {
			if err := checkURL(in, v); err != nil {
				return err
			}
		}
	}

	var files map[string][]byte // path -> wanted content; nil content means the file must not exist
	var refresh []string
	switch {
	case s.has("apt-get"):
		files, err = apt(s, name, present, enabled)
		refresh = []string{"apt-get", "update"}
	case s.has("dnf"), s.has("yum"):
		files, err = rpmRepo("/etc/yum.repos.d/"+name+".repo", name, present, enabled)
		refresh = []string{"yum", "makecache"}
		if s.has("dnf") {
			refresh[0] = "dnf"
		}
	case s.has("zypper"):
		files, err = rpmRepo("/etc/zypp/repos.d/"+name+".repo", name, present, enabled)
		refresh = []string{"zypper", "-n", "refresh"}
	default:
		return errors.New("no package manager found: LinuxPackageRepo needs apt-get, dnf, yum or zypper on PATH")
	}
	if err != nil {
		return err
	}
	// Sorted, /etc/apt/keyrings/ comes before sources.list.d/: the key is there before a file names it.
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if err := put(r, s.root, p, files[p]); err != nil {
			return err
		}
	}
	if r.Changed && updateCache {
		if r.CheckOnly {
			task.Log("Would update the package cache (checkOnly)")
		} else if err := s.run(refresh[0], refresh[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// apt is the deb822 sources file and, with keyUrl, its key in /etc/apt/keyrings.
func apt(s sys, name string, present, enabled bool) (map[string][]byte, error) {
	src := "/etc/apt/sources.list.d/" + name + ".sources"
	asc, gpg := "/etc/apt/keyrings/"+name+".asc", "/etc/apt/keyrings/"+name+".gpg"
	if !present {
		return map[string][]byte{src: nil, asc: nil, gpg: nil}, nil
	}
	uri := task.Input("uri")
	if uri == "" {
		return nil, errors.New("the input uri is required for an apt repository")
	}
	suite := task.Input("suite")
	if suite == "" {
		suite = codename(s.root)
		if suite == "" {
			return nil, errors.New("set the input suite: /etc/os-release has no VERSION_CODENAME")
		}
	}
	components := strings.Fields(strings.Join(task.List("components"), " "))
	if len(components) == 0 {
		components = []string{"main"}
	}

	files := map[string][]byte{}
	var b strings.Builder
	fmt.Fprintf(&b, "Types: deb\nURIs: %s\nSuites: %s\n", uri, suite)
	if !strings.HasSuffix(suite, "/") {
		fmt.Fprintf(&b, "Components: %s\n", strings.Join(components, " "))
	}
	if keyURL := task.Input("keyUrl"); keyURL != "" {
		key, err := s.get(keyURL)
		if err != nil {
			return nil, err
		}
		// apt reads a .asc key as armored text and a .gpg key as binary, so the name follows the content.
		keyPath, other := gpg, asc
		switch {
		case bytes.HasPrefix(bytes.TrimSpace(key), []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")):
			keyPath, other = asc, gpg
		case len(key) == 0 || key[0]&0x80 == 0:
			return nil, fmt.Errorf("%s did not return an OpenPGP public key", keyURL)
		}
		files[keyPath], files[other] = key, nil
		fmt.Fprintf(&b, "Signed-By: %s\n", keyPath)
	}
	if !enabled {
		b.WriteString("Enabled: no\n")
	}
	files[src] = []byte(b.String())
	return files, nil
}

// checkURL refuses a value that is not a URL with a scheme, or that holds a user name or password,
// which would land in a file anyone can read. keyUrl, which the task downloads itself, must be https with a host.
func checkURL(in, v string) error {
	u, err := url.Parse(v)
	switch {
	case err != nil: // the value is not shown: it may hold a password
		return fmt.Errorf("the input %s is not a URL such as https://repo.example.com/path", in)
	case u.Scheme == "":
		return fmt.Errorf("the input %s %q is not a URL such as https://repo.example.com/path", in, u.Redacted())
	case u.User != nil:
		return fmt.Errorf("the input %s must not hold a user name or password", in)
	case in == "keyUrl" && (u.Scheme != "https" || u.Host == ""):
		return fmt.Errorf("the input keyUrl must be an https URL with a host, not %q", u.Redacted())
	}
	return nil
}

// rpmRepo is the .repo file dnf, yum and zypper read.
func rpmRepo(file, name string, present, enabled bool) (map[string][]byte, error) {
	if !present {
		return map[string][]byte{file: nil}, nil
	}
	baseurl := task.Input("baseurl")
	if baseurl == "" {
		return nil, errors.New("the input baseurl is required for a dnf, yum or zypper repository")
	}
	on := map[bool]int{true: 1, false: 0}[enabled]
	content := fmt.Sprintf("[%s]\nname=%s\nbaseurl=%s\nenabled=%d\n", name, name, baseurl, on)
	if key := task.Input("gpgkey"); key != "" {
		content += "gpgcheck=1\ngpgkey=" + key + "\n"
	}
	return map[string][]byte{file: []byte(content)}, nil
}

// codename reads VERSION_CODENAME from /etc/os-release.
func codename(root string) string {
	b, _ := os.ReadFile(filepath.Join(root, "etc", "os-release"))
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "VERSION_CODENAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// put brings the file at p (under root) to want: written when it differs, removed when want is nil.
func put(r *task.Run, root, p string, want []byte) error {
	full := filepath.Join(root, filepath.FromSlash(p))
	have, err := os.ReadFile(full)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	switch {
	case want == nil && exists:
		return r.Change("remove "+p, func() error { return os.Remove(full) })
	case want == nil, exists && bytes.Equal(have, want):
		return nil
	}
	return r.Change("write "+p, func() error { return write(full, want) })
}

// write replaces the file in one step: a temp file in the same folder, mode 0644, renamed over it.
func write(full string, data []byte) error {
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+path.Base(filepath.ToSlash(full))+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), full)
	}
	return err
}
