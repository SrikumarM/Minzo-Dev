// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

var update = flag.Bool("update", false, "rewrite the stored expected Plans; review every change before committing")

// examplePipelines lists the example pipelines (every examples/*/pipeline.yml) plus the
// caller fixtures for templates no example calls. examples/plugins/ is post-v1.
func examplePipelines(t *testing.T) map[string]ytree.DirSource {
	t.Helper()
	out := map[string]ytree.DirSource{}
	templates := ytree.DirRepo{Dir: filepath.Join(examplesFolder, "templates-repo"), SHA: templatesSHA}
	dirs, err := os.ReadDir(examplesFolder)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if d.Name() == "plugins" {
			continue
		}
		dir := filepath.Join(examplesFolder, d.Name())
		if _, err := os.Stat(filepath.Join(dir, "pipeline.yml")); err == nil {
			out[d.Name()] = ytree.DirSource{"self": {Dir: dir, SHA: fixedCommit}, "templates": templates}
		}
	}
	callers, err := os.ReadDir(filepath.Join("testdata", "callers"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range callers {
		out["callers-"+d.Name()] = ytree.DirSource{"self": {Dir: filepath.Join("testdata", "callers", d.Name()), SHA: fixedCommit}, "templates": templates}
	}
	return out
}

// TestExamples compiles every example with a fixed context and compares the Plan with the
// stored one byte for byte. Run with -update to rewrite the stored Plans, then review them.
func TestExamples(t *testing.T) {
	examples := examplePipelines(t)
	if len(examples) < 7 {
		t.Fatalf("found only %d example pipelines", len(examples))
	}
	for name, src := range examples {
		t.Run(name, func(t *testing.T) {
			res := newCompiler(t).Compile(fixedContext("pipeline.yml"), src, newResolver())
			if res.Plan == nil {
				t.Fatalf("compile failed: %v", res.Diagnostics)
			}
			for _, d := range res.Diagnostics {
				t.Logf("diagnostic: %s", d)
			}
			got, err := encodePlan(res.Plan)
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "golden", name+".json")
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run the test with -update to create it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("the Plan differs from %s; run with -update and review the diff", golden)
			}
		})
	}
}

// TestNegative compiles each folder under testdata/negative/ (repository folders self/ and,
// when present, templates/) and compares every diagnostic, as "severity file:line:col: message",
// with the folder's want.txt. Limits that need large inputs are generated in the template and
// ytree tests instead.
func TestNegative(t *testing.T) {
	dir := filepath.Join("testdata", "negative")
	cases, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name(), func(t *testing.T) {
			src := ytree.DirSource{"self": {Dir: filepath.Join(dir, c.Name(), "self"), SHA: fixedCommit}}
			if tpl := filepath.Join(dir, c.Name(), "templates"); exists(tpl) {
				src["templates"] = ytree.DirRepo{Dir: tpl, SHA: templatesSHA}
			}
			res := newCompiler(t).Compile(fixedContext("pipeline.yml"), src, newResolver())
			if res.Plan != nil {
				t.Fatal("the compile succeeded")
			}
			var got strings.Builder
			for _, d := range res.Diagnostics {
				got.WriteString(d.Severity.String() + " " + d.String() + "\n")
			}
			want := filepath.Join(dir, c.Name(), "want.txt")
			if *update {
				if err := os.WriteFile(want, []byte(got.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			w, err := os.ReadFile(want)
			if err != nil {
				t.Fatalf("%v (run the test with -update to create it)", err)
			}
			if got.String() != string(w) {
				t.Fatalf("got:\n%swant:\n%s", got.String(), w)
			}
		})
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestCompileIsDeterministic: compiling the same input twice, and CRLF and BOM copies of it,
// gives byte-identical Plans.
func TestCompileIsDeterministic(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(examplesFolder, "library-ci", "pipeline.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var plans [][]byte
	for _, text := range []string{string(data), string(data), strings.ReplaceAll(string(data), "\n", "\r\n"), "\xef\xbb\xbf" + string(data)} {
		p, _ := compileOK(t, map[string]string{"self:pipeline.yml": text})
		b, err := encodePlan(p)
		if err != nil {
			t.Fatal(err)
		}
		plans = append(plans, b)
	}
	for i := 1; i < len(plans); i++ {
		if !bytes.Equal(plans[0], plans[i]) {
			t.Fatalf("compile %d gave a different Plan", i)
		}
	}
}

// encodePlan writes p as indented JSON. Lists keep their order and map keys are sorted, so the
// same Plan always gives the same bytes.
func encodePlan(p *plan.Plan) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
