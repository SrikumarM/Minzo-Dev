// SPDX-License-Identifier: Apache-2.0

package template

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

// run expands files, keyed "alias:path"; the root is "self:pipeline.yml". Each alias is
// pinned to a commit named after it.
func run(t *testing.T, files map[string]string, opts ...func(*Input)) (Result, []diag.Diagnostic) {
	t.Helper()
	src := ytree.DirSource{}
	repos := map[string]PinnedRepo{}
	for key, text := range files {
		alias, p, _ := strings.Cut(key, ":")
		if _, ok := src[alias]; !ok {
			src[alias] = ytree.DirRepo{Dir: t.TempDir(), SHA: "sha-" + alias}
			repos[alias] = PinnedRepo{Repo: ytree.Repo{Alias: alias}, SHA: "sha-" + alias}
		}
		full := filepath.Join(src[alias].Dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return expandRoot(t, src, repos, "pipeline.yml", opts...)
}

func expandRoot(t *testing.T, src ytree.DirSource, repos map[string]PinnedRepo, file string, opts ...func(*Input)) (Result, []diag.Diagnostic) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(src["self"].Dir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	var l diag.List
	budget := &ytree.Budget{}
	root := ytree.Parse(file, data, budget, &l)
	if root == nil {
		t.Fatalf("root does not parse: %v", l.Items())
	}
	in := Input{File: file, Root: root, Source: src, Repos: repos, Budget: budget,
		Variables: map[string]string{"Build.SourceBranch": "refs/heads/main", "Build.Reason": "IndividualCI"}}
	for _, o := range opts {
		o(&in)
	}
	return Expand(in, &l), l.Items()
}

// ok expands files and fails the test on any diagnostic.
func ok(t *testing.T, files map[string]string, opts ...func(*Input)) Result {
	t.Helper()
	res, ds := run(t, files, opts...)
	if len(ds) != 0 || res.Tree == nil {
		t.Fatalf("diagnostics: %v", ds)
	}
	return res
}

// fails expands files and checks the one diagnostic it expects, as "file:line:col: message"
// where the message only needs to start with the given text.
func fails(t *testing.T, files map[string]string, want string, opts ...func(*Input)) {
	t.Helper()
	res, ds := run(t, files, opts...)
	if res.Tree != nil {
		t.Fatalf("expansion succeeded, want %q", want)
	}
	for _, d := range ds {
		if strings.HasPrefix(d.String(), want) {
			return
		}
	}
	t.Fatalf("diagnostics %v, want one starting %q", ds, want)
}

// show prints a tree in flow style, without positions.
func show(n *ytree.Node) string {
	switch n.Kind {
	case ytree.Map:
		parts := make([]string, len(n.Pairs))
		for i, p := range n.Pairs {
			parts[i] = p.Key.Value + ": " + show(p.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case ytree.List:
		parts := make([]string, len(n.Items))
		for i, it := range n.Items {
			parts[i] = show(it)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	if n.Tag == ytree.TagStr && (n.Value == "" || strings.ContainsAny(n.Value, ",:{}[] ")) {
		return "'" + n.Value + "'"
	}
	return n.Value
}

// key returns the shown value of a root key.
func key(res Result, k string) string {
	if n := res.Tree.Get(k); n != nil {
		return show(n)
	}
	return "<none>"
}

func sorted(m map[string]diag.Pos) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+" <- "+v.String())
	}
	sort.Strings(out)
	return out
}
