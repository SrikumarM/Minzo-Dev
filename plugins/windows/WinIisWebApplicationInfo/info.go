// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

// app is one web application: the list script fills all but Name and ConnectAs. The password is never read.
type app struct {
	Name             string `json:"name"`
	Site             string `json:"site"`
	Path             string `json:"path"`
	ApplicationPool  string `json:"applicationPool"`
	PhysicalPath     string `json:"physicalPath"`
	EnabledProtocols string `json:"enabledProtocols"`
	ConnectAs        string `json:"connectAs"`
	Username         string `json:"username"`
}

// listResult is the list script's result. Its items decode from a JSON array or from one object, as
// PowerShell 5.1 can write a one-item list.
type listResult struct {
	Items oneOrMany `json:"items"`
}

type oneOrMany []app

func (l *oneOrMany) UnmarshalJSON(b []byte) error {
	if b = bytes.TrimSpace(b); len(b) > 0 && b[0] == '{' {
		var a app
		err := json.Unmarshal(b, &a)
		*l = oneOrMany{a}
		return err
	}
	return json.Unmarshal(b, (*[]app)(l))
}

// server is IIS on this machine. Role fails when IIS is missing or the agent may not read its settings;
// List returns every web application of every site, without the sites' root applications.
type server interface {
	Role() error
	List() ([]app, error)
}

func run(s server) error {
	var path, site string
	var err error
	if n := task.Input("name"); n != "" {
		if path, err = iis.VirtualPath("name", n); err != nil {
			return err
		}
	}
	if site = task.Input("site"); site != "" {
		if err := iis.ObjectName("site", site); err != nil {
			return err
		}
	}
	if err := s.Role(); err != nil {
		return err
	}
	all, err := s.List()
	if err != nil {
		return err
	}
	apps := []app{}
	for _, a := range all {
		if (site != "" && !strings.EqualFold(a.Site, site)) || (path != "" && !strings.EqualFold(a.Path, path)) {
			continue
		}
		a.Name = strings.TrimPrefix(a.Path, "/")
		a.ConnectAs = iis.ConnectAs(a.Username)
		apps = append(apps, a)
	}
	task.Log("Found %d web applications", len(apps))
	return infoout.Write("WinIisWebApplicationInfo", map[string]any{"applications": apps},
		map[string]string{"exists": strconv.FormatBool(len(apps) > 0), "count": strconv.Itoa(len(apps))})
}

var errWindowsOnly = errors.New("WinIisWebApplicationInfo runs on Windows agents only")
