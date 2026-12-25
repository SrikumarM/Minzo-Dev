// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// feature is one Windows feature in the result. On a client Windows only name, displayName, installed,
// installState and featureType are set; the rest are Windows Server's Server Manager fields.
type feature struct {
	Name                      string         `json:"name"`
	DisplayName               string         `json:"displayName"`
	Description               string         `json:"description"`
	Installed                 bool           `json:"installed"`
	InstallState              string         `json:"installState"`
	FeatureType               string         `json:"featureType"`
	Path                      string         `json:"path"`
	Depth                     int            `json:"depth"`
	Parent                    string         `json:"parent"`
	DependsOn                 []string       `json:"dependsOn"`
	SubFeatures               []string       `json:"subFeatures"`
	SystemService             []string       `json:"systemService"`
	ServerComponentDescriptor string         `json:"serverComponentDescriptor"`
	BestPracticesModelID      string         `json:"bestPracticesModelId"`
	EventQuery                string         `json:"eventQuery"`
	PostConfigurationNeeded   bool           `json:"postConfigurationNeeded"`
	AdditionalInfo            map[string]any `json:"additionalInfo"`
}

// optional is one client optional feature as Win32_OptionalFeature gives it.
type optional struct {
	Name         string `json:"name"`
	Caption      string `json:"caption"`
	InstallState int    `json:"installState"`
}

// system is the machine's feature store: Server Manager on Windows Server, the optional features on a
// client, as WinFeature reads them.
type system interface {
	Server() bool
	ServerFeatures() ([]feature, error)
	OptionalFeatures() ([]optional, error)
}

// clientStates names Win32_OptionalFeature's InstallState with Server Manager's words.
var clientStates = map[int]string{1: "Installed", 2: "Available", 3: "Removed"}

func fromOptional(o optional) feature {
	st, ok := clientStates[o.InstallState]
	if !ok {
		st = "Unknown"
	}
	return feature{Name: o.Name, DisplayName: o.Caption, Installed: o.InstallState == 1, InstallState: st, FeatureType: "Optional Feature",
		DependsOn: []string{}, SubFeatures: []string{}, SystemService: []string{}, AdditionalInfo: map[string]any{}}
}

// wildcard is pattern as a regular expression: * any text, ? one character, the rest literal, without case.
func wildcard(pattern string) *regexp.Regexp {
	return regexp.MustCompile("(?is)^" + strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(strings.ToValidUTF8(pattern, "\uFFFD"))) + "$")
}

func readInputs() (string, error) {
	n := task.Input("name")
	if err := check.Line("name", n); err != nil {
		return "", err
	}
	if len(n) > 256 {
		return "", fmt.Errorf("the input name is %d characters long; a feature name has at most 256", len(n))
	}
	if n == "" {
		n = "*"
	}
	return n, nil
}

func run(s system) error {
	pattern, err := readInputs()
	if err != nil {
		return err
	}
	var all []feature
	if s.Server() {
		if all, err = s.ServerFeatures(); err != nil {
			return fmt.Errorf("read the Windows features: %w", err)
		}
	} else {
		task.Log("This machine is not Windows Server, so the result lists its optional features, as WinFeature changes them")
		opts, err := s.OptionalFeatures()
		if err != nil {
			return fmt.Errorf("read the optional features: %w", err)
		}
		for _, o := range opts {
			all = append(all, fromOptional(o))
		}
		// Server Manager lists features as a tree; the optional features come in no order.
		slices.SortFunc(all, func(a, b feature) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	re := wildcard(pattern)
	features := []feature{}
	for _, f := range all {
		if re.MatchString(f.Name) {
			features = append(features, f)
		}
	}
	task.Log("Found %d features", len(features))
	exists := len(features) > 0
	return infoout.Write("WinFeatureInfo", map[string]any{"exists": exists, "features": features},
		map[string]string{"exists": strconv.FormatBool(exists), "count": strconv.Itoa(len(features))})
}
