// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"minzo.dev/minzo/internal/protocol"
)

// Plugin task bundles (ADR 0029, docs/plugin-sdk.md): a zip with task.yaml at its root and the
// files its handlers run. ReadBundle checks one; the plugins package stores it.

// The limits of one bundle.
const (
	MaxBundleZip      = protocol.MaxTaskBundle
	maxBundleExpanded = 500 << 20
	maxBundleEntries  = 5000
	maxManifest       = 1 << 20
)

// Plugin is a bundle's task.yaml. The server stores it as JSON with these field names.
type Plugin struct {
	ID                  string                          `yaml:"id" json:"id"`
	Name                string                          `yaml:"name" json:"name"`
	Version             string                          `yaml:"version" json:"version"`
	FriendlyName        string                          `yaml:"friendlyName" json:"friendlyName"`
	Description         string                          `yaml:"description" json:"description"`
	Category            string                          `yaml:"category" json:"category"`
	MinimumAgentVersion string                          `yaml:"minimumAgentVersion" json:"minimumAgentVersion,omitempty"`
	Demands             []string                        `yaml:"demands" json:"demands,omitempty"`
	Inputs              []PluginInput                   `yaml:"inputs" json:"inputs,omitempty"`
	Outputs             []PluginOutput                  `yaml:"outputs" json:"outputs,omitempty"`
	Execution           map[string]protocol.TaskHandler `yaml:"execution" json:"execution"`
}

// PluginInput is one input of a plugin task. label is shown in the UI; helpMarkDown is accepted
// and ignored.
type PluginInput struct {
	Name         string            `yaml:"name" json:"name"`
	Type         string            `yaml:"type" json:"type"`
	Label        string            `yaml:"label" json:"label,omitempty"`
	Required     bool              `yaml:"required" json:"required,omitempty"`
	Default      string            `yaml:"default" json:"default,omitempty"`
	Options      map[string]string `yaml:"options" json:"options,omitempty"`
	HelpMarkDown string            `yaml:"helpMarkDown" json:"-"`
}

// PluginOutput is a declared output; it documents what the task sets.
type PluginOutput struct {
	Name string `yaml:"name" json:"name"`
}

// Handlers is the order the agent tries a plugin task's handlers in (ADR 0029).
var Handlers = []string{"process", "node", "pwsh", "powershell"}

// Platforms are the <os>-<arch> values a process handler may list.
var Platforms = []string{"linux-x64", "linux-arm64", "windows-x64", "darwin-x64", "darwin-arm64"}

// pluginConnectionKinds are the connection kinds a plugin input may take: those the claim delivers
// to a step. ssh is left out: remote login stays behind MZ_ALLOW_REMOTE_LOGIN_TASKS.
var pluginConnectionKinds = []string{"registry", "package-feed", "kubernetes", "generic", "git"}

var (
	uuidRule      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	pluginName    = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,63}$`)
	pluginInput   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	semverRule    = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	errNoManifest = errors.New("the bundle has no task.yaml at its root")
)

// ValidPluginID reports whether id is a task id as the server stores it: a lower-case UUID.
func ValidPluginID(id string) bool { return uuidRule.MatchString(id) }

// SemVer splits a major.minor.patch version; ok is false for any other text.
func SemVer(v string) (major, minor, patch int, ok bool) {
	m := semverRule.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	patch, _ = strconv.Atoi(m[3])
	return major, minor, patch, true
}

// ReadBundle checks the bundle zip data against the limits and entry rules of ADR 0029 and returns
// its manifest, checked too: a built-in task of any major must not have its name, and every
// handler target must be a file of the bundle.
func (c *Catalog) ReadBundle(data []byte) (*Plugin, error) {
	if len(data) > MaxBundleZip {
		return nil, fmt.Errorf("the bundle is over %d MiB", MaxBundleZip>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) { // names are checked below
		return nil, fmt.Errorf("the bundle is not a zip file: %v", err)
	}
	if len(zr.File) > maxBundleEntries {
		return nil, fmt.Errorf("the bundle holds more than %d entries", maxBundleEntries)
	}
	files := map[string]bool{} // regular files by name
	seen := map[string]string{}
	var manifest []byte
	var total int64
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if err := checkBundleName(f.Name); err != nil {
			return nil, err
		}
		if other, dup := seen[strings.ToLower(name)]; dup {
			return nil, fmt.Errorf("the bundle holds both %q and %q, which differ only in letter case", other, f.Name)
		}
		seen[strings.ToLower(name)] = f.Name
		mode := f.Mode()
		if mode.IsDir() {
			continue
		}
		if !mode.IsRegular() {
			return nil, fmt.Errorf("the bundle entry %q is a link or a special file; a bundle holds files and folders only", f.Name)
		}
		// Every file is read whole, so a size the header understates cannot pass the cap.
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("the bundle entry %q cannot be read: %v", f.Name, err)
		}
		var keep bytes.Buffer
		w, limit := io.Writer(io.Discard), maxBundleExpanded-total+1
		if name == "task.yaml" {
			w, limit = &keep, min(limit, maxManifest+1) // never more than the manifest cap in memory
		}
		n, err := io.Copy(w, io.LimitReader(r, limit))
		r.Close()
		if total += n; total > maxBundleExpanded {
			return nil, fmt.Errorf("the bundle expands to more than %d MiB", maxBundleExpanded>>20)
		}
		if err != nil {
			return nil, fmt.Errorf("the bundle entry %q cannot be read: %v", f.Name, err)
		}
		if name == "task.yaml" {
			if n > maxManifest {
				return nil, fmt.Errorf("task.yaml is over %d MiB", maxManifest>>20)
			}
			manifest = keep.Bytes()
		}
		files[name] = true
	}
	if manifest == nil {
		return nil, errNoManifest
	}
	p, err := c.parsePlugin(manifest)
	if err != nil {
		return nil, err
	}
	for _, h := range slices.Sorted(maps.Keys(p.Execution)) {
		if t := p.Execution[h].Target; !files[t] {
			return nil, fmt.Errorf("task.yaml: execution.%s.target %q is not a file of the bundle", h, t)
		}
	}
	return p, nil
}

// checkBundleName refuses an entry name that is absolute, climbs with .., holds a backslash or a
// drive colon, or is otherwise not a plain relative path.
func checkBundleName(name string) error {
	n := strings.TrimSuffix(name, "/")
	if n == "" || strings.ContainsAny(n, `\:`) || !fs.ValidPath(n) {
		return fmt.Errorf("the bundle entry %q is not a plain relative path inside the bundle", name)
	}
	return nil
}

// parsePlugin decodes task.yaml strictly and checks it against the reference of docs/plugin-sdk.md.
func (c *Catalog) parsePlugin(data []byte) (*Plugin, error) {
	if len(data) > maxManifest {
		return nil, fmt.Errorf("task.yaml is over %d MiB", maxManifest>>20)
	}
	var p Plugin
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("task.yaml: %v", err)
	}
	p.ID = strings.ToLower(p.ID)
	bad := func(format string, a ...any) error { return fmt.Errorf("task.yaml: "+format, a...) }
	// The manifest is stored as jsonb, which cannot hold a NUL; a YAML "\0" escape would make that a 500.
	if j, err := json.Marshal(p); err != nil || bytes.Contains(j, []byte(`\u0000`)) {
		return nil, bad("a text holds a NUL character, which a task cannot use")
	}
	switch {
	case !uuidRule.MatchString(p.ID):
		return nil, bad("id must be a UUID, such as 7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11")
	case !pluginName.MatchString(p.Name):
		return nil, bad("name %q must start with a capital letter and hold only letters and digits, at most 64", p.Name)
	case c.HasName(p.Name):
		return nil, bad("name %q is a built-in task; pick another name", p.Name)
	case p.FriendlyName == "" || p.Description == "" || p.Category == "":
		return nil, bad("friendlyName, description and category are required")
	}
	if major, _, _, ok := SemVer(p.Version); !ok || major < 1 {
		return nil, bad("version %q must be major.minor.patch with a major of 1 or more", p.Version)
	}
	if v := p.MinimumAgentVersion; v != "" {
		if _, _, _, ok := SemVer(v); !ok {
			return nil, bad("minimumAgentVersion %q must be major.minor.patch", v)
		}
	}
	for _, d := range p.Demands {
		if strings.TrimSpace(d) == "" {
			return nil, bad("a demand is empty")
		}
	}
	for i, in := range p.Inputs {
		if err := checkPluginInput(in, p.Inputs[:i]); err != nil {
			return nil, bad("input %q: %v", in.Name, err)
		}
	}
	for i, o := range p.Outputs {
		if !pluginInput.MatchString(o.Name) || slices.ContainsFunc(p.Outputs[:i], func(x PluginOutput) bool { return equalFold(x.Name, o.Name) }) {
			return nil, bad("output %q needs a name of letters, digits and _ that no other output has", o.Name)
		}
	}
	if len(p.Execution) == 0 {
		return nil, bad("execution needs a handler: %s", strings.Join(Handlers, ", "))
	}
	for h, x := range p.Execution {
		switch {
		case h == "native":
			return nil, bad("execution.native is for built-in tasks only")
		case !slices.Contains(Handlers, h):
			return nil, bad("execution.%s is not a handler; use %s", h, strings.Join(Handlers, ", "))
		case checkBundleName(x.Target) != nil || strings.HasSuffix(x.Target, "/"):
			return nil, bad("execution.%s.target %q must be a file path relative to the bundle root", h, x.Target)
		case h == "process" && len(x.Platforms) == 0:
			return nil, bad("execution.process.platforms must list where the file runs: %s", strings.Join(Platforms, ", "))
		case h != "process" && len(x.Platforms) > 0:
			return nil, bad("execution.%s.platforms is for process only", h)
		}
		for _, pl := range x.Platforms {
			if !slices.Contains(Platforms, pl) {
				return nil, bad("execution.process.platforms: %q is not one of %s", pl, strings.Join(Platforms, ", "))
			}
		}
	}
	return &p, nil
}

// checkPluginInput checks input in against the inputs before it.
func checkPluginInput(in PluginInput, before []PluginInput) error {
	if !pluginInput.MatchString(in.Name) {
		return errors.New("a name starts with a letter and holds letters, digits and _, at most 64")
	}
	if slices.ContainsFunc(before, func(x PluginInput) bool { return equalFold(x.Name, in.Name) }) {
		return errors.New("another input has this name")
	}
	kind, isConn := strings.CutPrefix(in.Type, "connection:")
	switch {
	case isConn && !slices.Contains(pluginConnectionKinds, kind):
		return fmt.Errorf("a plugin input takes connection:%s", strings.Join(pluginConnectionKinds, ", connection:"))
	case isConn:
	case in.Type == "pickList":
		if len(in.Options) == 0 {
			return errors.New("a pickList needs options")
		}
		if _, ok := in.Options[in.Default]; in.Default != "" && !ok {
			return fmt.Errorf("default %q is not one of its options", in.Default)
		}
	case in.Type == "boolean":
		if in.Default != "" && in.Default != "true" && in.Default != "false" {
			return fmt.Errorf("default %q is not true or false", in.Default)
		}
	case in.Type == "int":
		if _, err := strconv.Atoi(in.Default); in.Default != "" && err != nil {
			return fmt.Errorf("default %q is not an integer", in.Default)
		}
	case in.Type == "string" || in.Type == "multiLine" || in.Type == "filePath" || in.Type == "secureFile":
	default:
		return fmt.Errorf("type %q is not string, multiLine, boolean, pickList, filePath, int, secureFile or connection:<kind>", in.Type)
	}
	if !isConn && in.Type != "pickList" && len(in.Options) > 0 {
		return errors.New("options are for a pickList only")
	}
	return nil
}

// DecodePlugin reads a manifest the server stored, as JSON.
func DecodePlugin(manifest []byte) (*Plugin, error) {
	var p Plugin
	if err := json.Unmarshal(manifest, &p); err != nil {
		return nil, fmt.Errorf("plugin task manifest: %w", err)
	}
	return &p, nil
}

// PluginRef is what a step that runs a plugin task pins besides its name and version.
type PluginRef struct {
	ID, SHA256 string
	Execution  map[string]protocol.TaskHandler
	MinAgent   string
}

// Task is p as a catalogue entry, so the compiler checks its inputs as a built-in task's; sha256
// is its bundle's. A plugin task runs in agent pools only.
func (p *Plugin) Task(sha256 string) *Task {
	major, _, _, _ := SemVer(p.Version)
	t := &Task{Name: p.Name, Major: major, Tier: "Plugin", Category: p.Category, Version: p.Version,
		Pools: []string{"agent"}, Demands: p.Demands,
		Plugin: &PluginRef{ID: p.ID, SHA256: sha256, Execution: p.Execution, MinAgent: p.MinimumAgentVersion}}
	for _, in := range p.Inputs {
		t.Inputs = append(t.Inputs, Input{Name: in.Name, Type: in.Type, Default: in.Default, Required: in.Required,
			Options: slices.Sorted(maps.Keys(in.Options))})
	}
	for _, o := range p.Outputs {
		t.Outputs = append(t.Outputs, o.Name)
	}
	return t
}

// ZipFolder zips the bundle folder dir for ReadBundle: its files and folders by relative path,
// with their permission bits. Every entry whose name starts with a dot, file or folder, is left
// out, so a folder import never packs .git, .env or .npmrc. A link or special file is refused,
// and the walk stops at the bundle limits.
func ZipFolder(dir string) ([]byte, error) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	var entries, total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if entries++; entries > maxBundleEntries {
			return fmt.Errorf("the folder holds more than %d entries", maxBundleEntries)
		}
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is a link or a special file; a bundle holds files and folders only", rel)
		}
		h, err := zip.FileInfoHeader(fi)
		if err != nil {
			return err
		}
		h.Name, h.Method = path.Clean(filepath.ToSlash(rel)), zip.Deflate
		if fi.IsDir() {
			h.Name += "/"
			_, err = zw.CreateHeader(h)
			return err
		}
		if total += fi.Size(); total > maxBundleExpanded {
			return fmt.Errorf("the folder holds more than %d MiB", maxBundleExpanded>>20)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
	if err == nil {
		err = zw.Close()
	}
	return b.Bytes(), err
}
