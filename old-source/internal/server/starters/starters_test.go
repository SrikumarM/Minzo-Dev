// SPDX-License-Identifier: Apache-2.0

package starters

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/compiler"
)

type memSource string

func (m memSource) ReadFile(_ ytree.Repo, _, path string) ([]byte, error) {
	if path != "pipeline.yml" {
		return nil, fs.ErrNotExist
	}
	return []byte(m), nil
}

// anyResolver knows every pool, environment and connection, so a starter fails only on its own text.
type anyResolver struct{}

func (anyResolver) Pin(ytree.Repo, string) (string, error) { return "", errors.New("no repositories") }
func (anyResolver) PoolExists(string) bool                 { return true }
func (anyResolver) EnvironmentExists(string) bool          { return true }
func (anyResolver) CheckConnection(string, string) error   { return nil }

func TestIndex(t *testing.T) {
	var ids []string
	for _, s := range List() {
		ids = append(ids, s.ID)
		if s.Title == "" || s.Description == "" || !slices.Contains(Icons, s.Icon) {
			t.Errorf("starter %q: title %q, description %q, icon %q", s.ID, s.Title, s.Description, s.Icon)
		}
	}
	if want := []string{"go", "node", "python", "container-image", "multi-stage", "starter", "existing"}; !slices.Equal(ids, want) {
		t.Errorf("order = %v, want %v: languages first, then starter, existing last", ids, want)
	}
	// Every file is indexed and every index entry but the existing-file one has its file.
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".yml.txt"); ok && !slices.Contains(ids, id) {
			t.Errorf("%s is not in the index", e.Name())
		}
	}
	for _, id := range ids {
		c, ok := Content(id)
		if ok != (id != ExistingID) || ok && c == "" {
			t.Errorf("Content(%q) = %d bytes, %v", id, len(c), ok)
		}
	}
	if _, ok := Content("nope"); ok {
		t.Error("an unknown id has content")
	}
	if _, ok := Content("../starters"); ok {
		t.Error("a path is an id")
	}
}

func TestEveryStarterCompiles(t *testing.T) {
	c, err := compiler.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range List() {
		content, ok := Content(s.ID)
		if !ok {
			continue
		}
		t.Run(s.ID, func(t *testing.T) {
			res := c.Compile(compiler.Context{File: "pipeline.yml", Commit: strings.Repeat("a", 40), Ref: "refs/heads/main"},
				memSource(content), anyResolver{})
			if res.Plan == nil {
				t.Fatalf("does not compile: %v", res.Diagnostics)
			}
			for _, d := range res.Diagnostics {
				t.Errorf("diagnostic: %v", d)
			}
		})
	}
}

// deny names third-party products. This file is the only place that holds them; the longer names
// are split so the brand check of internal/lint does not match them here.
var deny = regexp.MustCompile(`(?i)\b(` + strings.Join([]string{
	"git" + "hub", "git" + "lab", "bit" + "bucket", "jen" + "kins", "circle" + "ci", "travis", "team" + "city", "bam" + "boo",
	"build" + "kite", "app" + "veyor", "azure", "aws", "amazon", "gcp", "google cloud", "ver" + "cel", "netlify", "heroku",
	"devops",
}, "|") + `)\b`)

func TestNoThirdPartyNames(t *testing.T) {
	if !deny.MatchString("Runs on "+"Git"+"Hub") || deny.MatchString("draws and laws") {
		t.Fatal("the deny list does not match as intended")
	}
	for _, s := range List() {
		text := s.ID + "\n" + s.Title + "\n" + s.Description
		if c, ok := Content(s.ID); ok {
			text += "\n" + c
		}
		if m := deny.FindString(text); m != "" {
			t.Errorf("starter %q names %q", s.ID, m)
		}
	}
}
