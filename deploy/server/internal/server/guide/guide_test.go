// SPDX-License-Identifier: Apache-2.0

package guide

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestLoad covers R55 and R56: every embedded page parses, the task pages are exactly the
// docs/tasks/*.md files other than README.md, the catalogue lists each once, and no link leaves the
// page set.
func TestLoad(t *testing.T) {
	ix, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("../../../docs/tasks")
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") && e.Name() != "README.md" {
			files++
			if ix.Pages[strings.TrimSuffix(e.Name(), ".md")] == nil {
				t.Errorf("task page %s is not in the Guide", e.Name())
			}
		}
	}
	if got := len(ix.Pages) - len(ix.References); got != files || files == 0 {
		t.Errorf("%d task pages, want the %d files of docs/tasks other than README.md", got, files)
	}
	listed := map[string]int{}
	for _, tk := range ix.Tasks {
		listed[tk.Page]++
	}
	if len(ix.Tasks) != files || len(listed) != files {
		t.Errorf("the catalogue lists %d tasks on %d pages, want each of the %d task pages once", len(ix.Tasks), len(listed), files)
	}
	for _, r := range ix.References {
		if ix.Pages[r.Page] == nil || r.Title == "" {
			t.Errorf("reference %+v", r)
		}
	}

	var walk func(page string, bs []Block)
	var walkInlines func(page string, ins []Inline)
	walkInlines = func(page string, ins []Inline) {
		for _, in := range ins {
			if in.Type == "link" && ix.Pages[in.Page] == nil {
				t.Errorf("page %s links to %q, outside the Guide", page, in.Page)
			}
			walkInlines(page, in.Children)
		}
	}
	walk = func(page string, bs []Block) {
		for _, b := range bs {
			walkInlines(page, b.Inlines)
			walk(page, b.Blocks)
			for _, it := range b.Items {
				walk(page, it)
			}
			for _, c := range b.Header {
				walkInlines(page, c)
			}
			for _, r := range b.Rows {
				for _, c := range r {
					walkInlines(page, c)
				}
			}
		}
	}
	for id, p := range ix.Pages {
		walk(id, p.Blocks)
	}

	// Every task page ends with "Migrating", a link to docs outside the Guide, which the Guide leaves out.
	for id, p := range ix.Pages {
		for _, b := range p.Blocks {
			if b.Type == "heading" && plain(b.Inlines) == "Migrating" {
				t.Errorf("%s has a Migrating section", id)
			}
		}
	}
}

// TestParse covers R52: each construct the pages use becomes the block it names.
func TestParse(t *testing.T) {
	files := map[string]string{"tasks/X.md": "X", "variables.md": "variables"}
	for _, c := range []struct{ name, src, want string }{
		{"guide link with anchor", "See [predefined](../variables.md#predefined).",
			`[{"type":"paragraph","inlines":[{"type":"text","text":"See "},{"type":"link","page":"variables","anchor":"predefined","children":[{"type":"text","text":"predefined"}]},{"type":"text","text":"."}]}]`},
		{"AE15: link outside the Guide", "See [`map`](../migration/task-map.md) and [web](https://example.com).",
			`[{"type":"paragraph","inlines":[{"type":"text","text":"See "},{"type":"code","text":"map"},{"type":"text","text":" and web."}]}]`},
		{"link in the page", "[up](#top)",
			`[{"type":"paragraph","inlines":[{"type":"link","page":"X","anchor":"top","children":[{"type":"text","text":"up"}]}]}]`},
		{"raw HTML", "<b>x</b> & <script>",
			`[{"type":"paragraph","inlines":[{"type":"text","text":"\u003cb\u003ex\u003c/b\u003e \u0026 \u003cscript\u003e"}]}]`},
		{"emphasis", "*a* **b** 2 * 3 `*c*`",
			`[{"type":"paragraph","inlines":[{"type":"em","children":[{"type":"text","text":"a"}]},{"type":"text","text":" "},{"type":"strong","children":[{"type":"text","text":"b"}]},{"type":"text","text":" 2 * 3 "},{"type":"code","text":"*c*"}]}]`},
		{"strong around code", "**`a: b`**, or `c`",
			`[{"type":"paragraph","inlines":[{"type":"strong","children":[{"type":"code","text":"a: b"}]},{"type":"text","text":", or "},{"type":"code","text":"c"}]}]`},
		{"headings", "# T\n\n## Platforms & demands\n\n## Platforms & demands",
			`[{"type":"heading","level":1,"id":"t","inlines":[{"type":"text","text":"T"}]},{"type":"heading","level":2,"id":"platforms--demands","inlines":[{"type":"text","text":"Platforms \u0026 demands"}]},{"type":"heading","level":2,"id":"platforms--demands-1","inlines":[{"type":"text","text":"Platforms \u0026 demands"}]}]`},
		{"fenced code", "```yaml\nsteps:\n  - script: echo\n```",
			`[{"type":"code","lang":"yaml","text":"steps:\n  - script: echo"}]`},
		{"nested list", "1. one\n   wrapped\n   - a\n     - b\n2. two",
			`[{"type":"list","ordered":true,"items":[[{"type":"paragraph","inlines":[{"type":"text","text":"one wrapped"}]},{"type":"list","items":[[{"type":"paragraph","inlines":[{"type":"text","text":"a"}]},{"type":"list","items":[[{"type":"paragraph","inlines":[{"type":"text","text":"b"}]}]]}]]}],[{"type":"paragraph","inlines":[{"type":"text","text":"two"}]}]]}]`},
		{"list item with a blank line, a table and code", "1. run:\n\n   | a |\n   |---|\n   | b |\n\n   ```text\n   x\n   ```\n\n2. done",
			`[{"type":"list","ordered":true,"items":[[{"type":"paragraph","inlines":[{"type":"text","text":"run:"}]},{"type":"table","align":[""],"header":[[{"type":"text","text":"a"}]],"rows":[[[{"type":"text","text":"b"}]]]},{"type":"code","lang":"text","text":"x"}],[{"type":"paragraph","inlines":[{"type":"text","text":"done"}]}]]}]`},
		{"table alignment and escaped pipe", "| L | C | R | N |\n|:---|:---:|---:|---|\n| `a\\|b` | | x |",
			`[{"type":"table","align":["left","center","right",""],"header":[[{"type":"text","text":"L"}],[{"type":"text","text":"C"}],[{"type":"text","text":"R"}],[{"type":"text","text":"N"}]],"rows":[[[{"type":"code","text":"a|b"}],[],[{"type":"text","text":"x"}],[]]]}]`},
		{"quote and a list after a paragraph", "> Status: done.\n\nRules:\n- one",
			`[{"type":"quote","blocks":[{"type":"paragraph","inlines":[{"type":"text","text":"Status: done."}]}]},{"type":"paragraph","inlines":[{"type":"text","text":"Rules:"}]},{"type":"list","items":[[{"type":"paragraph","inlines":[{"type":"text","text":"one"}]}]]}]`},
	} {
		bs, err := parse("tasks/X.md", c.src, files)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := toJSON(t, bs); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if _, err := parse("tasks/X.md", "```yaml\nopen", files); err == nil {
		t.Error("an unclosed code block parses")
	}
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
