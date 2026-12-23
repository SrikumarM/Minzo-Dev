// SPDX-License-Identifier: Apache-2.0

package guide

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"minzo.dev/minzo/docs"
)

// TestLoad covers R55 and R56: every embedded page parses, the task pages are exactly the
// docs/tasks/*.md files other than README.md, the catalogue lists each once, every section page is
// there, and no link leaves the page set or names a heading its page does not have.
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
	docs := map[string]bool{}
	for _, sec := range ix.Sections {
		if sec.Title == "" || len(sec.Pages) == 0 {
			t.Errorf("section %+v", sec)
		}
		for _, r := range sec.Pages {
			if ix.Pages[r.Page] == nil || r.Title == "" || docs[r.Page] {
				t.Errorf("section %s: page %+v is missing, untitled or listed twice", sec.Title, r)
			}
			docs[r.Page] = true
		}
	}
	for _, r := range ix.References {
		if !docs[r.Page] {
			t.Errorf("reference %s is in no section", r.Page)
		}
	}
	if got := len(ix.Pages) - len(docs); got != files || files == 0 {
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

	anchors := map[string]map[string]bool{} // page id to the IDs of its headings
	var heads func(page string, bs []Block)
	heads = func(page string, bs []Block) {
		for _, b := range bs {
			if b.Type == "heading" {
				anchors[page][b.ID] = true
			}
			for _, in := range b.Inlines {
				if in.Type == "anchor" {
					anchors[page][in.Anchor] = true
				}
			}
			heads(page, b.Blocks)
			for _, it := range b.Items {
				heads(page, it)
			}
		}
	}
	for id, p := range ix.Pages {
		anchors[id] = map[string]bool{}
		heads(id, p.Blocks)
	}
	var walk func(page string, bs []Block)
	var walkInlines func(page string, ins []Inline)
	walkInlines = func(page string, ins []Inline) {
		for _, in := range ins {
			if in.Type == "link" && ix.Pages[in.Page] == nil {
				t.Errorf("page %s links to %q, outside the Guide", page, in.Page)
			} else if in.Type == "link" && in.Anchor != "" && !anchors[in.Page][in.Anchor] {
				t.Errorf("page %s links to %s#%s, a heading that page does not have", page, in.Page, in.Anchor)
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

// TestChartsDrawn checks that every chart in a Guide page has its light and dark SVG, and that no
// SVG is left over from a chart that changed or went. Run scripts/charts.sh to draw them again.
func TestChartsDrawn(t *testing.T) {
	ix, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{} // file name to the page that needs it
	var walk func(page string, bs []Block)
	walk = func(page string, bs []Block) {
		for _, b := range bs {
			if b.Type == "chart" {
				want[b.Chart+"-light.svg"], want[b.Chart+"-dark.svg"] = page, page
			}
			walk(page, b.Blocks)
			for _, it := range b.Items {
				walk(page, it)
			}
		}
	}
	for id, p := range ix.Pages {
		walk(id, p.Blocks)
	}
	if len(want) == 0 {
		t.Fatal("no chart in the Guide pages")
	}
	have, err := fs.Glob(docs.FS, "charts/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range have {
		name := strings.TrimPrefix(f, "charts/")
		if _, ok := want[name]; !ok {
			t.Errorf("docs/charts/%s belongs to no chart: run scripts/charts.sh", name)
		} else if b, ok := Chart(name); !ok {
			t.Errorf("Chart(%q) is not found", name)
		} else if err := wellFormed(b); err != nil {
			t.Errorf("docs/charts/%s is not well-formed XML, which an image must be: %v", name, err)
		}
		delete(want, name)
	}
	for name, page := range want {
		t.Errorf("a chart on page %s has no docs/charts/%s: run scripts/charts.sh", page, name)
	}
	for _, name := range []string{"../embed.go", "x.svg", strings.Repeat("a", 16) + "-light.svg"} {
		if _, ok := Chart(name); ok {
			t.Errorf("Chart(%q) is found", name)
		}
	}
}

// wellFormed reads b to its end as XML.
func wellFormed(b []byte) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		if _, err := d.Token(); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// TestParse covers R52: each construct the pages use becomes the block it names.
func TestParse(t *testing.T) {
	files := map[string]string{"tasks/X.md": "X", "variables.md": "variables"}
	for _, c := range []struct{ name, src, want string }{
		{"guide link with anchor", "See [predefined](../variables.md#predefined).",
			`[{"type":"paragraph","inlines":[{"type":"text","text":"See "},{"type":"link","page":"variables","anchor":"predefined","children":[{"type":"text","text":"predefined"}]},{"type":"text","text":"."}]}]`},
		{"chart under a heading", "## The flow\n\n```mermaid\nflowchart LR\n  A --> B\n```",
			`[{"type":"heading","level":2,"id":"the-flow","inlines":[{"type":"text","text":"The flow"}]},{"type":"chart","text":"flowchart LR\n  A --\u003e B","chart":"e07394221b261392","title":"The flow"}]`},
		{"AE15: link outside the Guide", "See [`map`](../migration/task-map.md) and [web](https://example.com).",
			`[{"type":"paragraph","inlines":[{"type":"text","text":"See "},{"type":"code","text":"map"},{"type":"text","text":" and web."}]}]`},
		{"HTML anchor", `<a id="run-delete"></a>**Run** and <b>bold</b>`,
			`[{"type":"paragraph","inlines":[{"type":"anchor","anchor":"run-delete"},{"type":"strong","children":[{"type":"text","text":"Run"}]},{"type":"text","text":" and \u003cb\u003ebold\u003c/b\u003e"}]}]`},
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
