// SPDX-License-Identifier: Apache-2.0

// Package tasks holds the task catalogue: every task a step can name, its tier, and for the
// tasks that ship (every T1 task, and each later-tier task once it is built) the manifest that
// says where it runs and which inputs it takes.
package tasks

import (
	"bytes"
	"embed"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"minzo.dev/minzo/internal/pipeline/diag"
)

//go:embed catalog.yaml manifests/*.yaml
var files embed.FS

// Catalog is every task in catalog.yaml, in file order.
type Catalog struct {
	tasks []*Task
}

// removed maps each task that earlier catalogues listed to its replacement, so a pipeline that
// still names it fails with the task to use instead of "unknown task" (ADR 0042). An empty
// replacement is a task that logged in to another machine, which has none: such work runs on an
// agent installed on that machine (removed 2026-12-25).
var removed = map[string]string{
	"SshCommand":            "",
	"SshFileCopy":           "",
	"RemotePowerShell":      "",
	"RemoteWindowsFileCopy": "",
	"IISRemoteDeploy":       "",
	"SqlRemoteDacpacDeploy": "",
	"RemoteTestAgentDeploy": "",
	"RemoteTestAgentRun":    "",

	"ShScript":            "BashScript@1",
	"PipelineCacheLegacy": "PipelineCache@1",
	"InstallNodeLegacy":   "InstallNode@1",
	"InstallDotNetLegacy": "InstallDotNet@1",
	"NuGetLegacy":         "NuGetCli@1 with command: custom",
	"NuGetRestoreLegacy":  "NuGetCli@1 with command: restore",
	"MobileAppTestLegacy": "MobileAppTest@1",
}

// removedRemoteLogin is what a pipeline that names a removed remote-login task is told to do instead.
const removedRemoteLogin = "run the steps in a deployment job on an agent installed on that machine"

// renamed maps each task name that earlier catalogues used to its current name, so a pipeline
// that still names it compiles as the new task, with a warning (ADR 0053).
var renamed = map[string]string{
	// Container@1 became Docker@1 (ADR 0064); its own former name ContainerImage@1 (ADR 0053) now
	// resolves straight to Docker. Container@1 itself is not aliased: it no longer compiles.
	"ContainerImage": "Docker",
}

// Task is one catalogue entry.
type Task struct {
	Name     string // catalogue case, e.g. "FileCopy"
	Major    int
	Tier     string // T1, T2, T3, Cloud, Svc, Dep
	Category string
	// The rest is set for the tasks that ship only, from the manifest.
	Version string
	Pools   []string // "agent", "server"
	Inputs  []Input  // manifest order
	Outputs []string
	// Demands join the demands of every dispatch an agent pool routes for a job that runs the
	// task (R29).
	Demands []string
	// Plugin is set on an imported plugin task (ADR 0029), whose Tier is "Plugin"; nil on a
	// built-in one.
	Plugin *PluginRef
}

// Input is one input a task's manifest declares.
type Input struct {
	Name                 string            `yaml:"name"`
	Aliases              []string          `yaml:"aliases"`
	Type                 string            `yaml:"type"`
	Default              string            `yaml:"default"`
	Options              []string          `yaml:"options"`
	Required             bool              `yaml:"required"`
	RequiredWhen         string            `yaml:"requiredWhen"`
	Unsupported          string            `yaml:"unsupported"`
	UnsupportedValues    map[string]string `yaml:"unsupportedValues"`
	AcceptsPipelineAlias bool              `yaml:"acceptsPipelineAlias"`
	when                 *cond             // RequiredWhen, parsed by Load
}

type manifest struct {
	Name         string   `yaml:"name"`
	Version      string   `yaml:"version"`
	FriendlyName string   `yaml:"friendlyName"`
	Description  string   `yaml:"description"`
	Category     string   `yaml:"category"`
	Pools        []string `yaml:"pools"`
	Demands      []string `yaml:"demands"`
	Inputs       []Input  `yaml:"inputs"`
	Outputs      []struct {
		Name string `yaml:"name"`
	} `yaml:"outputs"`
}

// Load parses the embedded catalogue and manifests and checks they agree: every T1 task has
// exactly one manifest whose name and major match, and a task of another tier has at most one,
// once it ships.
func Load() (*Catalog, error) {
	var cat struct {
		Tasks []*Task `yaml:"tasks"`
	}
	if err := decode("catalog.yaml", &cat); err != nil {
		return nil, err
	}
	c := &Catalog{tasks: cat.Tasks}
	for i, t := range c.tasks {
		if t.Name == "" || t.Major < 1 || t.Tier == "" {
			return nil, fmt.Errorf("catalog.yaml: entry %d needs a name, a major of 1 or more and a tier", i+1)
		}
		if first := c.find(t.Name, t.Major); first != t {
			return nil, fmt.Errorf("catalog.yaml: %s@%d is listed twice", t.Name, t.Major)
		}
	}

	paths, err := files.ReadDir("manifests")
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		path := "manifests/" + p.Name()
		var m manifest
		if err := decode(path, &m); err != nil {
			return nil, err
		}
		major, err := strconv.Atoi(strings.SplitN(m.Version, ".", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("%s: version '%s' does not start with a major number", path, m.Version)
		}
		t := c.find(m.Name, major)
		switch {
		case t == nil || t.Name != m.Name:
			return nil, fmt.Errorf("%s: %s@%d is not in catalog.yaml", path, m.Name, major)
		case t.Version != "":
			return nil, fmt.Errorf("%s: %s@%d already has a manifest", path, t.Name, major)
		}
		if err := checkManifest(&m); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		t.Version, t.Pools, t.Inputs, t.Demands = m.Version, m.Pools, m.Inputs, m.Demands
		for _, o := range m.Outputs {
			t.Outputs = append(t.Outputs, o.Name)
		}
	}
	for _, t := range c.tasks {
		if t.Tier == "T1" && t.Version == "" {
			return nil, fmt.Errorf("T1 task %s@%d has no manifest", t.Name, t.Major)
		}
	}
	return c, nil
}

// decode reads one embedded file strictly, so a misspelled manifest key fails the load.
func decode(path string, v any) error {
	data, err := files.ReadFile(path)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// checkManifest catches the mistakes CheckInputs would otherwise act on silently.
func checkManifest(m *manifest) error {
	if len(m.Pools) == 0 {
		return fmt.Errorf("pools is empty")
	}
	for _, p := range m.Pools {
		if p != "agent" && p != "server" {
			return fmt.Errorf("pool '%s' is not agent or server", p)
		}
	}
	for i, in := range m.Inputs {
		for _, w := range append([]string{in.Name}, in.Aliases...) {
			if other := input(m.Inputs[:i], w); other != nil {
				return fmt.Errorf("input '%s' clashes with input '%s'", w, other.Name)
			}
		}
		for v := range in.UnsupportedValues {
			if !slices.Contains(in.Options, v) {
				return fmt.Errorf("unsupported value '%s' of input '%s' is not one of its options", v, in.Name)
			}
		}
		if in.RequiredWhen != "" {
			var err error
			if m.Inputs[i].when, err = parseCond(in.RequiredWhen, m.Inputs); err != nil {
				return fmt.Errorf("input '%s': %w", in.Name, err)
			}
		}
	}
	return nil
}

// Resolve looks up a reference such as "FileCopy@1"; the name matches case-insensitively. A
// removed or not-yet-shipped task fails with a message saying so.
func (c *Catalog) Resolve(ref string) (*Task, error) {
	name, ver, hasAt := strings.Cut(ref, "@")
	if name == "" {
		return nil, fmt.Errorf("task '%s' needs a task name and a major version, such as 'CommandLine@1'", ref)
	}
	major, err := strconv.Atoi(ver)
	if !hasAt || err != nil || major < 1 {
		if t := c.find(name, 0); t != nil {
			name = t.Name
		}
		return nil, fmt.Errorf("task '%s' needs a major version, such as '%s@1'", ref, name)
	}
	t := c.find(name, major)
	for old, cur := range renamed {
		if t == nil && equalFold(old, name) {
			t = c.find(cur, major)
		}
	}
	if t == nil {
		for old, use := range removed {
			if equalFold(old, name) && use == "" {
				return nil, fmt.Errorf("%s@%d was removed; %s", old, major, removedRemoteLogin)
			}
			if equalFold(old, name) {
				return nil, fmt.Errorf("%s@%d was removed; use %s", old, major, use)
			}
		}
		return nil, fmt.Errorf("unknown task '%s'%s", ref, didYouMean(c.suggest(name)))
	}
	if !t.Ships() {
		return nil, fmt.Errorf("task '%s@%d' is tier %s: task not implemented yet", t.Name, t.Major, t.Tier)
	}
	return t, nil
}

// HasName reports whether a built-in task of any major and tier is called name, in any case. A
// plugin task may not take such a name, and a step that names one never resolves to a plugin.
func (c *Catalog) HasName(name string) bool { return c.find(name, 0) != nil }

// Ships reports whether the task is built: it has a manifest.
func (t *Task) Ships() bool { return t.Version != "" }

// List returns the tasks that ship, in catalogue order.
func (c *Catalog) List() []*Task {
	var out []*Task
	for _, t := range c.tasks {
		if t.Ships() {
			out = append(out, t)
		}
	}
	return out
}

// find returns the first task called name, of the given major or of any major when major is 0.
func (c *Catalog) find(name string, major int) *Task {
	for _, t := range c.tasks {
		if equalFold(t.Name, name) && (major == 0 || t.Major == major) {
			return t
		}
	}
	return nil
}

// suggest names the task a mistyped reference most likely meant: the same task at another
// major first, then the closest name.
func (c *Catalog) suggest(name string) string {
	t := c.find(name, 0)
	if t == nil {
		names := make([]string, len(c.tasks))
		for i, t := range c.tasks {
			names[i] = t.Name
		}
		if s := diag.Suggest(name, names); s != "" {
			t = c.find(s, 0)
		}
	}
	if t == nil {
		return ""
	}
	return fmt.Sprintf("%s@%d", t.Name, t.Major)
}

func didYouMean(s string) string {
	if s == "" {
		return ""
	}
	return "; did you mean '" + s + "'?"
}

// AllowsPool reports whether the task may run in an agent pool (server=false) or in pool: server.
func (t *Task) AllowsPool(server bool) bool {
	if server {
		return slices.Contains(t.Pools, "server")
	}
	return slices.Contains(t.Pools, "agent")
}

// equalFold compares ASCII letters case-insensitively, the way the platform matches task and
// input names; it does not fold other Unicode letters.
func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
