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

// dir is one virtual directory. The list script gives Name as the directory's path in its application,
// such as /images; run turns it into images and sets Path and ConnectAs. The password is never read.
type dir struct {
	Name         string `json:"name"`
	Site         string `json:"site"`
	Application  string `json:"application"`
	Path         string `json:"path"` // under the site, such as /shop/api/images
	PhysicalPath string `json:"physicalPath"`
	ConnectAs    string `json:"connectAs"`
	Username     string `json:"username"`
}

// listResult is the list script's result. Its items decode from a JSON array or from one object, as
// PowerShell 5.1 can write a one-item list.
type listResult struct {
	Items oneOrMany `json:"items"`
}

type oneOrMany []dir

func (l *oneOrMany) UnmarshalJSON(b []byte) error {
	if b = bytes.TrimSpace(b); len(b) > 0 && b[0] == '{' {
		var d dir
		err := json.Unmarshal(b, &d)
		*l = oneOrMany{d}
		return err
	}
	return json.Unmarshal(b, (*[]dir)(l))
}

// server is IIS on this machine. Role fails when IIS is missing or the agent may not read its settings;
// List returns every virtual directory of every application, without the applications' root directories.
type server interface {
	Role() error
	List() ([]dir, error)
}

func run(s server) error {
	var name, site, application string
	var err error
	if n := task.Input("name"); n != "" {
		if name, err = iis.VirtualPath("name", n); err != nil {
			return err
		}
	}
	if site = task.Input("site"); site != "" {
		if err := iis.ObjectName("site", site); err != nil {
			return err
		}
	}
	if application = task.Input("application"); application != "" && application != "/" {
		if application, err = iis.VirtualPath("application", application); err != nil {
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
	dirs := []dir{}
	for _, d := range all {
		if (site != "" && !strings.EqualFold(d.Site, site)) || (application != "" && !strings.EqualFold(d.Application, application)) ||
			(name != "" && !strings.EqualFold(d.Name, name)) {
			continue
		}
		d.Path = strings.TrimSuffix(d.Application, "/") + d.Name
		d.Name = strings.TrimPrefix(d.Name, "/")
		d.ConnectAs = iis.ConnectAs(d.Username)
		dirs = append(dirs, d)
	}
	task.Log("Found %d virtual directories", len(dirs))
	return infoout.Write("WinIisVirtualDirectoryInfo", map[string]any{"directories": dirs},
		map[string]string{"exists": strconv.FormatBool(len(dirs) > 0), "count": strconv.Itoa(len(dirs))})
}

var errWindowsOnly = errors.New("WinIisVirtualDirectoryInfo runs on Windows agents only")
