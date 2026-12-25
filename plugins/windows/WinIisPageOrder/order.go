// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// query names the default documents of one website or application, as the scripts take it.
type query struct {
	Site     string `json:"site"`
	Path     string `json:"path"`     // the application's path, such as / or /shop/admin
	Location string `json:"location"` // the applicationHost.config location, such as Default Web Site/shop
}

// documents is the defaultDocument section: whether it is on, and its files in order.
type documents struct {
	Enabled bool     `json:"enabled"`
	Files   []string `json:"files"`
}

// state is what the read script reports. Effective is what the website serves with, web.config files
// included; Host is applicationHost.config alone, where the task writes.
type state struct {
	Site      bool       `json:"site"`
	App       bool       `json:"app"`
	SiteName  string     `json:"siteName"` // as IIS spells them
	AppPath   string     `json:"appPath"`
	Effective *documents `json:"effective"`
	Host      *documents `json:"host"`
}

// server is the IIS of this machine. Apply replaces the list at q's location with files.
type server interface {
	Role() error
	Read(q query) (*state, error)
	Apply(q query, files []string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

func run(r *task.Run, s server) error {
	q, want, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	st, err := s.Read(q)
	if err != nil {
		return err
	}
	if err := found(q, st); err != nil {
		return err
	}
	q = canonical(q, st.SiteName, st.AppPath)
	e := st.Effective
	task.Log("Default documents of %s: %s", q.Location, strings.Join(e.Files, ", "))
	if !e.Enabled {
		task.Warning(fmt.Sprintf("Default documents are turned off for %s; IIS keeps the list but does not use it", q.Location))
	}
	if !slices.Equal(e.Files, want) {
		if !slices.Equal(e.Files, st.Host.Files) {
			return fmt.Errorf("the input pageOrder: a web.config of %s sets its own default documents, which override applicationHost.config; change them in that web.config", q.Location)
		}
		err := ready.Change(r, fmt.Sprintf("set the default documents of %s to %s", q.Location, strings.Join(want, ", ")), s.Ready, func() error {
			if err := s.Apply(q, want); err != nil {
				return err
			}
			// A web.config can set the list again after applicationHost.config; then the write did nothing.
			now, err := s.Read(q)
			if err != nil {
				return err
			}
			if found(q, now) != nil || !slices.Equal(now.Effective.Files, want) {
				return fmt.Errorf("IIS still uses other default documents for %s; a web.config there sets them, so change them in it", q.Location)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	task.SetOutput("pageOrder", strings.Join(want, ","))
	return nil
}

// found fails when the site or application is missing or IIS gave no settings.
func found(q query, st *state) error {
	switch {
	case st == nil || !st.Site:
		return fmt.Errorf("the website %s does not exist in IIS", q.Site)
	case !st.App:
		return fmt.Errorf("the website %s has no application %s", q.Site, strings.TrimPrefix(q.Path, "/"))
	case st.Effective == nil || st.Host == nil:
		return fmt.Errorf("IIS gave no default document settings for %s", q.Location)
	}
	return nil
}

// canonical returns q with the site name and application path as IIS spells them, so a write goes into
// the location IIS already has rather than a second one differing only in case.
func canonical(q query, site, path string) query {
	if site == "" || path == "" {
		return q
	}
	q.Site, q.Path, q.Location = site, path, site
	if path != "/" {
		q.Location += path
	}
	return q
}

// readInputs reads and checks every input, before IIS is read.
func readInputs() (query, []string, error) {
	var q query
	site, err := task.Required("site")
	if err != nil {
		return q, nil, err
	}
	if err := name("site", site); err != nil {
		return q, nil, err
	}
	app, err := appPath(task.Input("application"))
	if err != nil {
		return q, nil, err
	}
	if _, err := task.Required("pageOrder"); err != nil {
		return q, nil, err
	}
	var files []string
	for _, f := range task.List("pageOrder") {
		if err := page(f); err != nil {
			return q, nil, err
		}
		if slices.ContainsFunc(files, func(o string) bool { return strings.EqualFold(o, f) }) {
			return q, nil, fmt.Errorf("the input pageOrder holds %s twice", f)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return q, nil, fmt.Errorf("the input pageOrder holds no file name; give at least one, such as index.html")
	}
	q = query{Site: site, Path: "/" + app, Location: site}
	if app != "" {
		q.Location += "/" + app
	}
	return q, files, nil
}

// badPage holds what a default document name may not hold: the characters Windows refuses in a file name,
// and the signs PowerShell or a shell treat specially.
const badPage = "\\/:*?\"<>|$;&%'`"

// page fails when v is not a plain file name.
func page(v string) error {
	if err := check.Line("pageOrder", v); err != nil {
		return err
	}
	if strings.HasPrefix(v, "-") || strings.ContainsAny(v, badPage) || len(v) > 255 || strings.Trim(v, ". ") == "" || strings.HasSuffix(v, ".") {
		return fmt.Errorf("the input pageOrder holds %q; a file name cannot start with - or end with a dot, be longer than 255 characters or hold any of %s", v, badPage)
	}
	return nil
}

// badName holds what a site or application name may not hold: path, wildcard and quote characters, and
// the signs PowerShell or a shell treat specially. The values reach PowerShell only as data; this keeps
// names plain.
const badName = "\\/?*[]:;@&=+$,|\"<>%'`"

// name fails when v, a site name or one segment of an application path, is not a plain name.
func name(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.HasPrefix(v, "-") || strings.ContainsAny(v, badName) || len(v) > 255 || strings.Trim(v, ". ") == "" {
		return fmt.Errorf("the input %s holds %q; a name cannot start with -, be only dots and spaces, be longer than 255 characters or hold any of %s", input, v, badName)
	}
	return nil
}

// appPath checks an application path, such as shop/admin, and returns it without leading or trailing slashes.
func appPath(v string) (string, error) {
	v = strings.Trim(v, "/")
	if v == "" {
		return "", nil
	}
	for _, seg := range strings.Split(v, "/") {
		if err := name("application", seg); err != nil {
			return "", err
		}
	}
	return v, nil
}
