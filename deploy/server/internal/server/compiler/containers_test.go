// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
)

const containerResources = `parameters:
  - name: pgTag
    default: '16'
resources:
  containers:
    - container: sdk
      image: registry.internal/sdk:8.0
      endpoint: internal-registry
      env:
        DOTNET_NOLOGO: 'true'
    - container: db
      image: postgres:${{ parameters.pgTag }}
      env:
        POSTGRES_PASSWORD: $(DbPassword)
      ports: [ '5432:5432' ]
      volumes: [ '/srv/data:/data' ]
      options: --health-cmd "pg_isready" --health-interval 5s
      mapDockerSocket: true
      mountReadOnly:
        work: true
        tools: false
    - container: tools
      image: alpine:3.20
`

func ctrJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestContainerJobCompiles(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": containerResources + `pool: linux-docker-builds
jobs:
  - job: Build
    container: sdk
    services:
      postgres: db
    steps:
      - script: dotnet test
      - script: ./lint.sh
        target: tools
      - script: docker ps
        target: host
`})
	if got := ctrJSON(t, p.Resources.Containers); got != `[{"alias":"sdk","image":"registry.internal/sdk:8.0","endpoint":"internal-registry","env":{"DOTNET_NOLOGO":"true"},"mapDockerSocket":false,"mountReadOnly":{"work":false,"externals":true,"tools":true,"tasks":true}},`+
		`{"alias":"db","image":"postgres:16","env":{"POSTGRES_PASSWORD":"$(DbPassword)"},"ports":["5432:5432"],"volumes":["/srv/data:/data"],"options":"--health-cmd \"pg_isready\" --health-interval 5s","mapDockerSocket":true,"mountReadOnly":{"work":true,"externals":true,"tools":false,"tasks":true}},`+
		`{"alias":"tools","image":"alpine:3.20","mapDockerSocket":false,"mountReadOnly":{"work":false,"externals":true,"tools":true,"tasks":true}}]` {
		t.Fatalf("resources.containers: %s", got)
	}
	j := p.Stages[0].Jobs[0]
	if j.Container == nil || j.Container.Alias != "sdk" || j.Container.Image != "registry.internal/sdk:8.0" {
		t.Fatalf("container %+v", j.Container)
	}
	if ctrJSON(t, j.Services) != `{"postgres":"db"}` {
		t.Fatalf("services %v", j.Services)
	}
	var targets []string
	for _, s := range j.Steps {
		targets = append(targets, s.Target)
	}
	if !slices.Equal(targets, []string{"", "", "tools", "host"}) { // the implicit checkout first
		t.Fatalf("targets %q", targets)
	}
	if !slices.Equal(j.Pool.Demands, []string{"containerJobs"}) {
		t.Fatalf("demands %q", j.Pool.Demands)
	}
}

func TestInlineJobContainers(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": `pool:
  name: linux-docker-builds
  demands: [ docker, containerjobs ]
container: ubuntu:24.04
steps:
  - script: make
`})
	j := p.Stages[0].Jobs[0]
	if ctrJSON(t, j.Container) != `{"image":"ubuntu:24.04","mapDockerSocket":false,"mountReadOnly":{"work":false,"externals":true,"tools":true,"tasks":true}}` {
		t.Fatalf("container %s", ctrJSON(t, j.Container))
	}
	if !slices.Equal(j.Pool.Demands, []string{"docker", "containerjobs"}) { // containerJobs once
		t.Fatalf("demands %q", j.Pool.Demands)
	}

	p, _ = compileOK(t, map[string]string{"self:pipeline.yml": `pool: linux-docker-builds
jobs:
  - job: A
    container:
      image: node:24
      options: --cpus 2
      mountReadOnly:
        tasks: false
    steps:
      - script: npm test
`})
	if got := ctrJSON(t, p.Stages[0].Jobs[0].Container); got != `{"image":"node:24","options":"--cpus 2","mapDockerSocket":false,"mountReadOnly":{"work":false,"externals":true,"tools":true,"tasks":false}}` {
		t.Fatalf("inline mapping %s", got)
	}
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\njobs:\n  - job: A\n    container:\n      container: x\n      image: a\n    steps:\n      - script: a\n"},
		"pipeline.yml:5:7: unknown key 'container' in an inline container")
	compileFails(t, map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\njobs:\n  - job: A\n    container:\n      options: --cpus 2\n    steps:\n      - script: a\n"},
		"pipeline.yml:5:7: an inline container needs 'image'")
}

func TestPlainJobHasNoContainerDemands(t *testing.T) {
	p, _ := compileOK(t, pipeline("  - script: a\n    target: host\n"))
	j := p.Stages[0].Jobs[0]
	if j.Container != nil || len(j.Pool.Demands) != 0 {
		t.Fatalf("container %v demands %q", j.Container, j.Pool.Demands)
	}
}

func TestContainerJobErrors(t *testing.T) {
	res := "resources:\n  containers:\n    - container: tools\n      image: alpine\n"
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: server\njobs:\n  - job: Wait\n    services:\n      cache: tools\n    steps:\n      - task: Wait@1\n        inputs:\n          delayForMinutes: '1'\n"},
		"pipeline.yml:8:5: job 'Wait' runs in pool: server, which has no agent to run containers")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: server\nsteps:\n  - task: Wait@1\n    target: tools\n    inputs:\n      delayForMinutes: '1'\n"},
		"pipeline.yml:8:5: 'target' cannot be used in a pool: server job, which has no agent")
	compileFails(t, pipeline("  - checkout: self\n    target: host\n"), "pipeline.yml:4:5: unknown key 'target' in a 'checkout' step")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: linux-docker-builds\nsteps:\n  - script: a\n    target: tool\n"},
		"pipeline.yml:8:13: target 'tool' must be host or a resources.containers alias")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: linux-docker-builds\nservices:\n  db: postgres\nsteps:\n  - script: a\n"},
		"pipeline.yml:7:7: service 'db' names container 'postgres', which resources.containers does not declare")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: linux-docker-builds\nservices:\n  job: tools\nsteps:\n  - script: a\n"},
		"pipeline.yml:7:3: service name 'job' may use only letters")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "pool: linux-docker-builds\nservices:\n  db:\nsteps:\n  - script: a\n"},
		"pipeline.yml:7:3: service 'db' names no container: give it a resources.containers alias")
	compileFails(t, map[string]string{"self:pipeline.yml": res + "    - container: tools\n      image: b\npool: linux-docker-builds\nsteps:\n  - script: a\n"},
		"pipeline.yml:5:7: container resource 'tools' is declared twice")
	compileFails(t, map[string]string{"self:pipeline.yml": "resources:\n  containers:\n    - container: x\n      image: a\n      endpoint: api\npool: linux-docker-builds\nsteps:\n  - script: a\n"},
		"pipeline.yml:5:17: endpoint: connection 'api' is a generic connection, not registry")
	compileFails(t, map[string]string{"self:pipeline.yml": "resources:\n  containers:\n    - container: x\n      image: a\n      endpoint: nope\npool: linux-docker-builds\nsteps:\n  - script: a\n"},
		"pipeline.yml:5:17: endpoint: connection 'nope' does not exist")
	compileFails(t, map[string]string{"self:pipeline.yml": "resources:\n  containers:\n    - image: a\npool: linux-docker-builds\nsteps:\n  - script: a\n"},
		"pipeline.yml:3:7: a container resource needs 'container', its alias")
}

func TestDeploymentContainers(t *testing.T) {
	p, _ := compileOK(t, map[string]string{"self:pipeline.yml": `resources:
  containers:
    - container: kube
      image: bitnami/kubectl:1.31
jobs:
  - deployment: Roll
    pool: linux-docker-prod
    environment: production
    container: kube
    strategy:
      runOnce:
        deploy:
          steps:
            - script: kubectl version
`})
	j := p.Stages[0].Jobs[0]
	if j.Container == nil || j.Container.Alias != "kube" || !slices.Equal(j.Pool.Demands, []string{"containerJobs"}) {
		t.Fatalf("deployment %+v %+v", j.Container, j.Pool)
	}
	// shortcut: VM targets run no container jobs (TD-223).
	compileFails(t, map[string]string{"self:pipeline.yml": `jobs:
  - deployment: Web
    environment:
      name: production
      resourceType: virtualMachine
    container: alpine
    strategy:
      runOnce:
        deploy:
          steps:
            - script: a
`}, "pipeline.yml:6:5: deployment 'Web' targets VM resources, whose agents do not run container jobs; deploy from a pool instead")
	compileFails(t, map[string]string{"self:pipeline.yml": `jobs:
  - deployment: Web
    environment:
      name: production
      resourceType: pool
    container: alpine
    strategy:
      runOnce:
        deploy:
          steps:
            - script: a
`}, "pipeline.yml:6:5: deployment 'Web' targets pool resources, whose agents do not run container jobs; deploy from the job's pool without resourceType instead")
}

// The Plan writes the container job out with omitempty fields, so a Plan without containers is
// unchanged.
func TestPlanWithoutContainersUnchanged(t *testing.T) {
	p, _ := compileOK(t, pipeline("  - script: a\n"))
	b, err := plan.Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"containers"`, `"container"`, `"services"`, `"target"`} {
		if strings.Contains(string(b), k) {
			t.Fatalf("the Plan has %s:\n%s", k, b)
		}
	}
}

// TestContainerTemplateTriggers: resources.containers built by a template expression compiles,
// because the raw trigger read, before expansion, skips it; the schedules stay readable.
func TestContainerTemplateTriggers(t *testing.T) {
	res := compileFiles(t, map[string]string{"self:pipeline.yml": `parameters:
  - name: images
    type: object
    default: [ alpine, busybox ]
schedules:
  - cron: '0 2 * * *'
    branches: [ main ]
resources:
  containers:
    - ${{ each i in parameters.images }}:
      - container: ${{ i }}
        image: ${{ i }}:1
pool: linux-docker-builds
container: busybox
steps:
  - script: a
`})
	if res.Plan == nil || len(res.Diagnostics) != 0 {
		t.Fatalf("diagnostics %v", res.Diagnostics)
	}
	if len(res.Triggers.Schedules) != 1 || len(res.Plan.Resources.Containers) != 2 || res.Plan.Stages[0].Jobs[0].Container.Image != "busybox:1" {
		t.Fatalf("triggers %+v containers %+v", res.Triggers, res.Plan.Resources.Containers)
	}
}
