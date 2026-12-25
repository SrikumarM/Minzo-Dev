// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

// query is what the read script looks up: the application, and the folder and pool the inputs name, so
// one read can tell whether they exist. Password, when given, is only compared; it never comes back.
type query struct {
	Site            string `json:"site"`
	Path            string `json:"path"`
	PhysicalPath    string `json:"physicalPath,omitempty"`
	ApplicationPool string `json:"applicationPool,omitempty"`
	Password        string `json:"password,omitempty"`
}

// current is the application as the read script reports it.
type current struct {
	SiteExists      bool   `json:"siteExists"`
	Exists          bool   `json:"exists"`
	ApplicationPool string `json:"applicationPool"`
	DefaultPool     string `json:"defaultPool"`
	PhysicalPath    string `json:"physicalPath"`
	ExpandedPath    string `json:"expandedPath"`
	UserName        string `json:"userName"`
	PasswordSame    bool   `json:"passwordSame"`
	FolderExists    bool   `json:"folderExists"`
	PoolExists      bool   `json:"poolExists"`
}

// change is one call of the apply script: add, set or remove, with the settings to write. An empty
// PhysicalPath or ApplicationPool is left as it is; SetCredentials writes UserName and Password.
type change struct {
	Action          string `json:"action"`
	Site            string `json:"site"`
	Path            string `json:"path"`
	PhysicalPath    string `json:"physicalPath,omitempty"`
	ApplicationPool string `json:"applicationPool,omitempty"`
	SetCredentials  bool   `json:"setCredentials"`
	UserName        string `json:"userName"`
	Password        string `json:"password"`
}

// server is IIS on this machine. Role fails when IIS is missing or the agent may not read its settings.
type server interface {
	Role() error
	Read(q query) (current, error)
	Apply(c change) error
}

type inputs struct {
	site, path, state, physicalPath, pool string
	creds                                 iis.Creds
}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	q := query{Site: in.site, Path: in.path, ApplicationPool: in.pool}
	if in.physicalPath != "" && iis.Local(in.physicalPath) {
		q.PhysicalPath = in.physicalPath
	}
	if in.creds.Mode == "specific_user" {
		q.Password = in.creds.Password
	}
	cur, err := s.Read(q)
	if err != nil {
		return fmt.Errorf("read the web application %s of the site %s: %w", in.path, in.site, err)
	}
	logCurrent(in, cur)
	c, what, err := plan(in, cur)
	if err != nil || c == nil {
		setOutputs(in, cur, c)
		return err
	}
	if err := r.Change(what, func() error { return s.Apply(*c) }); err != nil {
		return err
	}
	setOutputs(in, cur, c)
	return nil
}

// readInputs reads and checks every input before IIS is read. The password comes first, so it is masked
// before any other line is written.
func readInputs() (inputs, error) {
	var in inputs
	var err error
	if in.creds, err = iis.ReadCreds(); err != nil {
		return in, err
	}
	name, err := task.Required("name")
	if err != nil {
		return in, err
	}
	if in.path, err = iis.VirtualPath("name", name); err != nil {
		return in, err
	}
	if in.site, err = task.Required("site"); err != nil {
		return in, err
	}
	if err := iis.ObjectName("site", in.site); err != nil {
		return in, err
	}
	if in.state, err = task.Choice("state", "present", "absent"); err != nil {
		return in, err
	}
	in.state = cmp.Or(in.state, "present")
	if p := task.Input("physicalPath"); p != "" {
		if in.physicalPath, err = iis.PhysicalPath("physicalPath", p); err != nil {
			return in, err
		}
	}
	if in.pool = task.Input("applicationPool"); in.pool != "" {
		if err := iis.ObjectName("applicationPool", in.pool); err != nil {
			return in, err
		}
	}
	return in, nil
}

func logCurrent(in inputs, cur current) {
	switch {
	case !cur.SiteExists:
		task.Log("Site %s: not found", in.site)
	case !cur.Exists:
		task.Log("Web application %s in the site %s: not found", in.path, in.site)
	default:
		task.Log("Web application %s in the site %s: folder %s, application pool %s, connects %s", in.path, in.site,
			cur.PhysicalPath, pool(cur), iis.DescribeUser(cur.UserName))
	}
}

// pool is the application's pool, or the site's default one when the application names none.
func pool(cur current) string { return cmp.Or(cur.ApplicationPool, cur.DefaultPool) }

// plan returns the one change that brings the application to the inputs and its log text, or nil when it
// is as asked. Every error comes before the change.
func plan(in inputs, cur current) (*change, string, error) {
	base := change{Site: in.site, Path: in.path}
	if in.state == "absent" {
		if !cur.Exists {
			return nil, "", nil
		}
		base.Action = "remove"
		return &base, fmt.Sprintf("remove the web application %s from the site %s", in.path, in.site), nil
	}
	if !cur.SiteExists {
		return nil, "", fmt.Errorf("the site %s given in the input site does not exist; create it first", in.site)
	}
	var parts []string
	c := base
	c.Action = "set"
	if !cur.Exists {
		if in.physicalPath == "" {
			return nil, "", fmt.Errorf("the input physicalPath is needed to create the web application %s", in.path)
		}
		c.Action = "add"
		parts = append(parts, "at "+in.physicalPath)
		c.PhysicalPath = in.physicalPath
	} else if in.physicalPath != "" && !iis.SamePath(cur.PhysicalPath, in.physicalPath) && !iis.SamePath(cur.ExpandedPath, in.physicalPath) {
		parts = append(parts, fmt.Sprintf("folder %s, not %s", in.physicalPath, cur.PhysicalPath))
		c.PhysicalPath = in.physicalPath
	}
	if c.PhysicalPath != "" && iis.Local(c.PhysicalPath) && !cur.FolderExists {
		return nil, "", fmt.Errorf("the folder %s given in the input physicalPath does not exist; create it first", c.PhysicalPath)
	}
	if in.pool != "" && (!cur.Exists || !strings.EqualFold(pool(cur), in.pool)) {
		if !cur.PoolExists {
			return nil, "", fmt.Errorf("the application pool %s given in the input applicationPool does not exist; create it first", in.pool)
		}
		if cur.Exists {
			parts = append(parts, fmt.Sprintf("application pool %s, not %s", in.pool, pool(cur)))
		} else {
			parts = append(parts, "in the application pool "+in.pool)
		}
		c.ApplicationPool = in.pool
	}
	user := cur.UserName
	if !cur.Exists {
		user = "" // a new application starts with pass-through
	}
	if what := iis.CredsChange(in.creds, user, cur.Exists && cur.PasswordSame); what != "" {
		parts = append(parts, what)
		c.SetCredentials = true
		if in.creds.Mode == "specific_user" {
			c.UserName, c.Password = in.creds.User, in.creds.Password
		}
	}
	if !cur.Exists {
		return &c, fmt.Sprintf("create the web application %s in the site %s %s", in.path, in.site, strings.Join(parts, ", ")), nil
	}
	if len(parts) == 0 {
		return nil, "", nil
	}
	return &c, fmt.Sprintf("change the web application %s in the site %s: %s", in.path, in.site, strings.Join(parts, "; ")), nil
}

// setOutputs sets the application's settings as they are after the run; nothing when it is absent.
func setOutputs(in inputs, cur current, c *change) {
	if in.state == "absent" || (!cur.Exists && c == nil) {
		return
	}
	path, p, user := cur.PhysicalPath, pool(cur), cur.UserName
	if c != nil {
		path = cmp.Or(c.PhysicalPath, path)
		p = cmp.Or(c.ApplicationPool, p)
		if c.SetCredentials {
			user = c.UserName
		}
	}
	task.SetOutput("physicalPath", path)
	task.SetOutput("applicationPool", p)
	task.SetOutput("connectAs", iis.ConnectAs(user))
	task.SetOutput("username", user)
}

var errWindowsOnly = errors.New("WinIisWebApplication runs on Windows agents only")
