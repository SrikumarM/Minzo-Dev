// SPDX-License-Identifier: Apache-2.0

package template

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/ytree"
)

func TestIfElseifElse(t *testing.T) {
	tpl := `parameters:
  - name: strategy
    type: string
steps:
  - ${{ if eq(parameters.strategy, 'a') }}:
    - script: A
  - ${{ elseif eq(parameters.strategy, 'b') }}:
    - script: B
  - ${{ else }}:
    - script: other
  - script: always
`
	mapForm := `parameters:
  - name: strategy
    type: string
steps:
  - script: x
    env:
      ${{ if eq(parameters.strategy, 'a') }}:
        PICK: A
      ${{ elseif eq(parameters.strategy, 'b') }}:
        PICK: B
      ${{ else }}:
        PICK: other
`
	for _, tt := range []struct{ strategy, list, mapping string }{
		{"a", "[{script: A}, {script: always}]", "[{script: x, env: {PICK: A}}]"},
		{"B", "[{script: B}, {script: always}]", "[{script: x, env: {PICK: B}}]"},
		{"c", "[{script: other}, {script: always}]", "[{script: x, env: {PICK: other}}]"},
	} {
		for file, want := range map[string]string{"list.yml": tt.list, "map.yml": tt.mapping} {
			res := ok(t, map[string]string{
				"self:pipeline.yml": "steps:\n  - template: " + file + "\n    parameters:\n      strategy: " + tt.strategy + "\n",
				"self:list.yml":     tpl,
				"self:map.yml":      mapForm,
			})
			if got := key(res, "steps"); got != want {
				t.Errorf("%s %s: got %s, want %s", file, tt.strategy, got, want)
			}
		}
	}
}

func TestElseWithoutIf(t *testing.T) {
	fails(t, map[string]string{"self:pipeline.yml": "steps:\n  - script: a\n  - ${{ else }}:\n    - script: b\n"},
		"pipeline.yml:3:5: '${{ else }}' needs an '${{ if }}'")
	fails(t, map[string]string{"self:pipeline.yml": "variables:\n  ${{ elseif true }}:\n    a: 1\n"},
		"pipeline.yml:2:3: '${{ elseif }}' needs an '${{ if }}'")
}

func TestEach(t *testing.T) {
	res := ok(t, map[string]string{"self:pipeline.yml": `parameters:
  - name: environments
    type: object
    default: [ {name: staging}, {name: production} ]
  - name: settings
    type: object
    default: { A: '1', B: '2' }
stages:
  - ${{ each env in parameters.environments }}:
    - stage: Deploy_${{ env.name }}
      jobs:
        - job: J
          variables:
            ${{ each pair in parameters.settings }}:
              ${{ pair.key }}_${{ env.name }}: ${{ pair.value }}
          steps:
            - script: ./deploy.sh
`})
	want := "[{stage: Deploy_staging, jobs: [{job: J, variables: {A_staging: 1, B_staging: 2}, steps: [{script: ./deploy.sh}]}]}, " +
		"{stage: Deploy_production, jobs: [{job: J, variables: {A_production: 1, B_production: 2}, steps: [{script: ./deploy.sh}]}]}]"
	if got := key(res, "stages"); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	fails(t, map[string]string{"self:pipeline.yml": "steps:\n  - ${{ each x in 'abc' }}:\n    - script: a\n"},
		"pipeline.yml:2:5: each needs a list or a mapping")
}

func TestInsert(t *testing.T) {
	files := map[string]string{"self:pipeline.yml": `parameters:
  - name: extraEnv
    type: object
    default: { LOG_LEVEL: debug }
steps:
  - script: x
    env:
      FIXED: '1'
      ${{ insert }}: ${{ parameters.extraEnv }}
`}
	if got := key(ok(t, files), "steps"); got != "[{script: x, env: {FIXED: 1, LOG_LEVEL: debug}}]" {
		t.Fatalf("got %s", got)
	}
	files["self:pipeline.yml"] = strings.Replace(files["self:pipeline.yml"], "LOG_LEVEL: debug", "FIXED: '2'", 1)
	fails(t, files, "pipeline.yml:4:16: duplicate key 'FIXED' after template expansion")
}

func TestWholeValueKeepsType(t *testing.T) {
	res := ok(t, map[string]string{
		"self:pipeline.yml": `stages:
  - template: stage.yml
    parameters:
      environment: staging
      dependsOn: [ Build, Test ]
`,
		"self:stage.yml": `parameters:
  - name: environment
    type: string
  - name: dependsOn
    type: object
    default: [ Build ]
  - name: steps
    type: stepList
    default:
      - script: one
      - script: two
stages:
  - stage: Deploy_${{ parameters.environment }}
    dependsOn: ${{ parameters.dependsOn }}
    jobs:
      - job: J
        steps:
          - ${{ each step in parameters.steps }}:
            - ${{ step }}
`})
	want := "[{stage: Deploy_staging, dependsOn: [Build, Test], jobs: [{job: J, steps: [{script: one}, {script: two}]}]}]"
	if got := key(res, "stages"); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	// The substituted list keeps the position of the caller's literal.
	dep := res.Tree.Get("stages").Items[0].Get("dependsOn")
	if dep.Pos.File != "pipeline.yml" || dep.Pos.Line != 5 {
		t.Fatalf("dependsOn at %s, want the caller's literal", dep.Pos)
	}
	fails(t, map[string]string{"self:pipeline.yml": "parameters:\n  - name: o\n    type: object\n    default: {a: 1}\nsteps:\n  - script: echo ${{ parameters.o }}\n"},
		"pipeline.yml:6:13: '${{ parameters.o }}' is a mapping, which cannot be part of a longer string")
}

func TestComputedValues(t *testing.T) {
	res := ok(t, map[string]string{"self:pipeline.yml": `variables:
  isMain: ${{ eq(variables['Build.SourceBranch'], 'refs/heads/main') }}
  count: ${{ length('abc') }}
  later: ${{ variables.isMain }}
  escaped: $${{ not.evaluated }}
  joined: a-${{ upper('b') }}-$${{ c }}
steps:
  - script: echo ${{ variables.later }} ${{ variables.missing }}
`})
	if got := key(res, "variables"); got != "{isMain: True, count: 3, later: True, escaped: '${{ not.evaluated }}', joined: 'a-B-${{ c }}'}" {
		t.Fatalf("got %s", got)
	}
	if got := key(res, "steps"); got != "[{script: 'echo True '}]" {
		t.Fatalf("got %s", got)
	}
	fails(t, map[string]string{"self:pipeline.yml": "steps:\n  - script: ${{ succeeded() }}\n"},
		"pipeline.yml:2:13: succeeded() is runtime only")
	fails(t, map[string]string{"self:pipeline.yml": "steps:\n  - script: ${{ parameter.x }}\n"},
		"pipeline.yml:2:13: unrecognized value 'parameter'")
	fails(t, map[string]string{"self:pipeline.yml": "steps:\n  - script: ${{ eq(1, 1)\n"},
		"pipeline.yml:2:13: '${{' has no closing '}}'")
}

// TestVariableScope: a stage's variables are visible to its jobs but not to the next stage,
// and a forward reference reads as ”.
func TestVariableScope(t *testing.T) {
	res := ok(t, map[string]string{"self:pipeline.yml": `variables:
  early: ${{ variables.late }}
  root: r
stages:
  - stage: A
    variables:
      inA: a
    jobs:
      - job: J
        steps:
          - script: ${{ variables.root }}-${{ variables.inA }}
  - stage: B
    jobs:
      - job: J
        steps:
          - script: ${{ variables.root }}-${{ variables.inA }}
          - script: ${{ variables.semver }}${{ variables.group1 }}
variables2: x
`}, func(in *Input) {})
	stages := res.Tree.Get("stages").Items
	a := show(stages[0].Get("jobs").Items[0].Get("steps"))
	b := show(stages[1].Get("jobs").Items[0].Get("steps"))
	if a != "[{script: r-a}]" || b != "[{script: r-}, {script: ''}]" || key(res, "variables") != "{early: '', root: r}" {
		t.Fatalf("got %s, %s, %s", a, b, key(res, "variables"))
	}
}

func TestVariableTemplate(t *testing.T) {
	common, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "templates-repo", "variables", "common.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// AE3: the compile-time condition on Build.SourceBranch follows the branch.
	for branch, want := range map[string]string{"refs/heads/main": "True", "refs/heads/release/1.2": "True", "refs/heads/feature/x": "False"} {
		res := ok(t, map[string]string{
			"self:pipeline.yml":              "variables:\n  - template: variables/common.yml@templates\nsteps:\n  - script: echo ${{ variables.isReleaseBranch }}\n",
			"templates:variables/common.yml": string(common),
		}, func(in *Input) { in.Variables["Build.SourceBranch"] = branch })
		if got := key(res, "steps"); got != "[{script: 'echo "+want+"'}]" {
			t.Errorf("%s: got %s, want %s", branch, got, want)
		}
	}
}

func TestTemplatePaths(t *testing.T) {
	res := ok(t, map[string]string{
		"self:pipeline.yml":  "extends:\n  template: pipelines/app.yml@templates\n",
		"self:steps/app.yml": "steps:\n  - script: from self\n",
		"templates:pipelines/app.yml": `stages:
  - template: ../stages/build.yml
`,
		"templates:stages/build.yml": `stages:
  - stage: Build
    jobs:
      - job: J
        steps:
          - template: /steps/common.yml
          - template: steps/app.yml@self
`,
		"templates:steps/common.yml": "steps:\n  - script: from templates\n",
	})
	if got := key(res, "stages"); got != "[{stage: Build, jobs: [{job: J, steps: [{script: 'from templates'}, {script: 'from self'}]}]}]" {
		t.Fatalf("got %s", got)
	}
	want := []Used{
		{Alias: "templates", Path: "pipelines/app.yml", SHA: "sha-templates", Extends: true},
		{Alias: "templates", Path: "stages/build.yml", SHA: "sha-templates"},
		{Alias: "templates", Path: "steps/common.yml", SHA: "sha-templates"},
		{Alias: "self", Path: "steps/app.yml", SHA: "sha-self"},
	}
	if fmt.Sprint(res.TemplatesUsed) != fmt.Sprint(want) {
		t.Fatalf("templatesUsed %v, want %v", res.TemplatesUsed, want)
	}
	if got := fmt.Sprint(sorted(res.IncludedFrom)); got != "[pipelines/app.yml@templates <- pipeline.yml:2:13 stages/build.yml@templates <- pipelines/app.yml@templates:2:15 steps/app.yml <- stages/build.yml@templates:7:23 steps/common.yml@templates <- stages/build.yml@templates:6:23]" {
		t.Fatalf("includedFrom %s", got)
	}
}

func TestTemplateErrors(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"climbs above the root", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: ../x.yml\n"},
			"pipeline.yml:2:15: template path '../x.yml' climbs above the root of its repository"},
		{"list body of an if in a mapping", map[string]string{
			"self:pipeline.yml": "jobs:\n  - job: A\n    ${{ if true }}:\n      - script: x\n"},
			"pipeline.yml:3:5: this directive is in a mapping, so its body must be a mapping, not a list"},
		{"root key inside a root directive", map[string]string{
			"self:pipeline.yml": "${{ if true }}:\n  trigger: none\nsteps:\n  - script: x\n"},
			"pipeline.yml:2:3: 'trigger' cannot come from a ${{ }} directive; the server reads it before templates expand"},
		{"climbs above a template repository", map[string]string{
			"self:pipeline.yml":     "steps:\n  - template: steps/a.yml@templates\n",
			"templates:steps/a.yml": "steps:\n  - template: ../../x.yml\n"},
			"steps/a.yml@templates:2:15: template path '../../x.yml' climbs above"},
		{"not found", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: missing.yml\n"},
			"pipeline.yml:2:15: template 'missing.yml' not found"},
		{"unknown repository", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml@nowhere\n"},
			"pipeline.yml:2:15: repository 'nowhere' is not declared"},
		{"resources in a template", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "resources:\n  repositories: []\nsteps: []\n"},
			"a.yml:1:1: a template cannot declare resources"},
		{"cycle", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "steps:\n  - template: b.yml\n",
			"self:b.yml":        "steps:\n  - template: a.yml\n"},
			"b.yml:2:15: template cycle: a.yml -> b.yml -> a.yml"},
		{"wrong kind", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "jobs:\n  - job: J\n"},
			"a.yml:1:1: this template is called from a 'steps' list, so it must hold 'steps', not 'jobs'"},
		{"extra key on a call", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n    displayName: x\n",
			"self:a.yml":        "steps: []\n"},
			"pipeline.yml:3:5: a template reference holds only 'template' and 'parameters'"},
		{"missing parameter", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "parameters:\n  - name: appName\n    type: string\nsteps: []\n"},
			"pipeline.yml:2:15: template 'a.yml' needs parameter 'appName'"},
		{"unknown parameter", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n    parameters:\n      appNam: x\n",
			"self:a.yml":        "parameters:\n  - name: appName\n    type: string\n    default: ''\nsteps: []\n"},
			"pipeline.yml:4:7: unknown parameter 'appNam' for template 'a.yml'; did you mean 'appName'?"},
		{"wrong type", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n    parameters:\n      runTests: maybe\n",
			"self:a.yml":        "parameters:\n  - name: runTests\n    type: boolean\nsteps: []\n"},
			"pipeline.yml:4:17: parameter 'runTests' must be true or false, not 'maybe'"},
		{"stringList in a template", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "parameters:\n  - name: r\n    type: stringList\n    default: []\nsteps: []\n"},
			"a.yml:3:11: type stringList is allowed only for parameters of the pipeline file"},
		{"extends with stages next to it", map[string]string{
			"self:pipeline.yml": "extends:\n  template: a.yml\nstages: []\n",
			"self:a.yml":        "steps: []\n"},
			"pipeline.yml:3:1: a pipeline that uses extends may hold only"},
		{"extends twice", map[string]string{
			"self:pipeline.yml": "extends:\n  template: a.yml\n",
			"self:a.yml":        "extends:\n  template: b.yml\nsteps: []\n"},
			"a.yml:1:1: an extends template cannot extend another template"},
		{"template body has a syntax error", map[string]string{
			"self:pipeline.yml": "steps:\n  - template: a.yml\n",
			"self:a.yml":        "steps: []\n  bad: 2\n"},
			"a.yml:2:1: YAML syntax error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { fails(t, tt.files, tt.want) })
	}
}

// TestAllowedValuesAtCallersLiteral is AE4: the error names the calling file in the templates
// repository, at the line and column of '30%'.
func TestAllowedValuesAtCallersLiteral(t *testing.T) {
	fails(t, map[string]string{
		"self:pipeline.yml": "stages:\n  - template: stages/caller.yml@templates\n",
		"templates:stages/caller.yml": `stages:
  - template: deploy.yml
    parameters:
      maxParallel: '30%'
`,
		"templates:stages/deploy.yml": `parameters:
  - name: maxParallel
    type: string
    default: '1'
    values: [ '1', '2', '25%', '50%' ]
stages:
  - stage: Deploy
`,
	}, "stages/caller.yml@templates:4:20: parameter 'maxParallel' must be one of '1', '2', '25%', '50%', not '30%'")
}

func TestRootParameters(t *testing.T) {
	root := `parameters:
  - name: deploy
    type: boolean
    default: false
  - name: count
    type: number
    default: 1
  - name: regions
    type: stringList
    default: [ kul ]
    values: [ kul, sin, bkk ]
  - name: settings
    type: object
    default: {}
  - name: target
    type: string
steps:
  - ${{ each r in parameters.regions }}:
    - script: deploy ${{ r }} ${{ parameters.deploy }} ${{ parameters.count }} ${{ parameters.settings.a }} ${{ parameters.target }}
`
	res := ok(t, map[string]string{"self:pipeline.yml": root}, func(in *Input) {
		in.Parameters = map[string]string{"DEPLOY": "TRUE", "count": "2.5", "regions": `["sin", "bkk"]`, "settings": `{"a": "x"}`, "target": "t"}
	})
	if got := key(res, "steps"); got != "[{script: 'deploy sin True 2.5 x t'}, {script: 'deploy bkk True 2.5 x t'}]" {
		t.Fatalf("got %s", got)
	}
	var got []string
	for _, p := range res.Parameters {
		got = append(got, p.Name+"="+show(p.Value))
	}
	if fmt.Sprint(got) != "[deploy=TRUE count=2.5 regions=[sin, bkk] settings={a: x} target=t]" {
		t.Fatalf("parameters %v", got)
	}
	for _, tt := range []struct {
		values map[string]string
		want   string
	}{
		{map[string]string{}, "pipeline.yml:15:5: parameter 'target' has no default, and the run does not set it"},
		{map[string]string{"target": "t", "deploy": "yes"}, "pipeline.yml:2:5: parameter 'deploy' must be true or false, not 'yes'"},
		{map[string]string{"target": "t", "count": "ten"}, "pipeline.yml:5:5: parameter 'count' must be a number, not 'ten'"},
		{map[string]string{"target": "t", "regions": `["mars"]`}, "pipeline.yml:8:5: parameter 'regions' must be one of 'kul', 'sin', 'bkk', not 'mars'"},
		{map[string]string{"target": "t", "settings": `{bad`}, "pipeline.yml:12:5: the run's value of parameter 'settings' is not valid JSON"},
		{map[string]string{"target": "t", "taget": "x"}, "pipeline.yml:1:1: the run sets parameter 'taget', which the pipeline does not declare; did you mean 'target'?"},
	} {
		fails(t, map[string]string{"self:pipeline.yml": root}, tt.want, func(in *Input) { in.Parameters = tt.values })
	}
}

func TestLimits(t *testing.T) {
	// 101 distinct template files.
	files := map[string]string{"self:pipeline.yml": "steps:\n"}
	for i := 0; i <= MaxTemplates; i++ {
		files["self:pipeline.yml"] += fmt.Sprintf("  - template: t%d.yml\n", i)
		files[fmt.Sprintf("self:t%d.yml", i)] = "steps:\n  - script: x\n"
	}
	fails(t, files, "pipeline.yml:102:15: a run may use at most 100 template files")

	// Inclusion 101 levels deep: a template that calls itself through a counter parameter is
	// a cycle, so use a chain of distinct files.
	files = map[string]string{"self:pipeline.yml": "steps:\n  - template: d0.yml\n"}
	for i := 0; i <= MaxDepth; i++ {
		files[fmt.Sprintf("self:d%d.yml", i)] = fmt.Sprintf("steps:\n  - template: d%d.yml\n", i+1)
	}
	files[fmt.Sprintf("self:d%d.yml", MaxDepth+1)] = "steps: []\n"
	fails(t, files, "d99.yml:2:15: templates are nested more than 100 levels deep")

	// The expanded tree cap: 100,000 nodes from a small file.
	fails(t, map[string]string{"self:pipeline.yml": `parameters:
  - name: n
    type: object
    default: [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40,41,42,43,44,45,46,47,48,49,50]
steps:
  - ${{ each a in parameters.n }}:
    - ${{ each b in parameters.n }}:
      - ${{ each c in parameters.n }}:
        - script: x
`}, "pipeline.yml:9:11: the expanded pipeline has more than 100000 nodes")

	// The expanded text cap, reached through nested replace.
	fails(t, map[string]string{"self:pipeline.yml": `variables:
  a: ${{ replace(replace(replace(replace(replace(replace('xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx', 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx') }}
`}, "pipeline.yml:2:6: replace() would ")

	// One budget for the compile: each 10 MB result fits on its own, but the second one passes
	// what the first left.
	ten := "${{ replace(replace(replace(replace(replace('" + strings.Repeat("x", 100) + "', 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx'), 'x', 'xxxxxxxxxx') }}"
	fails(t, map[string]string{"self:pipeline.yml": "variables:\n  a: " + ten + "\n  b: " + ten + "\n"}, "pipeline.yml:3:6: replace() would build 10000000 characters, more than the")

	// Plain references in one scalar stop at the text cap before the string is built.
	big := strings.Repeat("x", 1<<20)
	fails(t, map[string]string{"self:pipeline.yml": "parameters:\n  - name: big\n    default: " + big + "\nsteps:\n  - script: " + strings.Repeat("${{ parameters.big }}", 25) + "\n"},
		"pipeline.yml:5:13: the expanded pipeline has more than 20 MB of text")

	// Literal text reused through aliases counts against the text cap.
	fails(t, map[string]string{"self:pipeline.yml": "variables:\n  big: &b " + big + "\nsteps:\n" + strings.Repeat("  - script: *b\n", 25)},
		"pipeline.yml:2:8: the expanded pipeline has more than 20 MB of text")

	// Nested each loops whose bodies produce nothing still stop.
	list := "[" + strings.Repeat("1,", 199) + "1]"
	fails(t, map[string]string{"self:pipeline.yml": "parameters:\n  - name: l\n    type: object\n    default: " + list + `
steps:
  - ${{ each a in parameters.l }}:
    - ${{ each b in parameters.l }}:
      - ${{ each c in parameters.l }}: []
`}, "pipeline.yml:8:9: the pipeline takes more than 1000000 expansion steps")
}

// TestExamples: every example pipeline expands cleanly against the example template repository.
func TestExamples(t *testing.T) {
	examples := filepath.Join("..", "..", "..", "examples")
	dirs, err := os.ReadDir(examples)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(examples, d.Name(), "pipeline.yml")); err != nil {
			continue
		}
		count++
		t.Run(d.Name(), func(t *testing.T) {
			src := ytree.DirSource{
				"self":      {Dir: filepath.Join(examples, d.Name()), SHA: "sha-self"},
				"templates": {Dir: filepath.Join(examples, "templates-repo"), SHA: "sha-templates"},
			}
			repos := map[string]PinnedRepo{"self": {Repo: ytree.Repo{Alias: "self"}, SHA: "sha-self"}}
			res, ds := expandRoot(t, src, repos, "pipeline.yml", pinByAlias)
			if len(ds) != 0 || res.Tree == nil {
				t.Fatalf("diagnostics: %v", ds)
			}
		})
	}
	if count < 5 {
		t.Fatalf("expanded only %d examples", count)
	}
}

func pinByAlias(in *Input) {
	in.Pin = func(r ytree.Repo, ref string) (string, error) {
		if strings.Contains(ref, "missing") {
			return "", fs.ErrNotExist
		}
		return "sha-" + r.Alias, nil
	}
}

// TestPinRepositories: a ref from a parameter is evaluated before pinning, and every template
// read from that repository uses the pinned commit.
func TestPinRepositories(t *testing.T) {
	root := `parameters:
  - name: templatesRef
    type: string
    default: refs/tags/v3.2.0
resources:
  repositories:
    - repository: tpl
      name: platform/templates
      ref: ${{ parameters.templatesRef }}
steps:
  - template: a.yml@tpl
`
	var asked []string
	res := ok(t, map[string]string{"self:pipeline.yml": root, "tpl:a.yml": "steps:\n  - script: a\n"}, func(in *Input) {
		delete(in.Repos, "tpl") // declared in resources, so pinned through Pin
		in.Pin = func(r ytree.Repo, ref string) (string, error) {
			asked = append(asked, r.Alias+"@"+ref+" type="+r.Type)
			return "sha-tpl", nil
		}
	})
	if fmt.Sprint(asked) != "[tpl@refs/tags/v3.2.0 type=git]" || fmt.Sprint(res.Repositories) != fmt.Sprint([]PinnedRepo{{Repo: ytree.Repo{Alias: "tpl", Name: "platform/templates", Type: "git"}, Ref: "refs/tags/v3.2.0", SHA: "sha-tpl"}}) {
		t.Fatalf("asked %v, repositories %v", asked, res.Repositories)
	}
	// A pin the template source does not know fails the read: DirSource checks the SHA.
	fails(t, map[string]string{"self:pipeline.yml": root, "tpl:a.yml": "steps: []\n"}, "pipeline.yml:11:15: cannot read template 'a.yml@tpl'", func(in *Input) {
		delete(in.Repos, "tpl")
		in.Pin = func(ytree.Repo, string) (string, error) { return "sha-other", nil }
	})
	fails(t, map[string]string{"self:pipeline.yml": strings.Replace(root, "refs/tags/v3.2.0", "refs/tags/missing", 1), "tpl:a.yml": "steps: []\n"},
		"pipeline.yml:9:12: cannot pin repository 'tpl' at 'refs/tags/missing'", func(in *Input) { delete(in.Repos, "tpl"); pinByAlias(in) })
	fails(t, map[string]string{"self:pipeline.yml": "resources:\n  repositories:\n    - repository: self\n      name: x\nsteps: []\n"},
		"pipeline.yml:3:19: 'self' is reserved for checkout", pinByAlias)
}

// TestCalls: the parameters of the templates the root file calls come back by the reference as
// written, although a required one is missing; a call inside a template is not listed.
func TestCalls(t *testing.T) {
	res, ds := run(t, map[string]string{
		"self:pipeline.yml": "steps:\n  - template: a.yml@lib\n    parameters:\n      size: 2\n  - template: ok.yml\n",
		"self:ok.yml":       "steps:\n  - template: inner.yml\n",
		"self:inner.yml":    "parameters:\n  - name: deep\n    default: x\nsteps:\n  - script: echo\n",
		"lib:a.yml": "parameters:\n  - name: env\n  - name: size\n    type: number\n    default: 1\n    values: [1, 2]\n" +
			"steps:\n  - script: echo ${{ parameters.env }}\n",
	})
	if len(ds) != 1 || !strings.Contains(ds[0].String(), "needs parameter 'env'") {
		t.Fatalf("diagnostics %v", ds)
	}
	if len(res.Calls) != 2 || len(res.Calls["ok.yml"]) != 0 {
		t.Fatalf("calls %v", res.Calls)
	}
	a := res.Calls["a.yml@lib"]
	if len(a) != 2 || a[0].Name != "env" || a[0].Type != "string" || a[0].Default != nil || a[1].Name != "size" || a[1].Default.Value != "1" || len(a[1].Values) != 2 {
		t.Errorf("parameters %+v", a)
	}
}
