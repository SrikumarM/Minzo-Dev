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

// query is what the read script looks up: the directory, and the folder the inputs name, so one read can
// tell whether it exists. Password, when given, is only compared; it never comes back.
type query struct {
	Site         string `json:"site"`
	Application  string `json:"application"`
	Path         string `json:"path"`
	PhysicalPath string `json:"physicalPath,omitempty"`
	Password     string `json:"password,omitempty"`
}

// current is the virtual directory as the read script reports it.
type current struct {
	SiteExists   bool   `json:"siteExists"`
	AppExists    bool   `json:"appExists"`
	Exists       bool   `json:"exists"`
	PhysicalPath string `json:"physicalPath"`
	ExpandedPath string `json:"expandedPath"`
	UserName     string `json:"userName"`
	PasswordSame bool   `json:"passwordSame"`
	FolderExists bool   `json:"folderExists"`
}

// change is one call of the apply script: add, set or remove. An empty PhysicalPath is left as it is;
// SetCredentials writes UserName and Password.
type change struct {
	Action         string `json:"action"`
	Site           string `json:"site"`
	Application    string `json:"application"`
	Path           string `json:"path"`
	PhysicalPath   string `json:"physicalPath,omitempty"`
	SetCredentials bool   `json:"setCredentials"`
	UserName       string `json:"userName"`
	Password       string `json:"password"`
}

// server is IIS on this machine. Role fails when IIS is missing or the agent may not read its settings.
type server interface {
	Role() error
	Read(q query) (current, error)
	Apply(c change) error
}

type inputs struct {
	site, app, path, state, physicalPath string
	creds                                iis.Creds
}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	q := query{Site: in.site, Application: in.app, Path: in.path}
	if in.physicalPath != "" && iis.Local(in.physicalPath) {
		q.PhysicalPath = in.physicalPath
	}
	if in.creds.Mode == "specific_user" {
		q.Password = in.creds.Password
	}
	cur, err := s.Read(q)
	if err != nil {
		return fmt.Errorf("read the virtual directory %s: %w", in.where(), err)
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

// where names the directory in log lines: its path, the application unless it is the root, and the site.
func (in inputs) where() string {
	if in.app == "/" {
		return fmt.Sprintf("%s in the site %s", in.path, in.site)
	}
	return fmt.Sprintf("%s of the application %s in the site %s", in.path, in.app, in.site)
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
	in.app = "/"
	if a := task.Input("application"); a != "" && a != "/" {
		if in.app, err = iis.VirtualPath("application", a); err != nil {
			return in, err
		}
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
	return in, nil
}

func logCurrent(in inputs, cur current) {
	switch {
	case !cur.SiteExists:
		task.Log("Site %s: not found", in.site)
	case !cur.AppExists:
		task.Log("Application %s in the site %s: not found", in.app, in.site)
	case !cur.Exists:
		task.Log("Virtual directory %s: not found", in.where())
	default:
		task.Log("Virtual directory %s: folder %s, connects %s", in.where(), cur.PhysicalPath, iis.DescribeUser(cur.UserName))
	}
}

// plan returns the one change that brings the directory to the inputs and its log text, or nil when it is
// as asked. Every error comes before the change.
func plan(in inputs, cur current) (*change, string, error) {
	c := change{Site: in.site, Application: in.app, Path: in.path}
	if in.state == "absent" {
		if !cur.Exists {
			return nil, "", nil
		}
		c.Action = "remove"
		return &c, "remove the virtual directory " + in.where(), nil
	}
	if !cur.SiteExists {
		return nil, "", fmt.Errorf("the site %s given in the input site does not exist; create it first", in.site)
	}
	if !cur.AppExists {
		return nil, "", fmt.Errorf("the application %s given in the input application does not exist in the site %s; create it first", in.app, in.site)
	}
	var parts []string
	c.Action = "set"
	if !cur.Exists {
		if in.physicalPath == "" {
			return nil, "", fmt.Errorf("the input physicalPath is needed to create the virtual directory %s", in.path)
		}
		c.Action = "add"
		c.PhysicalPath = in.physicalPath
		parts = append(parts, "at "+in.physicalPath)
	} else if in.physicalPath != "" && !iis.SamePath(cur.PhysicalPath, in.physicalPath) && !iis.SamePath(cur.ExpandedPath, in.physicalPath) {
		c.PhysicalPath = in.physicalPath
		parts = append(parts, fmt.Sprintf("folder %s, not %s", in.physicalPath, cur.PhysicalPath))
	}
	if c.PhysicalPath != "" && iis.Local(c.PhysicalPath) && !cur.FolderExists {
		return nil, "", fmt.Errorf("the folder %s given in the input physicalPath does not exist; create it first", c.PhysicalPath)
	}
	user := cur.UserName
	if !cur.Exists {
		user = "" // a new directory starts with pass-through
	}
	if what := iis.CredsChange(in.creds, user, cur.Exists && cur.PasswordSame); what != "" {
		parts = append(parts, what)
		c.SetCredentials = true
		if in.creds.Mode == "specific_user" {
			c.UserName, c.Password = in.creds.User, in.creds.Password
		}
	}
	if !cur.Exists {
		return &c, fmt.Sprintf("create the virtual directory %s %s", in.where(), strings.Join(parts, ", ")), nil
	}
	if len(parts) == 0 {
		return nil, "", nil
	}
	return &c, fmt.Sprintf("change the virtual directory %s: %s", in.where(), strings.Join(parts, "; ")), nil
}

// setOutputs sets the directory's settings as they are after the run; nothing when it is absent.
func setOutputs(in inputs, cur current, c *change) {
	if in.state == "absent" || (!cur.Exists && c == nil) {
		return
	}
	path, user := cur.PhysicalPath, cur.UserName
	if c != nil {
		path = cmp.Or(c.PhysicalPath, path)
		if c.SetCredentials {
			user = c.UserName
		}
	}
	task.SetOutput("physicalPath", path)
	task.SetOutput("connectAs", iis.ConnectAs(user))
	task.SetOutput("username", user)
}

var errWindowsOnly = errors.New("WinIisVirtualDirectory runs on Windows agents only")
