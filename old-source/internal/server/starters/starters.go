// SPDX-License-Identifier: Apache-2.0

// Package starters holds the pipeline templates the New pipeline wizard offers (ADR 0026): an
// index and one YAML text per starter, embedded and served read-only. A text is <id>.yml.txt: the
// extension keeps the licence header check off a file that a user commits to their own repository.
// The server never writes a starter to a repository; the user commits it.
package starters

import (
	"embed"
	"encoding/json"
	"slices"
)

//go:embed starters.json *.yml.txt
var files embed.FS

// ExistingID is the entry for a file already in the repository. It has no content.
const ExistingID = "existing"

// Icons are the generic glyph names a starter may use; the web UI maps each to an icon.
var Icons = []string{"code", "package", "braces", "container", "layers", "terminal", "file"}

// Starter is one entry of the index.
type Starter struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Order       int    `json:"order"`
}

// List returns the starters in their fixed order.
func List() []Starter {
	var out []Starter
	data, err := files.ReadFile("starters.json")
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		panic("starters: bad index: " + err.Error()) // the index is embedded and tested
	}
	slices.SortFunc(out, func(a, b Starter) int { return a.Order - b.Order })
	return out
}

// Content returns the YAML of starter id. ok is false for an unknown id and for ExistingID.
func Content(id string) (content string, ok bool) {
	if id == ExistingID || !slices.ContainsFunc(List(), func(s Starter) bool { return s.ID == id }) {
		return "", false
	}
	data, err := files.ReadFile(id + ".yml.txt")
	if err != nil {
		panic("starters: " + err.Error()) // every indexed starter has its file, which a test checks
	}
	return string(data), true
}
