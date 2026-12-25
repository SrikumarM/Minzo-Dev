// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/iis"
)

// site is the website as the read script reports it. PoolExists and IDOwner answer for the
// applicationPool and siteId inputs: whether that pool exists, and which other site has that id.
type site struct {
	Exists          bool      `json:"exists"`
	ID              int64     `json:"id"`
	State           string    `json:"state"`
	PhysicalPath    string    `json:"physicalPath"`
	ExpandedPath    string    `json:"expandedPath"`
	ApplicationPool string    `json:"applicationPool"`
	PreloadEnabled  bool      `json:"preloadEnabled"`
	Bindings        []binding `json:"bindings"`
	PoolExists      bool      `json:"poolExists"`
	IDOwner         string    `json:"idOwner"`
	FolderExists    bool      `json:"folderExists"`
}

// server is IIS on this machine. Apply runs one op of the apply script.
type server interface {
	Role() error
	Read(name, pool, path string, id int64) (*site, error)
	Apply(op string, args map[string]any) error
}

type step struct {
	what, op string
	args     map[string]any
}

type inputs struct {
	name, state, path, pool string
	id                      int64
	preload, hasPreload     bool
	bindings                bindingsIn
}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	cur, err := s.Read(in.name, in.pool, in.path, in.id)
	if err != nil {
		return err
	}
	if cur.Exists {
		task.Log("Site %s: id %d, %s, path %s, app pool %s, bindings %s", in.name, cur.ID, cur.State, cur.PhysicalPath, cur.ApplicationPool, describeBindings(cur.Bindings))
	} else {
		task.Log("Site %s: not found", in.name)
	}
	steps, final, err := plan(in, cur)
	if err != nil {
		return err
	}
	for _, st := range steps {
		if err := r.Change(st.what, func() error { return s.Apply(st.op, st.args) }); err != nil {
			return err
		}
	}
	if final == nil {
		task.SetOutput("state", "absent")
		return nil
	}
	if r.Changed && !r.CheckOnly {
		// Read again for what IIS decided, such as the id of a new site.
		if again, err := s.Read(in.name, "", "", 0); err == nil && again.Exists {
			final = again
		}
	}
	id := ""
	if final.ID > 0 {
		id = strconv.FormatInt(final.ID, 10)
	}
	task.SetOutput("siteId", id)
	task.SetOutput("state", strings.ToLower(final.State))
	task.SetOutput("physicalPath", final.PhysicalPath)
	task.SetOutput("applicationPool", final.ApplicationPool)
	return nil
}

// readInputs reads and checks every input, before IIS is read.
func readInputs() (inputs, error) {
	var in inputs
	name, err := task.Required("name")
	if err != nil {
		return in, err
	}
	if err := iis.CheckName("name", name); err != nil {
		return in, err
	}
	in.name = name
	if v := task.Input("siteId"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 4294967295 {
			return in, fmt.Errorf("the input siteId is %q; give a number from 1 to 4294967295", v)
		}
		in.id = n
	}
	if in.state, err = task.Choice("state", "started", "stopped", "restarted", "absent"); err != nil {
		return in, err
	}
	if in.state == "" {
		in.state = "started"
	}
	if in.path = task.Input("physicalPath"); in.path != "" {
		if err := checkPath("physicalPath", in.path); err != nil {
			return in, err
		}
	}
	if in.pool = task.Input("applicationPool"); in.pool != "" {
		if err := iis.CheckName("applicationPool", in.pool); err != nil {
			return in, err
		}
	}
	if in.bindings, err = readBindings("bindings"); err != nil {
		return in, err
	}
	if in.preload, in.hasPreload, err = task.Bool("preloadEnabled"); err != nil {
		return in, err
	}
	return in, nil
}

// plan returns the changes that bring cur to the inputs, and the site as it will be (nil when absent).
// Every error comes before the first change.
func plan(in inputs, cur *site) ([]step, *site, error) {
	name := in.name
	if in.state == "absent" {
		if !cur.Exists {
			return nil, nil, nil
		}
		return []step{{"remove the site " + name, "remove", map[string]any{"name": name}}}, nil, nil
	}
	if in.id != 0 && cur.IDOwner != "" {
		return nil, nil, fmt.Errorf("the input siteId is %d, which the site %s has already", in.id, cur.IDOwner)
	}
	if in.pool != "" && !cur.PoolExists && !strings.EqualFold(in.pool, cur.ApplicationPool) {
		return nil, nil, fmt.Errorf("the input applicationPool is %s, which does not exist; create it first, for example with WinIisWebAppPool", in.pool)
	}
	var steps []step
	f := *cur
	if !cur.Exists {
		if in.path == "" {
			return nil, nil, fmt.Errorf("the input physicalPath is needed to create the site %s", name)
		}
		if !cur.FolderExists {
			return nil, nil, fmt.Errorf("the input physicalPath is %s, a folder that does not exist; create it first, for example with WinFile", in.path)
		}
		want := planBindings(in.bindings, nil)
		if !in.bindings.hasSet && len(in.bindings.add) == 0 {
			want = []binding{{Protocol: "http", Info: "*:80:"}}
		}
		preload := ""
		if in.hasPreload {
			preload = strconv.FormatBool(in.preload)
		}
		what := fmt.Sprintf("create the site %s in %s with the bindings %s", name, in.path, describeBindings(want))
		if in.pool != "" {
			what += ", app pool " + in.pool
		}
		if in.id != 0 {
			what += fmt.Sprintf(", id %d", in.id)
		}
		steps = append(steps, step{what, "create", map[string]any{"name": name, "physicalPath": in.path, "applicationPool": in.pool,
			"id": in.id, "bindings": want, "preload": preload, "autoStart": in.state != "stopped"}})
		f = site{Exists: true, ID: in.id, PhysicalPath: in.path, ApplicationPool: in.pool, PreloadEnabled: in.preload, Bindings: want}
		if f.ApplicationPool == "" {
			f.ApplicationPool = "DefaultAppPool"
		}
	} else {
		set := func(what, prop string, value any) {
			steps = append(steps, step{what, "set", map[string]any{"name": name, "property": prop, "value": value}})
		}
		if in.id != 0 && in.id != cur.ID {
			set(fmt.Sprintf("change the id of the site %s from %d to %d", name, cur.ID, in.id), "id", in.id)
			f.ID = in.id
		}
		if in.path != "" && !samePath(in.path, cur.PhysicalPath, cur.ExpandedPath) {
			if !cur.FolderExists {
				return nil, nil, fmt.Errorf("the input physicalPath is %s, a folder that does not exist; create it first, for example with WinFile", in.path)
			}
			set(fmt.Sprintf("change the path of the site %s from %s to %s", name, cur.PhysicalPath, in.path), "physicalPath", in.path)
			f.PhysicalPath = in.path
		}
		if in.pool != "" && !strings.EqualFold(in.pool, cur.ApplicationPool) {
			set(fmt.Sprintf("move the site %s from the app pool %s to %s", name, cur.ApplicationPool, in.pool), "applicationPool", in.pool)
			f.ApplicationPool = in.pool
		}
		if in.hasPreload && in.preload != cur.PreloadEnabled {
			set(fmt.Sprintf("set preloadEnabled of the site %s to %v", name, in.preload), "preloadEnabled", strconv.FormatBool(in.preload))
			f.PreloadEnabled = in.preload
		}
		if !in.bindings.empty() {
			want := planBindings(in.bindings, cur.Bindings)
			if remove, add := diffBindings(cur.Bindings, want); len(remove)+len(add) > 0 {
				what := "change the bindings of the site " + name + ":"
				if len(remove) > 0 {
					what += " remove " + describeBindings(remove) + ";"
				}
				if len(add) > 0 {
					what += " add " + describeBindings(add) + ";"
				}
				if remove == nil {
					remove = []binding{}
				}
				if add == nil {
					add = []binding{}
				}
				steps = append(steps, step{strings.TrimSuffix(what, ";"), "bindings", map[string]any{"name": name, "remove": remove, "add": add}})
				f.Bindings = want
			}
		}
	}
	// A site with no binding cannot start; refuse the plan rather than fail after the change.
	if len(f.Bindings) == 0 && in.state != "stopped" && (!cur.Exists || !in.bindings.empty()) {
		return nil, nil, fmt.Errorf("the input bindings leaves the site %s with no binding, so it cannot be %s; keep a binding or use state stopped", name, in.state)
	}
	args := map[string]any{"name": name}
	switch in.state {
	case "started":
		if !cur.Exists || !strings.HasPrefix(cur.State, "Start") {
			steps = append(steps, step{"start the site " + name, "start", args})
		}
		f.State = "Started"
	case "stopped":
		if !cur.Exists || !strings.HasPrefix(cur.State, "Stop") {
			steps = append(steps, step{"stop the site " + name, "stop", args})
		}
		f.State = "Stopped"
	case "restarted":
		steps = append(steps, step{"restart the site " + name, "restart", args})
		f.State = "Started"
	}
	return steps, &f, nil
}

var envVar = regexp.MustCompile(`^%([A-Za-z_][A-Za-z0-9_]*)%`)

// samePath compares a path input with the site's path as stored and with its variables expanded.
func samePath(want, stored, expanded string) bool {
	norm := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, "/", `\`), `\`) }
	if strings.EqualFold(norm(want), norm(stored)) {
		return true
	}
	if m := envVar.FindStringSubmatch(want); m != nil {
		if v := os.Getenv(m[1]); v != "" {
			want = v + want[len(m[0]):]
		}
	}
	return expanded != "" && strings.EqualFold(norm(want), norm(expanded))
}

var driveStart = regexp.MustCompile(`^(%[A-Za-z_][A-Za-z0-9_]*%|[A-Za-z]:)\\`)

// checkPath fails when v, the value of input, is not an absolute folder path: C:\..., %SystemDrive%\...
// or \\server\share\..., with no . or .. parts, no reserved characters and not a drive's root.
// It is written out here, not with path/filepath, so it judges Windows paths the same on every OS.
func checkPath(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	bad := func(why string) error { return fmt.Errorf("the input %s is %q; %s", input, v, why) }
	s := strings.ReplaceAll(v, "/", `\`)
	var rest string
	minParts := 1
	switch m := driveStart.FindString(s); {
	case m != "":
		rest = s[len(m):]
	case strings.HasPrefix(s, `\\?\`) || strings.HasPrefix(s, `\\.\`):
		return bad(`device paths starting \\?\ or \\.\ are refused`)
	case strings.HasPrefix(s, `\\`):
		rest, minParts = s[2:], 3
	default:
		return bad(`give an absolute folder path, such as C:\inetpub\mzsite or %SystemDrive%\inetpub\mzsite`)
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' })
	if len(parts) < minParts {
		return bad("give a folder below the root of a drive or share")
	}
	for _, p := range parts {
		switch {
		case p == "." || p == "..":
			return bad("it cannot hold . or .. parts")
		case strings.ContainsAny(p, `<>:"|?*`):
			return bad(`a name in it holds one of < > : " | ? *`)
		case len(p) > 255:
			return bad("a name in it is longer than 255 characters")
		}
	}
	return nil
}
