// SPDX-License-Identifier: Apache-2.0

package ytree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
)

// dump prints a tree with the position of every node.
func dump(n *Node) string {
	var b strings.Builder
	var walk func(n *Node)
	walk = func(n *Node) {
		fmt.Fprintf(&b, "@%d:%d", n.Pos.Line, n.Pos.Col)
		switch n.Kind {
		case Scalar:
			fmt.Fprintf(&b, "%s%q", n.Tag, n.Value)
		case List:
			b.WriteString("[")
			for _, it := range n.Items {
				walk(it)
				b.WriteString(" ")
			}
			b.WriteString("]")
		case Map:
			b.WriteString("{")
			for _, p := range n.Pairs {
				walk(p.Key)
				b.WriteString(": ")
				walk(p.Value)
				b.WriteString(" ")
			}
			b.WriteString("}")
		}
	}
	walk(n)
	return b.String()
}

func parse(t *testing.T, src string) (*Node, []diag.Diagnostic) {
	t.Helper()
	var l diag.List
	n := Parse("p.yml", []byte(src), &Budget{}, &l)
	return n, l.Items()
}

func TestParseKeepsPositions(t *testing.T) {
	src := "stages:\n  - stage: Build\n    jobs:\n      - job: A\n        timeoutInMinutes: 10\n        enabled: true\n        note: ~\n        name: 'é: x'\n"
	n, ds := parse(t, src)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	want := `@1:1{@1:1!!str"stages": @2:3[@2:5{@2:5!!str"stage": @2:12!!str"Build" @3:5!!str"jobs": @4:7[@4:9{@4:9!!str"job": @4:14!!str"A" @5:9!!str"timeoutInMinutes": @5:27!!int"10" @6:9!!str"enabled": @6:18!!bool"true" @7:9!!str"note": @7:15!!null"~" @8:9!!str"name": @8:15!!str"é: x" } ] } ] }`
	if got := dump(n); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestParseColumnsCountCharacters(t *testing.T) {
	n, ds := parse(t, "a: 'éé'\nb: [ 'ü', x ]\n")
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if x := n.Get("b").Items[1]; x.Pos.Col != 11 {
		t.Fatalf("column %d, want 11 (characters, not bytes)", x.Pos.Col)
	}
}

func TestParseBOMAndCRLF(t *testing.T) {
	src := "steps:\n  - script: |\n      echo one\n      echo two\n    displayName: Two lines\n"
	plain, ds := parse(t, src)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	for name, variant := range map[string]string{
		"BOM":  "\xef\xbb\xbf" + src,
		"CRLF": strings.ReplaceAll(src, "\n", "\r\n"),
		"both": "\xef\xbb\xbf" + strings.ReplaceAll(src, "\n", "\r\n"),
	} {
		n, ds := parse(t, variant)
		if len(ds) != 0 {
			t.Fatalf("%s: %v", name, ds)
		}
		if dump(n) != dump(plain) {
			t.Fatalf("%s: got\n%s\nwant\n%s", name, dump(n), dump(plain))
		}
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name, src string
		line, col int
		want      string
	}{
		{"duplicate key", "a: 1\nb: 2\na: 3\n", 3, 1, "duplicate key 'a'; it is already set on line 1"},
		{"keys are case-sensitive", "a: 1\nA: 2\n", 0, 0, ""},
		{"tab in indentation", "steps:\n\t- script: x\n", 2, 1, "tab in indentation"},
		{"two documents", "a: 1\n---\nb: 2\n", 2, 1, "one YAML document"},
		{"merge key", "base: &b {x: 1}\nuse:\n  <<: *b\n", 3, 3, "merge keys ('<<') are not supported"},
		{"explicit tag", "a: !!str 1\n", 1, 4, "explicit tags such as '!!str' are not supported"},
		{"custom tag", "a: !Ref x\n", 1, 4, "explicit tags such as '!Ref' are not supported"},
		{"empty", "", 1, 1, "file is empty"},
		{"comments only", "# nothing\n  # here\n", 1, 1, "file is empty"},
		{"syntax error", "a: 1\n  b: 2\n", 2, 1, "YAML syntax error: mapping values are not allowed"},
		{"parser error", "steps: []\n  bad: 2\n", 2, 1, "YAML syntax error: did not find expected key"},
		{"unclosed flow list", "a: 1\nb: [1, 2\nc: 3\n", 2, 1, "YAML syntax error: did not find expected ',' or ']'"},
		{"parser error on line 1", "- a\nb: c\n", 2, 1, "YAML syntax error: did not find expected '-' indicator"},
		{"mapping key", "? [a, b]\n: 1\n", 1, 3, "a mapping key must be a scalar"},
		{"invalid UTF-8", "a: \xff\n", 1, 1, "not valid UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, ds := parse(t, tt.src)
			if tt.want == "" {
				if len(ds) != 0 || n == nil {
					t.Fatalf("want no error, got %v", ds)
				}
				return
			}
			if n != nil || len(ds) != 1 {
				t.Fatalf("want one error and no tree, got %v", ds)
			}
			d := ds[0]
			if d.Line != tt.line || d.Col != tt.col || !strings.Contains(d.Message, tt.want) {
				t.Fatalf("got %s, want %d:%d %q", d, tt.line, tt.col, tt.want)
			}
		})
	}
}

func TestParseAliasCap(t *testing.T) {
	// Each level doubles the nodes: 2^14 leaves is past the 10,000 cap.
	var b strings.Builder
	b.WriteString("l0: &l0 [x, x]\n")
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&b, "l%d: &l%d [*l%d, *l%d]\n", i, i, i-1, i-1)
	}
	b.WriteString("use: *l13\n")
	n, ds := parse(t, b.String())
	if n != nil || len(ds) == 0 {
		t.Fatalf("want the alias cap error, got %v", ds)
	}
	if d := ds[0]; d.Line != 11 || d.Col != 17 || !strings.Contains(d.Message, "limit of 10000 nodes made by aliases") {
		t.Fatalf("got %s", d)
	}

	// The cap holds across the files of one run.
	var l diag.List
	budget := &Budget{Aliased: MaxAliased - 1}
	if Parse("a.yml", []byte("x: &x [1, 2]\ny: *x\n"), budget, &l) != nil {
		t.Fatalf("want the alias cap error from the shared budget, got %v", l.Items())
	}

	// A small alias is fine and keeps the anchored text's positions.
	n, ds = parse(t, "base: &b {x: 1}\nuse: *b\n")
	if len(ds) != 0 || n.Get("use").Get("x").Pos.Line != 1 {
		t.Fatalf("got %v %s", ds, dump(n))
	}
}

func TestParseSizeCap(t *testing.T) {
	var l diag.List
	budget := &Budget{Bytes: MaxBytes - 3}
	if Parse("a.yml", []byte("a: 1\n"), budget, &l) != nil || !strings.Contains(l.Items()[0].Message, "over the 20 MB limit") {
		t.Fatalf("got %v", l.Items())
	}
}

// TestParseExamples: every YAML file under examples/ parses cleanly.
func TestParseExamples(t *testing.T) {
	root := filepath.Join("..", "..", "..", "examples")
	count := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml")) {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var l diag.List
		if Parse(p, data, &Budget{}, &l) == nil || len(l.Items()) != 0 {
			t.Errorf("%s: %v", p, l.Items())
		}
		count++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 10 {
		t.Fatalf("parsed only %d example files", count)
	}
}

func TestDirSource(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "steps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "steps", "a.yml"), []byte("steps: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := DirSource{"templates": {Dir: dir, SHA: "abc"}}
	tpl := Repo{Alias: "templates"}
	if data, err := src.ReadFile(tpl, "abc", "steps/a.yml"); err != nil || string(data) != "steps: []\n" {
		t.Fatalf("got %q %v", data, err)
	}
	if _, err := src.ReadFile(tpl, "def", "steps/a.yml"); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("a read at an unpinned commit must fail, got %v", err)
	}
	if _, err := src.ReadFile(tpl, "abc", "steps/missing.yml"); !errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), dir) {
		t.Fatalf("got %v, want fs.ErrNotExist without the host path", err)
	}
	for _, p := range []string{"../x.yml", "/etc/passwd", "steps/../../x.yml", "./steps/a.yml"} {
		if _, err := src.ReadFile(tpl, "abc", p); err == nil {
			t.Errorf("%s: want an error", p)
		}
	}
	if _, err := src.ReadFile(Repo{Alias: "other"}, "abc", "a.yml"); err == nil {
		t.Fatal("an unknown alias must fail")
	}
}
