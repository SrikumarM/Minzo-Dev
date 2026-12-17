// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

// steps returns the steps of the first job, as compact JSON per step.
func steps(t *testing.T, p *plan.Plan) []string {
	t.Helper()
	var out []string
	for _, s := range p.Stages[0].Jobs[0].Steps {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

const stepDefaults = `"condition":"succeeded()","continueOnError":false,"enabled":true,"timeoutInMinutes":0,"retryCountOnTaskFailure":0`

func TestShorthandsCompileToTasks(t *testing.T) {
	p, _ := compileOK(t, pipeline(`  - checkout: none
  - script: make test
    workingDirectory: src
    failOnStderr: true
  - bash: ./build.sh
  - pwsh: Get-ChildItem
    errorActionPreference: continue
  - powershell: Write-Host hi
    ignoreLASTEXITCODE: true
  - publish: out
    artifact: drop
  - download: current
    artifact: drop
    patterns: '**/*.zip'
  - task: filecopy@1
    inputs:
      SourceFolder: src
      Contents: '**'
      TargetFolder: out
`))
	want := []string{
		`{"kind":"task","displayName":"make test",` + stepDefaults + `,"task":"CommandLine","major":1,"version":"1.0.0","inputs":{"failOnStderr":"true","script":"make test","workingDirectory":"src"}}`,
		`{"kind":"task","displayName":"./build.sh",` + stepDefaults + `,"task":"BashScript","major":1,"version":"1.0.0","inputs":{"script":"./build.sh","targetType":"inline"}}`,
		`{"kind":"task","displayName":"Get-ChildItem",` + stepDefaults + `,"task":"PowerShellScript","major":1,"version":"1.0.0","inputs":{"errorActionPreference":"continue","pwsh":"true","script":"Get-ChildItem","targetType":"inline"}}`,
		`{"kind":"task","displayName":"Write-Host hi",` + stepDefaults + `,"task":"PowerShellScript","major":1,"version":"1.0.0","inputs":{"ignoreLASTEXITCODE":"true","script":"Write-Host hi","targetType":"inline"}}`,
		`{"kind":"task","displayName":"Publish drop",` + stepDefaults + `,"task":"ArtifactPublish","major":1,"version":"1.0.0","inputs":{"artifact":"drop","targetPath":"out"}}`,
		`{"kind":"task","displayName":"Download drop",` + stepDefaults + `,"task":"ArtifactDownload","major":1,"version":"1.0.0","inputs":{"artifactName":"drop","buildType":"current","itemPattern":"**/*.zip"}}`,
		`{"kind":"task","displayName":"filecopy@1",` + stepDefaults + `,"task":"FileCopy","major":1,"version":"1.0.0","inputs":{"Contents":"**","SourceFolder":"src","TargetFolder":"out"}}`,
	}
	got := steps(t, p)
	if len(got) != len(want) {
		t.Fatalf("got %d steps:\n%s", len(got), strings.Join(got, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("step %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}

func TestDefaultsWrittenOut(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": `pool: linux-docker-builds
stages:
  - stage: Build
    jobs:
      - job: A
        steps:
          - script: a
      - job: Approve
        pool: server
        steps:
          - task: Wait@1
            inputs:
              delayForMinutes: '1'
  - stage: Test
    dependsOn: build
    jobs:
      - job: T
        dependsOn: []
        steps:
          - task: ArtifactDownload@1
            inputs:
              artifactName: drop
  - stage: Docs
    jobs:
      - job: D
        steps:
          - script: d
  - stage: Parallel
    dependsOn: []
    jobs:
      - job: P
        steps:
          - script: p
`})
	var deps []string
	for _, st := range p.Stages {
		deps = append(deps, fmt.Sprintf("%s<-%v", st.Name, st.DependsOn))
	}
	if fmt.Sprint(deps) != "[Build<-[] Test<-[Build] Docs<-[Test] Parallel<-[]]" {
		t.Fatalf("dependsOn %v", deps)
	}
	build := p.Stages[0]
	if k := build.Jobs[0].Steps[0]; k.Kind != plan.StepCheckout || k.Repository != "self" {
		t.Fatalf("an agent job gets checkout: self first, got %+v", k)
	}
	if s := build.Jobs[1].Steps; len(s) != 1 || s[0].Task != "Wait" || !build.Jobs[1].Pool.Server {
		t.Fatalf("a server job gets no checkout, got %+v", s)
	}
	dl := p.Stages[1].Jobs[0].Steps[1]
	if dl.Inputs["buildType"] != "current" {
		t.Fatalf("ArtifactDownload@1 without buildType must say current, got %v", dl.Inputs)
	}
	j := build.Jobs[0]
	if j.TimeoutInMinutes != 60 || j.CancelTimeoutInMinutes != 5 || j.Condition != "succeeded()" || p.LockBehavior != "sequential" || !p.AppendCommitMessageToRunName {
		t.Fatalf("defaults not written: %+v", j)
	}
}

func TestStepsShapeAndEscapes(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": `pool: linux-docker-builds
timeoutInMinutes: 30
variables:
  literal: $$[ variables.x ]
  runtime: $[ counter(variables['Build.SourceBranchName'], 0) ]
  System.Debug: 'true'
steps:
  - script: echo $$(Build.BuildId) $(Build.BuildId)
`})
	st, j := p.Stages[0], p.Stages[0].Jobs[0]
	if st.Name != "__default" || j.Name != "__default" || j.TimeoutInMinutes != 30 {
		t.Fatalf("steps shape: stage %s job %s timeout %d", st.Name, j.Name, j.TimeoutInMinutes)
	}
	if got := j.Steps[1].Inputs["script"]; got != "echo $$(Build.BuildId) $(Build.BuildId)" {
		t.Fatalf("$$( must reach the Plan unchanged, got %q", got)
	}
	b, _ := json.Marshal(p.Variables)
	if string(b) != `[{"name":"literal","value":"$[ variables.x ]"},{"name":"runtime","value":"$[ counter(variables['Build.SourceBranchName'], 0) ]","runtime":true},{"name":"System.Debug","value":"true"}]` {
		t.Fatalf("variables %s", b)
	}
}

func TestDeploymentHooks(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": `jobs:
  - deployment: Deploy
    pool: linux-docker-builds
    environment: staging.web-01
    strategy:
      runOnce:
        deploy:
          steps:
            - download: none
            - script: ./deploy.sh
        on:
          failure:
            steps:
              - script: ./rollback.sh
`})
	j := p.Stages[0].Jobs[0]
	d := j.Deployment
	if j.Kind != plan.KindDeployment || j.Environment.Name != "staging" || j.Environment.ResourceName != "web-01" || d.Strategy != "runOnce" {
		t.Fatalf("got %+v %+v", j, d)
	}
	if h := d.Hooks["deploy"]; h.AutoDownload || len(h.Steps) != 1 || h.Steps[0].Task != "CommandLine" {
		t.Fatalf("download: none must turn off autoDownload and add no step: %+v", h)
	}
	if h := d.Hooks["onFailure"]; h == nil || h.Steps[0].Inputs["script"] != "./rollback.sh" {
		t.Fatalf("on.failure missing: %+v", d.Hooks)
	}
}

// deployment is a one-deployment pipeline: extra holds the job keys before environment, env the
// environment value and strategy the strategy body.
func deployment(extra, env, strategy string) map[string]string {
	return map[string]string{"self:pipeline.yml": "jobs:\n  - deployment: D\n" + extra + "    environment:" + env + "\n    strategy:\n" + strategy}
}

const runOnceScript = "      runOnce:\n        deploy:\n          steps: [ {script: a} ]\n"

// TestDeploymentRules: R20, R44 and R45.
func TestDeploymentRules(t *testing.T) {
	onPool := "    pool: linux-docker-builds\n"
	// R20: a hook-level pool fails at the pool line.
	compileFails(t, deployment(onPool, " staging", "      runOnce:\n        deploy:\n          pool: linux\n          steps: [ {script: a} ]\n"),
		"pipeline.yml:8:11: 'hook.pool' is not supported: all hooks of a target run on one agent; set 'pool' on the deployment")
	// R44: a deployment cannot run in pool: server, with or without VM resources.
	compileFails(t, deployment("    pool: server\n", " staging", runOnceScript), "pipeline.yml:3:11: deployment 'D' cannot run in pool: server")
	compileFails(t, deployment("    pool: server\n", " staging.web-01", runOnceScript), "pipeline.yml:3:11: deployment 'D' cannot run in pool: server")
	// R45: step names are unique across every hook of a deployment; the second one fails.
	compileFails(t, deployment(onPool, " staging", `      runOnce:
        preDeploy:
          steps:
            - script: a
              name: meta
        deploy:
          steps:
            - script: b
              name: Meta
`), "pipeline.yml:14:21: deployment 'D' has two steps named 'Meta'")
	compileFails(t, pipeline("  - script: a\n    name: meta\n  - script: b\n    name: meta\n"), "pipeline.yml:6:11: job '__default' has two steps named 'meta'")
}

// TestEnvironmentSelectors: a resource selector without resourceType makes a VM deployment
// (AS6, R44), which needs no pool; a bare name needs one.
func TestEnvironmentSelectors(t *testing.T) {
	for _, env := range []string{" staging.web-01", " { name: staging, tags: web }", " { name: staging, resourceName: web-01 }", " { name: staging, resourceId: 7 }",
		" { name: staging, tags: '!iis' }", " { name: staging, tags: none }", " { name: staging, tags: 'web,!iis' }"} {
		p, _ := compileOK(t, deployment("", env, runOnceScript))
		if e := p.Stages[0].Jobs[0].Environment; e.ResourceType != "virtualMachine" {
			t.Errorf("environment:%s gave %+v, want resourceType virtualMachine", env, e)
		}
	}
	compileFails(t, deployment("", " staging", runOnceScript), "pipeline.yml:2:17: job 'D' has no pool")
	// ADR 0068: tags that would silently reach every resource do not compile.
	for tags, want := range map[string]string{
		"'!'":       "tags '!': '!' needs one tag after it, such as '!iis'",
		"'!!iis'":   "tags '!!iis': '!' needs one tag after it, such as '!iis'",
		"','":       "tags names no tag; leave tags out to target every resource",
		"'!$(tag)'": "tags '!$(tag)' uses $( ), which is not expanded here; use ${{ }}",
		"!iis":      "explicit tags such as '!iis' are not supported",
	} {
		compileFails(t, deployment("", "\n      name: staging\n      tags: "+tags, runOnceScript), "pipeline.yml:5:13: "+want)
	}
}

// TestPoolResources: resourceType pool takes the same selectors as virtualMachine and, like it,
// needs no job pool (ADR-0067); any other type is refused.
func TestPoolResources(t *testing.T) {
	for _, env := range []string{" { name: staging, resourceType: pool }", " { name: staging, resourceType: pool, resourceName: web }",
		" { name: staging, resourceType: pool, resourceId: 7 }", " { name: staging, resourceType: pool, tags: 'web,eu' }"} {
		p, _ := compileOK(t, deployment("", env, runOnceScript))
		if e := p.Stages[0].Jobs[0].Environment; e.ResourceType != "pool" || p.Stages[0].Jobs[0].Pool != nil {
			t.Errorf("environment:%s gave %+v, want resourceType pool and no job pool", env, e)
		}
	}
	compileFails(t, deployment("", " { name: staging, resourceType: vm }", runOnceScript),
		"pipeline.yml:3:49: resourceType must be virtualMachine or pool, not 'vm'")
	compileFails(t, deployment("", " { name: staging, resourceType: Kubernetes }", runOnceScript),
		"pipeline.yml:3:49: resourceType 'Kubernetes' is not supported: only virtualMachine and pool resources exist")
}

// TestOfflineTargets: offlineTargets is fail or skip, only with a resource type, explicit or
// implied; a plan without it does not carry the key.
func TestOfflineTargets(t *testing.T) {
	for env, want := range map[string]string{" { name: staging, resourceType: pool, offlineTargets: skip }": "skip",
		" { name: staging, resourceType: virtualMachine, offlineTargets: fail }": "fail", " { name: staging, tags: web, offlineTargets: skip }": "skip"} {
		p, _ := compileOK(t, deployment("", env, runOnceScript))
		if e := p.Stages[0].Jobs[0].Environment; e.OfflineTargets != want {
			t.Errorf("environment:%s gave %+v, want offlineTargets %s", env, e, want)
		}
	}
	p, _ := compileOK(t, deployment("", " { name: staging, resourceType: virtualMachine }", runOnceScript))
	if b, err := encodePlan(p); err != nil || strings.Contains(string(b), "offlineTargets") {
		t.Fatalf("a plan without offlineTargets carries it (%v):\n%s", err, b)
	}
	compileFails(t, deployment("", " { name: staging, resourceType: pool, offlineTargets: ignore }", runOnceScript),
		"pipeline.yml:3:71: offlineTargets must be fail or skip, not 'ignore'")
	compileFails(t, deployment("    pool: linux-docker-builds\n", " { name: staging, offlineTargets: skip }", runOnceScript),
		"pipeline.yml:4:35: offlineTargets needs resources to target: set resourceType, resourceName, resourceId or tags")
}

// TestRollingWithoutResources: rolling with no resource selector compiles with one warning at
// the strategy (R12); with a selector it is a VM deployment and gets none.
func TestRollingWithoutResources(t *testing.T) {
	rolling := "      rolling:\n        deploy:\n          steps: [ {script: a} ]\n"
	p, ds := compileOK(t, deployment("    pool: linux-docker-builds\n", " staging", rolling))
	if p.Stages[0].Jobs[0].Deployment.Strategy != "rolling" || len(ds) != 1 ||
		ds[0].String() != "pipeline.yml:6:7: warning: rolling without VM resources runs as one lifecycle dispatch on an agent of the deployment's pool" {
		t.Fatalf("got %v", ds)
	}
	if _, ds := compileOK(t, deployment("", " { name: staging, tags: web }", rolling)); len(ds) != 0 {
		t.Fatalf("rolling over VM resources warned: %v", ds)
	}
	if _, ds := compileOK(t, deployment("", " { name: staging, resourceType: pool }", rolling)); len(ds) != 0 {
		t.Fatalf("rolling over pool resources warned: %v", ds)
	}
}

// TestTimeoutBounds is R53.
func TestTimeoutBounds(t *testing.T) {
	agent := func(keys string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\n" + keys + "steps: [ {script: a} ]\n"}
	}
	server := func(keys string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: server\n" + keys + "steps:\n  - task: Wait@1\n    inputs:\n      delayForMinutes: '1'\n"}
	}
	compileOK(t, agent("timeoutInMinutes: 360\ncancelTimeoutInMinutes: 60\n"))
	compileFails(t, agent("timeoutInMinutes: 361\n"), "pipeline.yml:2:19: timeoutInMinutes must be at most 360 for a job on an agent, not 361")
	compileFails(t, agent("cancelTimeoutInMinutes: 61\n"), "pipeline.yml:2:25: cancelTimeoutInMinutes must be at most 60, not 61")
	compileOK(t, server("timeoutInMinutes: 43200\n"))
	compileFails(t, server("timeoutInMinutes: 43201\n"), "pipeline.yml:2:19: timeoutInMinutes must be at most 43200 for a pool: server job, not 43201")
	compileFails(t, server("cancelTimeoutInMinutes: 61\n"), "pipeline.yml:2:25: cancelTimeoutInMinutes must be at most 60, not 61")
	compileFails(t, deployment("    pool: linux-docker-builds\n    timeoutInMinutes: 361\n", " staging", runOnceScript),
		"pipeline.yml:4:23: timeoutInMinutes must be at most 360 for a job on an agent, not 361")
}

// TestServerJobCheckout: a pool: server job has no workspace, so only checkout: none compiles.
func TestServerJobCheckout(t *testing.T) {
	server := func(alias string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: server\nsteps:\n  - checkout: " + alias + "\n  - task: Wait@1\n    inputs:\n      delayForMinutes: '1'\n"}
	}
	compileOK(t, server("none"))
	for _, alias := range []string{"self", "templates"} {
		compileFails(t, server(alias), "pipeline.yml:3:5: a pool: server job has no workspace, so it cannot check out a repository; remove the step or use checkout: none")
	}
}

// TestKeyDiagnostics is AE2and the unsupported keys of docs/yaml-reference.md.
func TestKeyDiagnostics(t *testing.T) {
	job := func(extra string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\njobs:\n  - job: Release\n" + extra + "    steps:\n      - script: a\n"}
	}
	compileFails(t, job("    dependOn: Build\n"), "pipeline.yml:4:5: unknown key 'dependOn' in job 'Release'; did you mean 'dependsOn'?")
	compileOK(t, job("    container: sdk\n"))
	compileFails(t, job("    pool:\n      vmImage: ubuntu-latest\n"), "pipeline.yml:5:7: 'pool.vmImage' is not supported: there are no hosted agents; use 'pool.name'")
	compileFails(t, pipeline("  - checkout: self\n    lfs: true\n"), "pipeline.yml:4:5: 'checkout.lfs' is not supported: git LFS is not shipped")
	compileOK(t, pipeline("  - script: a\n    target: host\n"))
	compileFails(t, map[string]string{"self:pipeline.yml": "jobs:\n  - deployment: D\n    pool: linux-docker-builds\n    environment: e\n    strategy:\n      canary:\n        increments: [10]\n"},
		"pipeline.yml:6:7: 'strategy.canary' is not supported: only runOnce and rolling exist")
	compileOK(t, map[string]string{"self:pipeline.yml": "resources:\n  containers: []\npool: linux-docker-builds\nsteps:\n  - script: a\n"})

	// uses is ignored with one warning; the compile succeeds.
	p, ds := compileOK(t, job("    uses:\n      pools: [x]\n"))
	if p == nil || len(ds) != 1 || ds[0].String() != "pipeline.yml:4:5: warning: 'uses' is ignored" {
		t.Fatalf("got %v", ds)
	}
}

func TestTaskDiagnostics(t *testing.T) {
	// AE1.
	compileOK(t, pipeline("  - task: FileCopy@1\n    inputs:\n      Contents: '**'\n      TargetFolder: out\n"))
	compileFails(t, pipeline("  - task: CloudFileCopy@1\n"), "pipeline.yml:3:5: task 'CloudFileCopy@1' is tier Cloud: task not implemented yet")
	compileFails(t, pipeline("  - task: CopyFile@1\n"), "pipeline.yml:3:5: unknown task 'CopyFile@1'; did you mean 'FileCopy@1'?")
	compileFails(t, pipeline("  - task: ShScript@1\n"), "pipeline.yml:3:5: ShScript@1 was removed; use BashScript@1")
	compileFails(t, pipeline("  - task: FileArchive@1\n    inputs:\n      archiveType: 7z\n"), "pipeline.yml:5:20: value '7z' of input 'archiveType' is not supported")
	compileFails(t, pipeline("  - task: Wait@1\n    inputs:\n      delayForMinutes: '1'\n"), "pipeline.yml:3:5: task 'Wait@1' runs only in a pool: server job")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: server\nsteps:\n  - script: a\n"}, "pipeline.yml:3:5: task 'CommandLine@1' cannot run in a pool: server job")
	compileFails(t, pipeline("  - download: api\n    artifact: x\n"), "pipeline.yml:3:15: download 'api' needs a pipeline resource named 'api'")
	compileFails(t, pipeline("  - publish: out\n"), "pipeline.yml:3:5: publish needs 'artifact'")
	compileFails(t, pipeline("  - checkout: tools\n"), "pipeline.yml:3:15: checkout 'tools' needs a repository resource named 'tools'")
	compileFails(t, pipeline("  - script: a\n    bash: b\n"), "pipeline.yml:4:5: a step has one of")
}

func TestNameDiagnostics(t *testing.T) {
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\njobs:\n  - job: Build\n    steps: [ {script: a} ]\n  - job: build\n    steps: [ {script: b} ]\n"},
		"pipeline.yml:5:10: job 'build' is declared twice; the first is 'Build'")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\njobs:\n  - job: A\n    dependsOn: C\n    steps: [ {script: a} ]\n  - job: B\n    dependsOn: A\n    steps: [ {script: b} ]\n  - job: C\n    dependsOn: B\n    steps: [ {script: c} ]\n"},
		"pipeline.yml:3:10: jobs depend on each other in a cycle: A -> C -> B -> A")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nstages:\n  - stage: A\n    dependsOn: Bild\n    jobs: [ {job: J, steps: [ {script: a} ]} ]\n  - stage: Build\n    jobs: [ {job: J, steps: [ {script: a} ]} ]\n"},
		"pipeline.yml:4:16: stage 'A' depends on 'Bild', which does not exist; did you mean 'Build'?")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nstages:\n  - stage: 1st\n    jobs: [ {job: J, steps: [ {script: a} ]} ]\n"},
		"pipeline.yml:3:12: stage name '1st' may use only letters, digits and '_'")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nvariables:\n  build.sourceBranch: refs/heads/main\nsteps: [ {script: a} ]\n"},
		"pipeline.yml:3:3: variable 'build.sourceBranch' uses the reserved prefix 'build.'")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nvariables:\n  - name: SecretKey\n    value: x\nsteps: [ {script: a} ]\n"},
		"pipeline.yml:3:11: variable 'SecretKey' starts with 'secret'")
}

func TestPoolDiagnostics(t *testing.T) {
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: no-such-pool\nsteps: [ {script: a} ]\n"}, "pipeline.yml:1:7: pool 'no-such-pool' does not exist")
	compileFails(t, map[string]string{"self:pipeline.yml": "steps: [ {script: a} ]\n"}, "pipeline.yml:1:1: job '__default' has no pool")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool:\n  demands: [docker]\nsteps: [ {script: a} ]\n"}, "pipeline.yml:2:3: pool needs 'name'")
	compileOK(t, map[string]string{"self:pipeline.yml": "pool: $(poolName)\nsteps: [ {script: a} ]\n"})
}

// TestEnvironmentsMustExist: the resolver says whether a deployment's environment exists (R12).
func TestEnvironmentsMustExist(t *testing.T) {
	deploy := func(env string) map[string]string {
		return map[string]string{"self:pipeline.yml": "jobs:\n  - deployment: D\n    pool: linux-docker-builds\n    environment:" + env +
			"\n    strategy:\n      runOnce:\n        deploy:\n          steps: [ {script: a} ]\n"}
	}
	compileOK(t, deploy(" staging.web-01"))
	compileFails(t, deploy(" nosuch.web-01"), "pipeline.yml:4:18: environment 'nosuch' does not exist")
	compileFails(t, deploy("\n      name: nosuch"), "pipeline.yml:5:13: environment 'nosuch' does not exist")
}

// TestConnectionInputs: the resolver checks each connection:<kind> input, reported at its value
// (R12). A $(macro) is known only at run time.
func TestConnectionInputs(t *testing.T) {
	step := func(conn string) map[string]string {
		return pipeline("  - task: HttpRequest@1\n    inputs:\n      serviceConnection: " + conn + "\n")
	}
	compileOK(t, step("api"))
	compileOK(t, step("$(conn)"))
	compileFails(t, step("nosuch"), "pipeline.yml:5:26: input 'serviceConnection': connection 'nosuch' does not exist")
	compileFails(t, step("registry"), "pipeline.yml:5:26: input 'serviceConnection': connection 'registry' is a registry connection, not generic")
}

// TestHttpRequestRules: in pool: server the base URL comes only from a generic connection (AE5,
// R19); on an agent from a connection or url, never both; and successCriteria must parse.
func TestHttpRequestRules(t *testing.T) {
	server := func(inputs string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: server\nsteps:\n  - task: HttpRequest@1\n    inputs:\n" + inputs}
	}
	compileOK(t, server("      serviceConnection: api\n"))
	compileFails(t, server("      url: http://169.254.169.254/\n"), "pipeline.yml:5:7: input 'url' of task 'HttpRequest@1' cannot be used in a pool: server job")
	compileOK(t, pipeline("  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n"))
	compileFails(t, pipeline("  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      serviceConnection: api\n"),
		"pipeline.yml:5:7: task 'HttpRequest@1' takes 'url' or 'serviceConnection', not both")
	compileFails(t, pipeline("  - task: HttpRequest@1\n    inputs:\n      url: https://example.com\n      connectionType: connectedServiceNamePlatform\n      platformServiceConnection: api\n"),
		"pipeline.yml:5:7: task 'HttpRequest@1' takes 'url' or 'platformServiceConnection', not both")
	compileFails(t, pipeline("  - task: HttpRequest@1\n    inputs:\n      serviceConnection: api\n      successCriteria: eq(root['a'],\n"),
		"pipeline.yml:6:24: input 'successCriteria' is not a valid expression")
}

// TestRepositoryTriggers: a repository resource's trigger names the repository it watches, as
// literals, since the server reads it without compiling (KTD11).
func TestRepositoryTriggers(t *testing.T) {
	file := func(endpoint string) map[string]string {
		return map[string]string{"self:pipeline.yml": `resources:
  repositories:
    - repository: tools
      name: platform/tools
      endpoint: ` + endpoint + `
      trigger: [ main ]
    - repository: templates
      name: platform/pipeline-templates
pool: linux-docker-builds
steps:
  - script: a
`}
	}
	pinTools := func(_ *Context, r *fakeResolver) { r.pins["tools"] = templatesSHA }
	res := compileFiles(t, file("tools-repo"), pinTools)
	if res.Plan == nil {
		t.Fatalf("compile failed: %v", res.Diagnostics)
	}
	rt := res.Triggers.Repositories
	if len(rt) != 1 || rt[0].Alias != "tools" || rt[0].Name != "platform/tools" || rt[0].Endpoint != "tools-repo" ||
		fmt.Sprint(rt[0].Trigger.Branches.Include) != "[main]" {
		t.Fatalf("repository triggers %+v", rt)
	}
	compileFails(t, file("${{ parameters.conn }}"), "pipeline.yml:5:17: '${{ }}' is not allowed in 'endpoint'", pinTools)
}

func TestRuntimeExpressionDiagnostics(t *testing.T) {
	compileFails(t, pipeline("  - script: a\n    condition: and(succeeded(), nosuch())\n"), "pipeline.yml:4:16: condition: unknown function 'nosuch'")
	compileFails(t, pipeline("  - script: a\n    condition: eq(counter('x', 0), 1)\n"), "pipeline.yml:4:16: condition: counter() is allowed only as the whole $[ ] value of a variable")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nvariables:\n  v: $[ format('{0}', counter('x', 0)) ]\nsteps: [ {script: a} ]\n"},
		"pipeline.yml:3:6: variable 'v': counter() is allowed only")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nvariables:\n  v: prefix-$[ variables.x ]\nsteps: [ {script: a} ]\n"},
		"pipeline.yml:3:6: variable 'v': a runtime expression $[ ] must be the whole value")
	compileFails(t, map[string]string{"self:pipeline.yml": "trigger:\n  branches:\n    include: [ '${{ variables.branch }}' ]\npool: linux-docker-builds\nsteps: [ {script: a} ]\n"},
		"pipeline.yml:3:16: '${{ }}' is not allowed in 'trigger'")
}

// TestTriggers: the parsed triggers come back even when the compile fails later.
func TestTriggers(t *testing.T) {
	res := compileFiles(t, map[string]string{"self:pipeline.yml": `trigger:
  batch: true
  branches:
    include: [ main, release/* ]
pr: none
schedules:
  - cron: '0 2 * * *'
    branches: [ main ]
    always: true
steps:
  - task: NoSuch@1
`})
	if res.Plan != nil {
		t.Fatal("want a failed compile")
	}
	tr := res.Triggers
	if tr.Trigger == nil || !tr.Trigger.Batch || fmt.Sprint(tr.Trigger.Branches.Include) != "[main release/*]" || tr.PR == nil || !tr.PR.None ||
		len(tr.Schedules) != 1 || tr.Schedules[0].Cron != "0 2 * * *" || !tr.Schedules[0].Always {
		t.Fatalf("triggers %+v", tr)
	}
}

// TestTriggersSurviveShapeErrors: a pipeline with no stages, jobs or steps still reports the
// trigger rules it parsed, so the server does not treat `trigger: none` as "run on every push".
func TestTriggersSurviveShapeErrors(t *testing.T) {
	res := compileFiles(t, map[string]string{"self:pipeline.yml": "trigger: none\npool: linux-docker-builds\n"})
	if res.Plan != nil || res.Triggers.Trigger == nil || !res.Triggers.Trigger.None {
		t.Fatalf("triggers %+v", res.Triggers)
	}
}

// TestExtendsExpandsRootKeys: keys next to extends that the server does not read early take
// ${{ }} like any other root key.
func TestExtendsExpandsRootKeys(t *testing.T) {
	p, _ := compileOK(t, map[string]string{
		"self:pipeline.yml": "appendCommitMessageToRunName: ${{ eq(1, 2) }}\nextends:\n  template: base.yml\n",
		"self:base.yml":     "pool: linux-docker-builds\nsteps:\n  - script: a\n",
	})
	if p.AppendCommitMessageToRunName {
		t.Fatal("appendCommitMessageToRunName must be the expanded false")
	}
}

// TestPinnedTemplates: a parameterized ref is pinned with its evaluated value, and every
// template read from that repository uses the pinned SHA (DirSource fails any other).
func TestPinnedTemplates(t *testing.T) {
	var r *fakeResolver
	p, _ := compileOK(t, map[string]string{
		"self:pipeline.yml": `parameters:
  - name: templatesRef
    type: string
    default: refs/tags/v3.2.0
resources:
  repositories:
    - repository: templates
      name: platform/pipeline-templates
      ref: ${{ parameters.templatesRef }}
pool: linux-docker-builds
steps:
  - template: steps/a.yml@templates
`,
		"templates:steps/a.yml": "steps:\n  - script: from templates\n",
	}, func(ctx *Context, fr *fakeResolver) {
		ctx.Parameters = map[string]string{"templatesRef": "refs/tags/v4.0.0"}
		r = fr
	})
	if fmt.Sprint(r.asked) != "[templates@refs/tags/v4.0.0]" {
		t.Fatalf("asked %v", r.asked)
	}
	if repo := p.Resources.Repositories[0]; repo.Ref != "refs/tags/v4.0.0" || repo.SHA != templatesSHA || p.TemplatesUsed[0].SHA != templatesSHA {
		t.Fatalf("got %+v %+v", repo, p.TemplatesUsed)
	}
	if v := p.Parameters[0]; v.Name != "templatesRef" || v.Value != "refs/tags/v4.0.0" {
		t.Fatalf("parameters %+v", p.Parameters)
	}
}

// TestDiagnosticCap: a file with more than 100 errors reports exactly 100.
func TestDiagnosticCap(t *testing.T) {
	text := strings.Repeat("  - task: NoSuch@1\n", 150)
	res := compileFiles(t, pipeline(text))
	if res.Plan != nil || len(res.Diagnostics) != 100 {
		t.Fatalf("got %d diagnostics", len(res.Diagnostics))
	}
}

func TestMissingPipelineFile(t *testing.T) {
	res := newCompiler(t).Compile(fixedContext("pipeline.yml"), ytree.DirSource{"self": {Dir: t.TempDir(), SHA: fixedCommit}}, newResolver())
	if res.Plan != nil || len(res.Diagnostics) != 1 || !strings.HasPrefix(res.Diagnostics[0].String(), "pipeline.yml:1:1: pipeline file 'pipeline.yml' not found") {
		t.Fatalf("got %v", res.Diagnostics)
	}
}

// A step that names a renamed task compiles as the new task, with a warning (ADR 0053).
func TestRenamedTaskCompiles(t *testing.T) {
	p, ds := compileOK(t, pipeline("  - task: ContainerImage@1\n    inputs:\n      command: stop\n      container: c1\n"))
	if got := strings.Join(steps(t, p), " "); !strings.Contains(got, `"task":"Docker","major":1`) {
		t.Errorf("steps %s, want Docker@1", got)
	}
	if got := fmt.Sprint(ds); !strings.Contains(got, "pipeline.yml:3:5: warning: ContainerImage@1 is now Docker@1") {
		t.Errorf("diagnostics %s, want the rename warning", got)
	}
}

// TestStrategyBounds: each slot is a job, so a strategy makes at most as many jobs as a stage holds.
func TestStrategyBounds(t *testing.T) {
	job := func(strategy string) map[string]string {
		return map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nstrategy:\n" + strategy + "steps: [ {script: a} ]\n"}
	}
	matrix := func(n int) string {
		var b strings.Builder
		b.WriteString("  matrix:\n")
		for i := range n {
			fmt.Fprintf(&b, "    leg%d: { n: '%d' }\n", i, i)
		}
		return b.String()
	}
	compileOK(t, job("  parallel: 256\n"))
	compileFails(t, job("  parallel: 257\n"), "pipeline.yml:3:13: parallel makes at most 256 jobs")
	compileFails(t, job(matrix(257)), "pipeline.yml:4:5: a matrix makes at most 256 jobs")
}
