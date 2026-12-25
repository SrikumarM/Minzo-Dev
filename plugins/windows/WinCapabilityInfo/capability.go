// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// detailLimit is how many matching capabilities get their display name, description and sizes: DISM reads
// those one capability at a time, about a second each, and a machine lists over a thousand capabilities.
// shortcut: above the limit only name and state are given; raise it if pipelines need details of more.
const detailLimit = 25

// query is what the read script takes. Regex is a .NET regular expression the names must match; the Go
// syntax built here (quoted text, .*, ., (?is), (?:|)) means the same in .NET.
type query struct {
	Regex       string   `json:"regex"`
	Sources     []string `json:"sources"`
	LimitAccess bool     `json:"limitAccess"`
	LogLevel    string   `json:"logLevel"` // a name of the Dism module's LogLevel; "" keeps its default
	LogPath     string   `json:"logPath"`
	Limit       int      `json:"limit"`
}

// capability is one capability in the result.
type capability struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	DisplayName  string `json:"displayName"`
	Description  string `json:"description"`
	DownloadSize int64  `json:"downloadSize"`
	InstallSize  int64  `json:"installSize"`
}

// listing is what the read script returns: the matches, with details when they were at most q.Limit.
type listing struct {
	Detailed     bool         `json:"detailed"`
	Capabilities []capability `json:"capabilities"`
}

// system reads the capabilities of the running Windows through DISM.
type system interface {
	Capabilities(q query) (listing, error)
}

// pattern is the names as one regular expression: each a wildcard (* any text, ? one character), without case.
func pattern(names []string) string {
	alts := make([]string, len(names))
	for i, n := range names {
		alts[i] = strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(strings.ToValidUTF8(n, "\uFFFD")))
	}
	return "(?is)^(?:" + strings.Join(alts, "|") + ")$"
}

func readInputs() (q query, err error) {
	names := task.List("name")
	for _, n := range names {
		if err := check.Line("name", n); err != nil {
			return q, err
		}
		if len(n) > 256 {
			return q, fmt.Errorf("the input name holds %q, longer than 256 characters", n[:40]+"...")
		}
	}
	if len(names) == 0 {
		names = []string{"*"}
	}
	q.Regex, q.Limit = pattern(names), detailLimit
	q.Sources = task.List("source")
	for _, s := range q.Sources {
		if err := check.Line("source", s); err != nil {
			return q, err
		}
		if len(s) > 1024 {
			return q, fmt.Errorf("the input source holds a path longer than 1024 characters")
		}
	}
	if q.LimitAccess, _, err = task.Bool("disableWindowsUpdate"); err != nil {
		return q, err
	}
	level, err := task.Choice("logLevel", "0", "1", "2", "3")
	if err != nil {
		return q, err
	}
	// Get-WindowsCapability -LogLevel takes these three names only; it has no debug level.
	q.LogLevel = map[string]string{"0": "Errors", "1": "Warnings", "2": "WarningsInfo", "3": "WarningsInfo"}[level]
	if level == "3" {
		task.Warning("logLevel 3 (debug) is not offered when reading capabilities; level 2 (errors, warnings and information) is used")
	}
	if q.LogPath = task.Input("logPath"); q.LogPath != "" {
		if err := check.Path("logPath", q.LogPath); err != nil {
			return q, err
		}
	}
	return q, nil
}

func run(s system) error {
	q, err := readInputs()
	if err != nil {
		return err
	}
	l, err := s.Capabilities(q)
	if err != nil {
		return fmt.Errorf("read the capabilities: %w", err)
	}
	if l.Capabilities == nil {
		l.Capabilities = []capability{}
	}
	task.Log("Found %d capabilities", len(l.Capabilities))
	if !l.Detailed {
		task.Log("Over %d capabilities match, so only their names and states are read; name fewer for display names, descriptions and sizes", detailLimit)
	}
	exists := len(l.Capabilities) > 0
	return infoout.Write("WinCapabilityInfo", map[string]any{"exists": exists, "capabilities": l.Capabilities},
		map[string]string{"exists": strconv.FormatBool(exists), "count": strconv.Itoa(len(l.Capabilities))})
}
