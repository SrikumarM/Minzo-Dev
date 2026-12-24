// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

// memSource serves one pipeline.yml of the self repository from memory, so table tests and the
// fuzz target compile without a temp folder per case.
type memSource []byte

func (m memSource) ReadFile(repo ytree.Repo, sha, path string) ([]byte, error) {
	if repo.Alias != "self" || sha != fixedCommit || path != "pipeline.yml" {
		return nil, fs.ErrNotExist
	}
	return m, nil
}

// compileText compiles text as pipeline.yml with c.
func compileText(c *Compiler, text string) Result {
	return c.Compile(fixedContext("pipeline.yml"), memSource(text), newResolver())
}

// wantDiag checks that res has no plan and a diagnostic that starts with want.
func wantDiag(t *testing.T, res Result, want string) {
	t.Helper()
	if res.Plan != nil {
		t.Fatalf("compile succeeded, want %q", want)
	}
	for _, d := range res.Diagnostics {
		if strings.HasPrefix(d.String(), want) {
			return
		}
	}
	t.Fatalf("diagnostics %q\nwant one starting %q", res.Diagnostics, want)
}

// The harmless markers a step that reaches a shell would print if a field were run as code.
var injectionMarkers = []string{"$(echo INJECTED)", ";echo INJECTED", "`echo INJECTED`"}

// TestNegativeSteps: a step with a bad task reference, a bad shape or a bad input value fails
// the compile with the diagnostic and position a user can act on.
func TestNegativeSteps(t *testing.T) {
	c := newCompiler(t)
	for _, tc := range []struct{ name, steps, want string }{
		// Task references.
		{"no major", "  - task: FileCopy\n", "pipeline.yml:3:5: task 'FileCopy' needs a major version, such as 'FileCopy@1'"},
		{"major 0", "  - task: FileCopy@0\n", "pipeline.yml:3:5: task 'FileCopy@0' needs a major version, such as 'FileCopy@1'"},
		{"major 99", "  - task: FileCopy@99\n", "pipeline.yml:3:5: unknown task 'FileCopy@99'; did you mean 'FileCopy@1'?"},
		{"major negative", "  - task: FileCopy@-1\n", "pipeline.yml:3:5: task 'FileCopy@-1' needs a major version"},
		{"major dotted", "  - task: FileCopy@1.0\n", "pipeline.yml:3:5: task 'FileCopy@1.0' needs a major version"},
		{"major word", "  - task: FileCopy@x\n", "pipeline.yml:3:5: task 'FileCopy@x' needs a major version"},
		{"major spaced", "  - task: FileCopy@ 1\n", "pipeline.yml:3:5: task 'FileCopy@ 1' needs a major version"},
		{"major twice", "  - task: FileCopy@1@1\n", "pipeline.yml:3:5: task 'FileCopy@1@1' needs a major version"},
		{"major overflow", "  - task: FileCopy@9999999999999999999999\n", "pipeline.yml:3:5: task 'FileCopy@9999999999999999999999' needs a major version"},
		{"empty at", "  - task: FileCopy@\n", "pipeline.yml:3:5: task 'FileCopy@' needs a major version"},
		{"misspelt", "  - task: FilCopy@1\n", "pipeline.yml:3:5: unknown task 'FilCopy@1'; did you mean 'FileCopy@1'?"},
		{"leading space", "  - task: ' FileCopy@1'\n", "pipeline.yml:3:5: unknown task ' FileCopy@1'; did you mean 'FileCopy@1'?"},
		{"removed task", "  - task: ShScript@1\n", "pipeline.yml:3:5: ShScript@1 was removed; use BashScript@1"},
		{"not shipped", "  - task: CloudFileCopy@1\n", "pipeline.yml:3:5: task 'CloudFileCopy@1' is tier Cloud: task not implemented yet"},
		{"empty task", "  - task: ''\n", "pipeline.yml:3:5: task '' needs a task name and a major version, such as 'CommandLine@1'"},
		{"null task", "  - task:\n", "pipeline.yml:3:5: task '' needs a task name and a major version"},
		{"only major", "  - task: '@1'\n", "pipeline.yml:3:5: task '@1' needs a task name and a major version"},
		{"task list", "  - task: [FileCopy@1]\n", "pipeline.yml:3:11: 'task' must be text, not a list"},
		{"task map", "  - task: {FileCopy: 1}\n", "pipeline.yml:3:11: 'task' must be text, not a mapping"},
		{"server task on agent", "  - task: Wait@1\n", "pipeline.yml:3:5: task 'Wait@1' runs only in a pool: server job"},

		// Step shapes.
		{"task and script", "  - task: FileCopy@1\n    script: echo\n", "pipeline.yml:4:5: a step has one of script, bash, pwsh, powershell, publish, download, checkout, task, not both 'task' and 'script'"},
		{"script and bash", "  - script: a\n    bash: b\n", "pipeline.yml:4:5: a step has one of"},
		{"no kind", "  - displayName: nothing\n", "pipeline.yml:3:5: a step needs one of script, bash, pwsh, powershell, publish, download, checkout, task"},
		{"empty step", "  - {}\n", "pipeline.yml:3:5: a step needs one of"},
		{"text step", "  - just text\n", "pipeline.yml:3:5: a step must be a mapping such as '- script: make'"},
		{"script list", "  - script: [a, b]\n", "pipeline.yml:3:13: 'script' must be text, not a list"},
		{"misspelt inputs key", "  - task: FileCopy@1\n    input:\n      TargetFolder: out\n", "pipeline.yml:4:5: unknown key 'input' in a 'task' step; did you mean 'inputs'?"},
		{"inputs list", "  - task: FileCopy@1\n    inputs: [a]\n", "pipeline.yml:4:13: inputs must be a mapping of input names to values"},
		{"inputs text", "  - task: FileCopy@1\n    inputs: text\n", "pipeline.yml:4:13: inputs must be a mapping of input names to values"},
		{"input key list", "  - task: FileCopy@1\n    inputs:\n      ? [a]\n      : b\n", "pipeline.yml:5:9: a mapping key must be a scalar, not a list"},

		// Step names.
		{"duplicate names", "  - script: a\n    name: dup\n  - script: b\n    name: dup\n", "pipeline.yml:6:11: job '__default' has two steps named 'dup'"},
		{"duplicate names any case", "  - script: a\n    name: Dup\n  - script: b\n    name: dup\n", "pipeline.yml:6:11: job '__default' has two steps named 'dup'"},
		{"name dash", "  - script: a\n    name: bad-name\n", "pipeline.yml:4:11: step name 'bad-name' may use only letters, digits and '_', and must not start with a digit"},
		{"name digit", "  - script: a\n    name: 1st\n", "pipeline.yml:4:11: step name '1st' may use only letters"},
		{"name space", "  - script: a\n    name: 'a b'\n", "pipeline.yml:4:11: step name 'a b' may use only letters"},
		{"name marker", "  - script: a\n    name: 'a;echo INJECTED'\n", "pipeline.yml:4:11: step name 'a;echo INJECTED' may use only letters"},
		{"name macro", "  - script: a\n    name: '$(echo INJECTED)'\n", "pipeline.yml:4:11: step name '$(echo INJECTED)' may use only letters"},
		{"name list", "  - script: a\n    name: [a]\n", "pipeline.yml:4:11: step name must be text, not a list"},

		// Step keys.
		{"timeout negative", "  - script: a\n    timeoutInMinutes: -5\n", "pipeline.yml:4:23: must be a whole number, not '-5'"},
		{"timeout word", "  - script: a\n    timeoutInMinutes: abc\n", "pipeline.yml:4:23: must be a whole number, not 'abc'"},
		{"continueOnError word", "  - script: a\n    continueOnError: maybe\n", "pipeline.yml:4:22: must be true or false, not 'maybe'"},
		{"enabled number", "  - script: a\n    enabled: 1\n", "pipeline.yml:4:14: must be true or false, not '1'"},
		{"retries too many", "  - script: a\n    retryCountOnTaskFailure: 1000\n", "pipeline.yml:4:30: retryCountOnTaskFailure must be at most 10, not 1000"},
		{"condition broken", "  - script: a\n    condition: 'eq(1'\n", "pipeline.yml:4:16: condition: expected ',' or ')', found end of expression"},
		{"env list", "  - script: a\n    env: [a]\n", "pipeline.yml:4:10: env must be a mapping"},
		{"env value list", "  - script: a\n    env:\n      A: [x]\n", "pipeline.yml:5:10: env value must be text, not a list"},
		{"target marker", "  - script: a\n    target: '$(echo INJECTED)'\n", "pipeline.yml:4:13: target '$(echo INJECTED)' must be host or a resources.containers alias"},
		{"checkout list", "  - checkout: self\n    clean: [true]\n", "pipeline.yml:4:12: clean must be text, not a list"},
		{"checkout unknown repo", "  - checkout: ';echo INJECTED'\n", "pipeline.yml:3:15: checkout ';echo INJECTED' needs a repository resource named ';echo INJECTED'"},
		{"checkout submodules", "  - checkout: self\n    submodules: recursive\n", "pipeline.yml:4:17: 'submodules: recursive' is not supported"},
		{"publish no artifact", "  - publish: out\n", "pipeline.yml:3:5: publish needs 'artifact'"},
		{"download marker", "  - download: '$(echo INJECTED)'\n    artifact: x\n", "pipeline.yml:3:15: download '$(echo INJECTED)' needs a pipeline resource"},

		// Inputs.
		{"missing required", "  - task: FileCopy@1\n", "pipeline.yml:3:5: task 'FileCopy@1' needs input 'TargetFolder'"},
		{"empty required", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: ''\n", "pipeline.yml:3:5: task 'FileCopy@1' needs input 'TargetFolder'"},
		{"two missing", "  - task: PipelineCache@1\n", "pipeline.yml:3:5: task 'PipelineCache@1' needs input 'path'"},
		{"missing when", "  - task: BashScript@1\n    inputs:\n      targetType: filePath\n", "pipeline.yml:3:5: task 'BashScript' needs input 'filePath' when targetType = filePath"},
		{"missing when action", "  - task: ComposeServices@1\n    inputs:\n      action: Run a specific service\n", "pipeline.yml:3:5: task 'ComposeServices' needs input 'serviceName' when action = Run a specific service"},
		{"missing url or connection", "  - task: HttpRequest@1\n", "pipeline.yml:3:5: task 'HttpRequest' needs input 'serviceConnection' when connectionType = connectedServiceName and url is empty"},
		{"unknown input", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      Bogus: x\n", "pipeline.yml:6:7: unknown input 'Bogus' for task 'FileCopy@1'"},
		{"misspelt input", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      OverWrit: true\n", "pipeline.yml:6:7: unknown input 'OverWrit' for task 'FileCopy@1'; did you mean 'OverWrite'?"},
		{"input set twice by case", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      targetfolder: out2\n", "pipeline.yml:6:7: input 'targetfolder' sets 'TargetFolder', which is already set"},
		{"input key twice", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      TargetFolder: again\n", "pipeline.yml:6:7: duplicate key 'TargetFolder'; it is already set on line 5"},
		{"input as list", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: [a, b]\n", "pipeline.yml:5:21: 'TargetFolder' must be text, not a list"},
		{"input as map", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: {a: b}\n", "pipeline.yml:5:21: 'TargetFolder' must be text, not a mapping"},
		{"boolean yes", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      OverWrite: yes\n", "pipeline.yml:6:18: input 'OverWrite' must be one of true, false not 'yes'"},
		{"boolean 1", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      OverWrite: 1\n", "pipeline.yml:6:18: input 'OverWrite' must be one of true, false not '1'"},
		{"boolean shorthand key", "  - bash: echo\n    failOnStderr: maybe\n", "pipeline.yml:4:19: input 'failOnStderr' must be one of true, false not 'maybe'"},
		{"pickList", "  - task: BashScript@1\n    inputs:\n      targetType: bogus\n      script: a\n", "pipeline.yml:5:19: input 'targetType' must be one of filePath, inline not 'bogus'"},
		{"pickList shell", "  - task: Docker@1\n    inputs:\n      command: rm -rf\n", "pipeline.yml:5:16: input 'command' must be one of buildAndPush, build, push, login, logout, start, stop not 'rm -rf'"},
		{"pickList unsupported", "  - task: FileArchive@1\n    inputs:\n      archiveType: 7z\n", "pipeline.yml:5:20: value '7z' of input 'archiveType' is not supported"},
		{"pickList method marker", "  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      method: 'GET;echo INJECTED'\n", "pipeline.yml:6:15: input 'method' must be one of OPTIONS, GET, HEAD, POST, PUT, DELETE, TRACE, PATCH not 'GET;echo INJECTED'"},
		{"int word", "  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      retries: abc\n", "pipeline.yml:6:16: input 'retries' must be a whole number, not 'abc'"},
		{"int float", "  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      timeoutSeconds: '1.5'\n", "pipeline.yml:6:23: input 'timeoutSeconds' must be a whole number, not '1.5'"},
		{"int marker", "  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      retries: ';echo INJECTED'\n", "pipeline.yml:6:16: input 'retries' must be a whole number, not ';echo INJECTED'"},
		{"connection marker", "  - task: HttpRequest@1\n    inputs:\n      serviceConnection: ';echo INJECTED'\n", "pipeline.yml:5:26: input 'serviceConnection': connection ';echo INJECTED' does not exist"},
		{"connection wrong kind", "  - task: HttpRequest@1\n    inputs:\n      serviceConnection: registry\n", "pipeline.yml:5:26: input 'serviceConnection': connection 'registry' is a registry connection, not generic"},
		{"successCriteria broken", "  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      successCriteria: 'eq(root'\n", "pipeline.yml:6:24: input 'successCriteria' is not a valid expression"},
		{"nul in input", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: \"a\\0b\"\n", "pipeline.yml:5:21: input 'TargetFolder' of task 'FileCopy@1' holds a NUL character, which no input accepts"},
		{"nul in script", "  - script: \"echo \\0\"\n", "pipeline.yml:3:13: input 'script' of task 'CommandLine@1' holds a NUL character"},
		{"nul in input name", "  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      \"Target\\0Folder\": x\n", "pipeline.yml:6:7: unknown input 'Target\\0Folder' for task 'FileCopy@1'"},
		{"raw nul byte", "  - script: a\x00b\n", "pipeline.yml:1:1: YAML syntax error: control characters are not allowed"},
		{"over 20 MB", "  - script: " + strings.Repeat("a", 21<<20) + "\n", "pipeline.yml:1:1: the YAML of this run is over the 20 MB limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantDiag(t, compileText(c, "pool: linux-docker-builds\nsteps:\n"+tc.steps), tc.want)
		})
	}
}

// TestNegativeStepsAccepted pins what compiles on purpose and is left to the agent: macros,
// which only the run knows; free text, which reaches a task as written; and a 1 MB value, under
// the 20 MB YAML limit. A marker in free text must reach the plan byte for byte, never run.
func TestNegativeStepsAccepted(t *testing.T) {
	c := newCompiler(t)
	for _, m := range injectionMarkers {
		quoted := "'" + m + "'"
		for _, tc := range []struct{ steps, input string }{
			{"  - script: " + quoted + "\n", "script"},
			{"  - script: a\n    workingDirectory: " + quoted + "\n", "workingDirectory"},
			{"  - task: FileCopy@1\n    inputs:\n      TargetFolder: " + quoted + "\n", "TargetFolder"},
			{"  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      Contents: " + quoted + "\n", "Contents"},
			{"  - task: Docker@1\n    inputs:\n      command: build\n      arguments: " + quoted + "\n", "arguments"},
			{"  - task: GoCli@1\n    inputs:\n      command: build\n      arguments: " + quoted + "\n", "arguments"},
			{"  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      body: " + quoted + "\n", "body"},
		} {
			res := compileText(c, "pool: linux-docker-builds\nsteps:\n"+tc.steps)
			if res.Plan == nil {
				t.Fatalf("%q: %v", tc.steps, res.Diagnostics)
			}
			if got := lastStep(res).Inputs[tc.input]; got != m {
				t.Errorf("%q: input %s is %q, want %q as written", tc.steps, tc.input, got, m)
			}
		}
	}
	for _, steps := range []string{
		"  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      OverWrite: $(x)\n",
		"  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      retries: $(n)\n",
		"  - task: HttpRequest@1\n    inputs:\n      url: file:///etc/passwd\n", // the agent refuses the scheme
		"  - task: FileCopy@1\n    inputs:\n      TargetFolder: " + strings.Repeat("a", 1<<20) + "\n",
		"  - script: " + strings.Repeat("a", 1<<20) + "\n",
		"  - checkout: self\n    path: ../x\n", // the agent refuses it (yaml-reference.md, checkout path rules)
	} {
		if res := compileText(c, "pool: linux-docker-builds\nsteps:\n"+steps); res.Plan == nil {
			t.Errorf("%.80q: %v", steps, res.Diagnostics)
		}
	}
}

// TestNegativeEveryTask runs the same mistakes against every built-in task that ships: no inputs
// at all, an unknown input, a list and a mapping for each input, a value outside each pickList,
// a non-boolean for each boolean, a word for each int and a NUL in the first input.
func TestNegativeEveryTask(t *testing.T) {
	c := newCompiler(t)
	cat := c.Tasks()
	t.Cleanup(func() { cat.AllowRemoteLogin = false })
	cat.AllowRemoteLogin = true // Gated tasks resolve, so their inputs are checked too
	cases := 0
	for _, task := range cat.List() {
		ref := fmt.Sprintf("%s@%d", task.Name, task.Major)
		head := "pool: linux-docker-builds\nsteps:\n  - task: " + ref + "\n"
		if !task.AllowsPool(false) {
			head = "pool: server\nsteps:\n  - task: " + ref + "\n"
		}
		check := func(text, want string) {
			t.Helper()
			cases++
			wantDiag(t, compileText(c, text), want)
		}
		for _, in := range task.Inputs {
			if in.Required && in.Default == "" && in.Unsupported == "" {
				check(head, fmt.Sprintf("pipeline.yml:3:5: task '%s' needs input '%s'", ref, in.Name))
			}
		}
		check(head+"    inputs:\n      NoSuchInput: x\n", fmt.Sprintf("pipeline.yml:5:7: unknown input 'NoSuchInput' for task '%s'", ref))
		first := true
		for _, in := range task.Inputs {
			if in.Unsupported != "" {
				check(head+"    inputs:\n      "+in.Name+": x\n", fmt.Sprintf("pipeline.yml:5:7: input '%s' of task '%s' is not supported", in.Name, ref))
				continue
			}
			line := func(value string) string { return head + "    inputs:\n      " + in.Name + ": " + value + "\n" }
			at := fmt.Sprintf("pipeline.yml:5:%d: ", 7+len(in.Name)+2)
			check(line("[a, b]"), at+fmt.Sprintf("'%s' must be text, not a list", in.Name))
			check(line("{a: b}"), at+fmt.Sprintf("'%s' must be text, not a mapping", in.Name))
			if first {
				first = false
				check(line(`"a\0b"`), at+fmt.Sprintf("input '%s' of task '%s' holds a NUL character", in.Name, ref))
			}
			switch in.Type {
			case "pickList":
				alias := ""
				if in.AcceptsPipelineAlias {
					alias = ", or a resources.pipelines alias"
				}
				check(line("'bogus;echo INJECTED'"), at+fmt.Sprintf("input '%s' must be one of %s%s not 'bogus;echo INJECTED'", in.Name, strings.Join(in.Options, ", "), alias))
			case "boolean":
				check(line("maybe"), at+fmt.Sprintf("input '%s' must be one of true, false not 'maybe'", in.Name))
			case "int":
				check(line("'`echo INJECTED`'"), at+fmt.Sprintf("input '%s' must be a whole number, not '`echo INJECTED`'", in.Name))
			}
		}
	}
	if cases < 1000 {
		t.Fatalf("only %d cases ran; the catalogue sweep lost its tasks", cases)
	}
	t.Logf("%d cases over %d tasks", cases, len(cat.List()))
}

// TestBugCheckoutOptionsUnchecked: yaml-reference.md types clean, persistCredentials and
// workspaceRepo as boolean and fetchDepth as number, but the schema keeps any text, so a literal
// mistake compiles. The agent now fails the step (checkout.go), yet the compiler could say so
// at the value, as it does for timeoutInMinutes. Fix: pipeline/schema checkout decoding.
func TestBugCheckoutOptionsUnchecked(t *testing.T) {
	c := newCompiler(t)
	for _, tc := range []struct{ steps, at string }{
		{"  - checkout: self\n    clean: maybe\n", "pipeline.yml:4:12: "},
		{"  - checkout: self\n    persistCredentials: maybe\n", "pipeline.yml:4:25: "},
		{"  - checkout: self\n    workspaceRepo: 1\n", "pipeline.yml:4:20: "},
		{"  - checkout: self\n    fetchDepth: abc\n", "pipeline.yml:4:17: "},
		{"  - checkout: self\n    fetchDepth: -1\n", "pipeline.yml:4:17: "},
	} {
		if res := compileText(c, "pool: linux-docker-builds\nsteps:\n"+tc.steps); res.Plan != nil {
			t.Errorf("%q compiled; want an error at %s", tc.steps, tc.at)
		}
	}
}

// TestNulOutsideInputs: the scheduler holds that "NUL never comes from a pipeline" and uses NUL
// to mark secrets (scheduler/variables.go groupMarker), and the plan is stored as jsonb, which
// cannot hold \u0000. A YAML "\0" escape in a variable, an env value, a displayName or a
// condition used to compile; now Compile refuses it at its place.
func TestNulOutsideInputs(t *testing.T) {
	c := newCompiler(t)
	for _, tc := range []struct{ text, want string }{
		{"pool: linux-docker-builds\nvariables:\n  A: \"\\0secret\\0group\\0prod\\0dbpass\\0\"\nsteps:\n  - script: echo $(A)\n", "pipeline.yml:3:6: "},
		{"pool: linux-docker-builds\nsteps:\n  - script: a\n    env:\n      A: \"x\\0y\"\n", "pipeline.yml:5:10: "},
		{"pool: linux-docker-builds\nsteps:\n  - script: a\n    displayName: \"x\\0y\"\n", "pipeline.yml:4:18: "},
		{"pool: linux-docker-builds\nsteps:\n  - script: a\n    condition: \"eq('\\0', '')\"\n", "pipeline.yml:4:16: "},
	} {
		wantDiag(t, compileText(c, tc.text), tc.want+"this text holds a NUL character, which a pipeline cannot use")
	}
}

// fuzzSeeds are valid steps, one or more per seed, that the fuzzer mutates.
var fuzzSeeds = []string{
	"  - script: make test\n    workingDirectory: src\n    failOnStderr: true\n",
	"  - bash: ./build.sh\n    name: build\n    env:\n      A: b\n",
	"  - pwsh: Get-ChildItem\n    errorActionPreference: continue\n",
	"  - powershell: Write-Host hi\n    condition: succeeded()\n",
	"  - checkout: self\n    fetchDepth: 0\n    clean: true\n",
	"  - checkout: none\n  - publish: out\n    artifact: drop\n",
	"  - download: current\n    artifact: drop\n    patterns: '**/*.zip'\n",
	"  - task: FileCopy@1\n    inputs:\n      SourceFolder: src\n      Contents: |\n        **\n        !**/*.map\n      TargetFolder: out\n",
	"  - task: FileExtract@1\n    inputs:\n      archiveFilePatterns: '*.zip'\n      destinationFolder: out\n",
	"  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      method: GET\n      retries: '2'\n      successCriteria: eq(root, 'ok')\n",
	"  - task: Docker@1\n    inputs:\n      command: build\n      repository: acme/api\n      arguments: --pull\n",
	"  - task: PipelineCache@1\n    inputs:\n      key: 'npm | package-lock.json'\n      path: .npm\n",
	"  - task: BashScript@1\n    inputs:\n      targetType: filePath\n      filePath: run.sh\n    timeoutInMinutes: 5\n    retryCountOnTaskFailure: 2\n",
	"  - task: FileCopy@1\n    inputs:\n      TargetFolder: out\n      OverWrite: $(x)\n    continueOnError: true\n    enabled: false\n",
}

// FuzzCompile feeds mutated steps under a known pool. The compiler must not panic, and it must
// return a plan exactly when it reports no error.
func FuzzCompile(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Add("  - task: ''\n")
	f.Add("  - task: FileCopy@1\n    inputs:\n      TargetFolder: \"a\\0b\"\n")
	compilerOnce.Do(func() { compilerInst, compilerErr = New() })
	if compilerErr != nil {
		f.Fatal(compilerErr)
	}
	f.Fuzz(func(t *testing.T, steps string) {
		res := compileText(compilerInst, "pool: linux-docker-builds\nsteps:\n"+steps)
		errs := 0
		for _, d := range res.Diagnostics {
			if d.Severity == diag.Error {
				errs++
			}
			if d.Line < 1 || d.Col < 1 || d.Message == "" || strings.ContainsRune(d.Message, 0) {
				t.Fatalf("diagnostic without a place or a message, or with a NUL: %+v", d)
			}
		}
		if (res.Plan != nil) == (errs > 0) {
			t.Fatalf("plan %v with %d errors: %v", res.Plan != nil, errs, res.Diagnostics)
		}
	})
}

// lastStep is the last step of the first job; a job starts with its implicit checkout.
func lastStep(res Result) *plan.Step {
	s := res.Plan.Stages[0].Jobs[0].Steps
	return s[len(s)-1]
}
