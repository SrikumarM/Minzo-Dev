// SPDX-License-Identifier: Apache-2.0

// Package guide turns the documentation pages that package docs embeds into the block trees the
// Guide serves (plan R49-R58, ADR 0022 "Guide"). The browser renders each block as React
// elements, so no HTML string reaches it (R54).
//
// It parses the Markdown subset the pages use: ATX headings, paragraphs, block quotes, bullet and
// ordered lists (nested by indentation), pipe tables, fenced code blocks, and the inlines code
// span, *emphasis*, **strong** and [link](target). A link to another Guide page becomes a Guide
// link; any other link becomes its text, and raw HTML stays text (R52). A ```mermaid block becomes
// a chart, which the Guide shows as the SVG files scripts/charts.sh draws from it (Chart).
package guide

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"minzo.dev/minzo/docs"
	"minzo.dev/minzo/internal/server/gitprovider"
)

// Block is one block of a page. Type says which fields are set; a field the type does not use, or
// an empty one, is absent from the JSON:
//   - "heading": Level (1-6), ID (the anchor a link names, as the git host would derive it),
//     Inlines.
//   - "paragraph": Inlines.
//   - "quote": Blocks.
//   - "list": Ordered, Items. Each item is a list of blocks; a nested list is a "list" block
//     inside an item, so the depth is the nesting.
//   - "table": Align, Header and Rows. Align has one entry per column: "", "left", "center" or
//     "right". Header has one inline list per column, and each row has one per column too.
//   - "code": Lang (absent when the fence names none) and Text, the lines joined by "\n".
//   - "chart": Chart (its ChartID), Text (the Mermaid source, as for "code") and Title (the text
//     of the heading above it, for the image's alternative text).
type Block struct {
	Type    string       `json:"type"`
	Level   int          `json:"level,omitempty"`
	ID      string       `json:"id,omitempty"`
	Inlines []Inline     `json:"inlines,omitempty"`
	Blocks  []Block      `json:"blocks,omitempty"`
	Ordered bool         `json:"ordered,omitempty"`
	Items   [][]Block    `json:"items,omitempty"`
	Align   []string     `json:"align,omitempty"`
	Header  [][]Inline   `json:"header,omitempty"`
	Rows    [][][]Inline `json:"rows,omitempty"`
	Lang    string       `json:"lang,omitempty"`
	Text    string       `json:"text,omitempty"`
	Chart   string       `json:"chart,omitempty"`
	Title   string       `json:"title,omitempty"`
}

// Inline is a run inside a block. Type says which fields are set, as for Block:
//   - "text" and "code": Text.
//   - "em" and "strong": Children.
//   - "link": Page (a Guide page id), Anchor (a heading ID on that page; absent: the page's top)
//     and Children.
//   - "anchor": Anchor, a link target in the text, from the one raw HTML tag the pages use for
//     it, <a id="x"></a>.
type Inline struct {
	Type     string   `json:"type"`
	Text     string   `json:"text,omitempty"`
	Page     string   `json:"page,omitempty"`
	Anchor   string   `json:"anchor,omitempty"`
	Children []Inline `json:"children,omitempty"`
}

// Page is one Guide page: its id, the text of its level-1 heading, and the blocks after it.
type Page struct {
	ID     string  `json:"page"`
	Title  string  `json:"title"`
	Blocks []Block `json:"blocks"`
}

// Task is one row of the catalogue in tasks/README.md.
type Task struct {
	Name        string `json:"name"` // as a step names it, e.g. "FileCopy@1"
	Page        string `json:"page"`
	Category    string `json:"category"`
	Tier        string `json:"tier"`
	TierMeaning string `json:"tierMeaning"` // from the README's Tiers table
	Purpose     string `json:"purpose"`     // plain text
}

// Reference is one of the four authoring references.
type Reference struct {
	Page  string `json:"page"`
	Title string `json:"title"`
}

// Section is one group of documentation pages in the Guide's page tree, in its order.
type Section struct {
	Title string      `json:"title"`
	Pages []Reference `json:"pages"`
}

// Index is every Guide page, the task catalogue in README order, the references and the sections.
type Index struct {
	Tasks      []Task
	References []Reference
	Sections   []Section
	Pages      map[string]*Page // by id
}

// references are the authoring reference pages, in the order the Guide lists them (R55).
var references = []string{"yaml-reference", "templates", "expressions", "variables", "logging-commands"}

// sections are the documentation pages of the Guide's page tree, as files under docs/, in the
// order it lists them. Their copies under deploy/server/docs are what package docs embeds; the
// migration pages are not among them, as the brand lint allows their names only in docs/migration.
var sections = []struct {
	title string
	files []string
}{
	{"Get started", []string{"getting-started.md", "overview.md", "features.md", "faq.md"}},
	{"Writing pipelines", []string{"yaml-reference.md", "templates.md", "expressions.md", "variables.md", "logging-commands.md", "plugin-sdk.md"}},
	{"Deploy", []string{"environments-and-approvals.md", "deployment-strategies.md", "artifacts-and-redeploy.md"}},
	{"Operate", []string{"configuration.md", "agents.md", "git-hosts.md", "sso.md", "rbac.md", "notifications.md", "backup-and-restore.md", "web-ui.md"}},
	{"Runbooks", []string{"runbooks/approve-production-release.md", "runbooks/redeploy-previous-build.md",
		"runbooks/agent-lost-during-deployment.md", "runbooks/rotate-registration-token-and-agent-secret.md"}},
	{"APIs", []string{"api/rest.md", "api/agent-protocol.md", "api/mcp.md"}},
	{"Architecture", []string{"architecture.md", "security.md", "flowcharts.md", "flowcharts-detailed.md", "TRADEMARKS.md"}},
	{"Contribute", []string{"development.md"}},
}

// docID is the Guide page id of documentation file f: its path without .md, in lower case, with
// "-" for "/", so api/rest.md is api-rest. A reference keeps its own name, which is the same.
func docID(f string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSuffix(f, ".md"), "/", "-"))
}

// ChartID names the chart drawn from Mermaid source text: the first 16 hex digits of its SHA-256.
// scripts/charts.mjs names its files the same way.
func ChartID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

var chartFile = regexp.MustCompile(`^[0-9a-f]{16}-(light|dark)\.svg$`)

// Chart returns the drawn chart file name ("<ChartID>-light.svg" or "-dark.svg") from docs.FS; a
// name of any other form, or one not drawn, is not found.
func Chart(name string) ([]byte, bool) {
	if !chartFile.MatchString(name) {
		return nil, false
	}
	b, err := fs.ReadFile(docs.FS, "charts/"+name)
	return b, err == nil
}

// Load returns the index, parsed from docs.FS once, when a Guide route first asks (plan KTD15).
var Load = sync.OnceValues(func() (*Index, error) { return load(docs.FS) })

func load(fsys fs.FS) (*Index, error) {
	// files maps each page's path under docs/ to its id: a task page by its file name, a
	// reference by its own. tasks/README.md is the catalogue, not a page.
	files := map[string]string{}
	names, err := fs.Glob(fsys, "tasks/*.md")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		// This build carries no documentation pages: an empty Guide, not an error.
		return &Index{Tasks: []Task{}, References: []Reference{}, Sections: []Section{}, Pages: map[string]*Page{}}, nil
	}
	for _, n := range names {
		if n != "tasks/README.md" {
			files[n] = strings.TrimSuffix(path.Base(n), ".md")
		}
	}
	for _, r := range references {
		files[r+".md"] = r
	}
	ids := map[string]string{} // page id to its file, so no two files share an id
	for f, id := range files {
		ids[id] = f
	}
	for _, sec := range sections {
		for _, f := range sec.files {
			id := docID(f)
			if other, ok := ids[id]; ok && other != f {
				return nil, fmt.Errorf("%s and %s are both Guide page %q", other, f, id)
			}
			files[f], ids[id] = id, f
		}
	}
	ix := &Index{Pages: map[string]*Page{}}
	for _, f := range slices.Sorted(maps.Keys(files)) {
		blocks, err := parseFile(fsys, f, files)
		if err != nil {
			return nil, err
		}
		if len(blocks) == 0 || blocks[0].Type != "heading" || blocks[0].Level != 1 {
			return nil, fmt.Errorf("%s: a Guide page starts with a level-1 heading", f)
		}
		// "Migrating" ends every task page with a link to docs the Guide does not carry, which would be
		// plain text that leads nowhere.
		if n := len(blocks); n > 2 && blocks[n-2].Type == "heading" && plain(blocks[n-2].Inlines) == "Migrating" {
			blocks = blocks[:n-2]
		}
		ix.Pages[files[f]] = &Page{ID: files[f], Title: plain(blocks[0].Inlines), Blocks: blocks[1:]}
	}
	for _, r := range references {
		ix.References = append(ix.References, Reference{Page: r, Title: ix.Pages[r].Title})
	}
	for _, sec := range sections {
		s := Section{Title: sec.title}
		for _, f := range sec.files {
			s.Pages = append(s.Pages, Reference{Page: files[f], Title: ix.Pages[files[f]].Title})
		}
		ix.Sections = append(ix.Sections, s)
	}
	readme, err := parseFile(fsys, "tasks/README.md", files)
	if err != nil {
		return nil, err
	}
	if ix.Tasks, err = catalogue(readme); err != nil {
		return nil, fmt.Errorf("tasks/README.md: %w", err)
	}
	return ix, nil
}

func parseFile(fsys fs.FS, file string, files map[string]string) ([]Block, error) {
	src, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	// The docs are brand-neutral (docs/TRADEMARKS.md), but a reader picks this kind by its label.
	kind := "`" + gitprovider.MSGit + "`"
	blocks, err := parse(file, strings.ReplaceAll(string(src), kind, gitprovider.MSGitLabel+" ("+kind+")"), files)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return blocks, nil
}

// catalogue reads the task rows of the README's Catalogue section, one table per category
// heading, and gives each the meaning of its tier from the Tiers table.
func catalogue(blocks []Block) ([]Task, error) {
	meaning := map[string]string{}
	var section, category string
	var out []Task
	for _, b := range blocks {
		switch {
		case b.Type == "heading" && b.Level == 2:
			section = plain(b.Inlines)
		case b.Type == "heading" && b.Level == 3:
			category = plain(b.Inlines)
		case b.Type == "table" && (section == "Tiers" || section == "Catalogue"):
			if len(b.Header) != 3 {
				return nil, fmt.Errorf("a %s table has 3 columns", section)
			}
			for _, r := range b.Rows {
				if section == "Tiers" {
					meaning[plain(r[0])] = plain(r[1])
					continue
				}
				t := Task{Name: plain(r[0]), Category: category, Tier: plain(r[1]), Purpose: plain(r[2])}
				if len(r[0]) == 1 && r[0][0].Type == "link" {
					t.Page = r[0][0].Page
				}
				var ok bool
				if t.TierMeaning, ok = meaning[t.Tier]; !ok || t.Page == "" {
					return nil, fmt.Errorf("catalogue row %s needs a link to its page and a tier of the Tiers table", t.Name)
				}
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// plain is the text of inlines without their markup.
func plain(ins []Inline) string {
	var b strings.Builder
	for _, in := range ins {
		b.WriteString(in.Text)
		b.WriteString(plain(in.Children))
	}
	return b.String()
}

type parser struct {
	file    string            // the page's path under docs/, which relative links start from
	files   map[string]string // every Guide page's path to its id
	ids     map[string]int    // heading anchors used so far on the page
	heading string            // the text of the last heading, which titles a chart under it
}

// parse turns the Markdown src of file into blocks.
func parse(file, src string, files map[string]string) ([]Block, error) {
	p := &parser{file: file, files: files, ids: map[string]int{}}
	return p.blocks(strings.Split(src, "\n"))
}

func (p *parser) blocks(lines []string) ([]Block, error) {
	var out []Block
	for i := 0; i < len(lines); {
		t := strings.TrimLeft(lines[i], " ")
		switch {
		case t == "":
			i++
		case strings.HasPrefix(t, "```"):
			indent := len(lines[i]) - len(t)
			fence := t[:len(t)-len(strings.TrimLeft(t, "`"))]
			var text []string
			j := i + 1
			for ; j < len(lines); j++ {
				if c := strings.TrimSpace(lines[j]); strings.HasPrefix(c, fence) && strings.Trim(c, "`") == "" {
					break
				}
				l := lines[j]
				text = append(text, l[min(indent, len(l)-len(strings.TrimLeft(l, " "))):])
			}
			if j == len(lines) {
				return nil, fmt.Errorf("the code block that starts %q is not closed", t)
			}
			b := Block{Type: "code", Lang: strings.TrimSpace(t[len(fence):]), Text: strings.Join(text, "\n")}
			if b.Lang == "mermaid" {
				b = Block{Type: "chart", Chart: ChartID(b.Text), Text: b.Text, Title: p.heading}
			}
			out = append(out, b)
			i = j + 1
		case heading(t) > 0:
			n := heading(t)
			ins := p.inlines(strings.TrimSpace(t[n:]))
			p.heading = plain(ins)
			out = append(out, Block{Type: "heading", Level: n, ID: p.anchor(p.heading), Inlines: ins})
			i++
		case t[0] == '>':
			var quote []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[i], " "), ">"); i++ {
				quote = append(quote, strings.TrimPrefix(strings.TrimLeft(lines[i], " ")[1:], " "))
			}
			bs, err := p.blocks(quote)
			if err != nil {
				return nil, err
			}
			out = append(out, Block{Type: "quote", Blocks: bs})
		case table(lines, i):
			var b Block
			b, i = p.table(lines, i)
			out = append(out, b)
		case marker(t) > 0:
			b, n, err := p.list(lines[i:])
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			i += n
		default:
			var text []string
			for ; i < len(lines) && strings.TrimSpace(lines[i]) != "" && (len(text) == 0 || !interrupts(lines, i)); i++ {
				text = append(text, strings.TrimSpace(lines[i]))
			}
			out = append(out, Block{Type: "paragraph", Inlines: p.inlines(strings.Join(text, " "))})
		}
	}
	return out, nil
}

// heading returns the level of the ATX heading t, or 0.
func heading(t string) int {
	n := len(t) - len(strings.TrimLeft(t, "#"))
	if n >= 1 && n <= 6 && (len(t) == n || t[n] == ' ') {
		return n
	}
	return 0
}

// marker returns the width of the list marker that starts t with the spaces after it, or 0.
func marker(t string) int {
	n := 0
	if t != "" && strings.ContainsRune("-*+", rune(t[0])) {
		n = 1
	} else {
		for n < len(t) && n < 9 && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 0 || n == len(t) || (t[n] != '.' && t[n] != ')') {
			return 0
		}
		n++
	}
	spaces := len(t[n:]) - len(strings.TrimLeft(t[n:], " "))
	switch {
	case spaces == 0:
		return 0
	case spaces > 4: // the rest is indented code; the content starts one space after the marker
		return n + 1
	}
	return n + spaces
}

func ordered(t string) bool { return t[0] >= '0' && t[0] <= '9' }

// interrupts reports whether line i starts a block that ends the paragraph before it: as on the
// git host, an ordered list does only when it starts at 1.
func interrupts(lines []string, i int) bool {
	t := strings.TrimLeft(lines[i], " ")
	return heading(t) > 0 || strings.HasPrefix(t, "```") || t[0] == '>' || table(lines, i) ||
		(marker(t) > 0 && (!ordered(t) || strings.HasPrefix(t, "1.") || strings.HasPrefix(t, "1)")))
}

// list parses the list that starts at lines[0] and returns it with the number of lines it took.
func (p *parser) list(lines []string) (Block, int, error) {
	b := Block{Type: "list", Ordered: ordered(strings.TrimLeft(lines[0], " "))}
	i := 0
	for i < len(lines) {
		t := strings.TrimLeft(lines[i], " ")
		w := marker(t)
		if w == 0 || ordered(t) != b.Ordered {
			break
		}
		content := len(lines[i]) - len(t) + w
		item := []string{lines[i][content:]}
		for i++; i < len(lines); i++ {
			l := lines[i]
			t := strings.TrimLeft(l, " ")
			indent := len(l) - len(t)
			if t == "" {
				// A blank line stays in the item only when an indented line follows it.
				j := i
				for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
					j++
				}
				if j == len(lines) || len(lines[j])-len(strings.TrimLeft(lines[j], " ")) < content {
					break
				}
				item = append(item, "")
				continue
			}
			if indent >= content {
				item = append(item, l[content:])
				continue
			}
			if marker(t) > 0 || heading(t) > 0 || strings.HasPrefix(t, "```") || t[0] == '>' || t[0] == '|' {
				break
			}
			item = append(item, t) // a lazy continuation of the item's paragraph
		}
		bs, err := p.blocks(item)
		if err != nil {
			return Block{}, 0, err
		}
		b.Items = append(b.Items, bs)
		// Blank lines between items keep the list going.
		j := i
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j < len(lines) && j > i {
			if t := strings.TrimLeft(lines[j], " "); marker(t) > 0 && ordered(t) == b.Ordered {
				i = j
			}
		}
	}
	return b, i, nil
}

// table reports whether line i is a table's header row: it starts with a pipe and the next line
// is the delimiter row.
func table(lines []string, i int) bool {
	if !strings.HasPrefix(strings.TrimLeft(lines[i], " "), "|") || i+1 == len(lines) {
		return false
	}
	for _, c := range cells(lines[i+1]) {
		if d := strings.Trim(c, ":"); d == "" || strings.Trim(d, "-") != "" {
			return false
		}
	}
	return true
}

// table parses the table whose header row is line i and returns it with the line after it.
func (p *parser) table(lines []string, i int) (Block, int) {
	header := cells(lines[i])
	row := func(cs []string) [][]Inline {
		out := make([][]Inline, len(header))
		for k := range out {
			out[k] = []Inline{}
			if k < len(cs) {
				out[k] = p.inlines(cs[k])
			}
		}
		return out
	}
	b := Block{Type: "table", Header: row(header), Align: make([]string, len(header))}
	for k, d := range cells(lines[i+1]) {
		if k < len(header) {
			b.Align[k] = align(d)
		}
	}
	for i += 2; i < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[i], " "), "|"); i++ {
		b.Rows = append(b.Rows, row(cells(lines[i])))
	}
	return b, i
}

// align reads the alignment of a delimiter cell such as ":---:".
func align(d string) string {
	left, right := strings.HasPrefix(d, ":"), strings.HasSuffix(d, ":")
	switch {
	case left && right:
		return "center"
	case left:
		return "left"
	case right:
		return "right"
	}
	return ""
}

// cells splits a table row on its pipes; `\|` is a pipe inside a cell.
func cells(line string) []string {
	s := strings.TrimPrefix(strings.TrimSpace(line), "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var out []string
	var c strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '|':
			c.WriteByte('|')
			i++
		case s[i] == '|':
			out = append(out, strings.TrimSpace(c.String()))
			c.Reset()
		default:
			c.WriteByte(s[i])
		}
	}
	return append(out, strings.TrimSpace(c.String()))
}

// anchor returns the ID of a heading with text t, unique on the page as the git host makes it:
// lower case, spaces as hyphens, other punctuation dropped, and -1, -2 on repeats.
func (p *parser) anchor(t string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(t) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	id := b.String()
	n := p.ids[id]
	p.ids[id]++
	if n > 0 {
		id = fmt.Sprintf("%s-%d", id, n)
	}
	return id
}

// anchorTag is a link target the git host honours in a page's text; any other HTML stays text.
var anchorTag = regexp.MustCompile(`^<a id="([A-Za-z0-9_-]+)"></a>`)

// inlines parses the inline markup of s. Adjacent text joins into one text inline.
func (p *parser) inlines(s string) []Inline {
	out := []Inline{}
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, Inline{Type: "text", Text: text.String()})
			text.Reset()
		}
	}
	emit := func(ins ...Inline) {
		for _, in := range ins {
			if in.Type == "text" {
				text.WriteString(in.Text)
				continue
			}
			flush()
			out = append(out, in)
		}
	}
	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			n := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
			if j := closeCode(s, i+n, n); j >= 0 {
				code := s[i+n : j]
				if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				emit(Inline{Type: "code", Text: code})
				i = j + n
				continue
			}
			text.WriteString(s[i : i+n])
			i += n
			continue
		case '<':
			if m := anchorTag.FindStringSubmatch(s[i:]); m != nil {
				emit(Inline{Type: "anchor", Anchor: m[1]})
				i += len(m[0])
				continue
			}
		case '[':
			if textEnd, href, end := link(s, i); end > 0 {
				children := p.inlines(s[i+1 : textEnd])
				if page, anchor, ok := p.resolve(href); ok {
					emit(Inline{Type: "link", Page: page, Anchor: anchor, Children: children})
				} else {
					emit(children...)
				}
				i = end
				continue
			}
		case '*':
			delim := "*"
			if strings.HasPrefix(s[i:], "**") {
				delim = "**"
			}
			if j := closeEmphasis(s, i+len(delim), delim); j >= 0 {
				emit(Inline{Type: map[string]string{"*": "em", "**": "strong"}[delim], Children: p.inlines(s[i+len(delim) : j])})
				i = j + len(delim)
			} else {
				text.WriteString(delim)
				i += len(delim)
			}
			continue
		}
		text.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

// closeCode returns where the run of n backticks that closes a code span starting at from
// begins, or -1.
func closeCode(s string, from, n int) int {
	for j := from; j < len(s); {
		if s[j] != '`' {
			j++
			continue
		}
		k := j
		for k < len(s) && s[k] == '`' {
			k++
		}
		if k-j == n {
			return j
		}
		j = k
	}
	return -1
}

// skipCode returns the index after the code span that starts at i, or i+1 when none does.
func skipCode(s string, i int) int {
	n := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
	if j := closeCode(s, i+n, n); j >= 0 {
		return j + n
	}
	return i + n
}

// closeEmphasis returns where delim closes the emphasis whose text starts at from, or -1. The
// text neither starts nor ends with a space, and code spans inside it are skipped.
func closeEmphasis(s string, from int, delim string) int {
	if from >= len(s) || s[from] == ' ' {
		return -1
	}
	for j := from; j < len(s); {
		switch {
		case s[j] == '`':
			j = skipCode(s, j)
		case j > from && strings.HasPrefix(s[j:], delim) && s[j-1] != ' ':
			return j
		default:
			j++
		}
	}
	return -1
}

// link reads the link [text](href) that starts at i and returns where its text ends, its href
// and the index after it; end is 0 when no link starts at i.
func link(s string, i int) (textEnd int, href string, end int) {
	depth := 0
	for j := i; j < len(s); {
		switch s[j] {
		case '`':
			j = skipCode(s, j)
			continue
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				if !strings.HasPrefix(s[j+1:], "(") {
					return 0, "", 0
				}
				k := strings.IndexByte(s[j+2:], ')')
				if k < 0 {
					return 0, "", 0
				}
				return j, strings.TrimSpace(s[j+2 : j+2+k]), j + 3 + k
			}
		}
		j++
	}
	return 0, "", 0
}

// resolve maps a link target to a Guide page and anchor; ok is false for a target outside the
// Guide, such as a URL or a document the Guide does not carry.
func (p *parser) resolve(href string) (page, anchor string, ok bool) {
	target, anchor, _ := strings.Cut(href, "#")
	if strings.Contains(target, ":") {
		return "", "", false
	}
	file := p.file
	if target != "" {
		file = path.Join(path.Dir(p.file), target)
	}
	page, ok = p.files[file]
	return page, anchor, ok
}
