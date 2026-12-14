// SPDX-License-Identifier: Apache-2.0

// Package plan is the compiled form of one run (ADR 0011). The server stores it, the
// scheduler walks it, the agent runs its jobs, and a redeploy rewrites it. It writes out every
// default and resolved name, so none of them re-derives YAML rules.
package plan

import (
	"bytes"
	"encoding/json"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// Version is the planVersion this package writes.
const Version = 1

type Plan struct {
	PlanVersion                  int           `json:"planVersion"`
	Name                         string        `json:"name,omitempty"`
	AppendCommitMessageToRunName bool          `json:"appendCommitMessageToRunName"`
	LockBehavior                 string        `json:"lockBehavior"`
	Parameters                   []Parameter   `json:"parameters"`
	Resources                    Resources     `json:"resources"`
	Variables                    []Variable    `json:"variables"`
	TemplatesUsed                []TemplateUse `json:"templatesUsed"`
	Stages                       []*Stage      `json:"stages"`
}

// Parameter is a runtime parameter with its final value: a string, or for the object and list
// types the JSON form of the value.
type Parameter struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type Resources struct {
	Self         Repository   `json:"self"`
	Repositories []Repository `json:"repositories"`
	Pipelines    []Pipeline   `json:"pipelines"`
	Containers   []Container  `json:"containers,omitempty"`
}

// Container is a resources.containers item, or a job's inline container (ADR 0030), with every
// default written out.
type Container = protocol.Container

// MountReadOnly says which agent folders a container gets read-only.
type MountReadOnly = protocol.MountReadOnly

// Repository is a repository pinned to a commit. Self has only Ref and SHA.
type Repository struct {
	Alias    string `json:"alias,omitempty"`
	Name     string `json:"name,omitempty"`
	Type     string `json:"type,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Ref      string `json:"ref"`
	SHA      string `json:"sha"`
}

// Pipeline is a pipeline resource: another pipeline whose runs this one consumes.
type Pipeline struct {
	Alias   string   `json:"alias"`
	Source  string   `json:"source"`
	Project string   `json:"project,omitempty"`
	Version string   `json:"version,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Tags    []string `json:"tags,omitempty"`
}

// Variable is one entry of a variables block, in declared order: a named value, or a group
// reference whose values load at run time. Runtime marks a $[ ] value for the server to
// evaluate; consumers trust it and never look for $[ themselves.
type Variable struct {
	Name     string  `json:"name,omitempty"`
	Value    *string `json:"value,omitempty"`
	Readonly bool    `json:"readonly,omitempty"`
	Runtime  bool    `json:"runtime,omitempty"`
	Group    string  `json:"group,omitempty"`
}

// Groups returns the variable group names the root, stages and jobs name, each once, in the
// letter case of its first use (KTD4).
func (p *Plan) Groups() []string {
	var out []string
	seen := map[string]bool{}
	add := func(vs []Variable) {
		for _, v := range vs {
			if k := strings.ToLower(v.Group); k != "" && !seen[k] {
				seen[k] = true
				out = append(out, v.Group)
			}
		}
	}
	add(p.Variables)
	for _, s := range p.Stages {
		add(s.Variables)
		for _, j := range s.Jobs {
			add(j.Variables)
		}
	}
	return out
}

// TemplateUse is one template file the run read, for the required_template check.
type TemplateUse struct {
	Alias   string `json:"alias"`
	Path    string `json:"path"`
	SHA     string `json:"sha"`
	Extends bool   `json:"extends"`
}

type Stage struct {
	Name            string     `json:"name"`
	DisplayName     string     `json:"displayName"`
	DependsOn       []string   `json:"dependsOn"`
	Condition       string     `json:"condition"`
	LockBehavior    string     `json:"lockBehavior"`
	Trigger         string     `json:"trigger"`
	IsSkippable     bool       `json:"isSkippable,omitempty"`
	TemplateContext any        `json:"templateContext,omitempty"`
	Variables       []Variable `json:"variables"`
	Jobs            []*Job     `json:"jobs"`
}

// Job kinds.
const (
	KindJob        = "job"
	KindDeployment = "deployment"
)

type Job struct {
	Name                   string       `json:"name"`
	Kind                   string       `json:"kind"`
	DisplayName            string       `json:"displayName"`
	DependsOn              []string     `json:"dependsOn"`
	Condition              string       `json:"condition"`
	ContinueOnError        bool         `json:"continueOnError"`
	TimeoutInMinutes       int          `json:"timeoutInMinutes"`
	CancelTimeoutInMinutes int          `json:"cancelTimeoutInMinutes"`
	Pool                   *Pool        `json:"pool,omitempty"`
	Variables              []Variable   `json:"variables"`
	Workspace              *Workspace   `json:"workspace,omitempty"`
	TemplateContext        any          `json:"templateContext,omitempty"`
	Strategy               *Strategy    `json:"strategy,omitempty"`
	Steps                  []*Step      `json:"steps,omitempty"`
	Environment            *Environment `json:"environment,omitempty"`
	Deployment             *Deployment  `json:"deployment,omitempty"`
	// Container is the job container: a copy of its resources.containers item, or an inline one
	// with no alias. Services map each service name to its resources.containers alias (ADR 0030).
	Container *Container        `json:"container,omitempty"`
	Services  map[string]string `json:"services,omitempty"`
}

// Pool is where a job runs. Server marks pool: server.
type Pool struct {
	Name    string   `json:"name,omitempty"`
	Demands []string `json:"demands,omitempty"`
	Server  bool     `json:"server,omitempty"`
}

type Workspace struct {
	Clean string `json:"clean"`
}

// Strategy runs copies of a job: one per matrix leg, or Parallel identical slots.
type Strategy struct {
	Matrix      []Leg `json:"matrix,omitempty"`
	MaxParallel int   `json:"maxParallel,omitempty"`
	Parallel    int   `json:"parallel,omitempty"`
}

type Leg struct {
	Name      string     `json:"name"`
	Variables []Variable `json:"variables"`
}

type Environment struct {
	Name         string `json:"name"`
	ResourceName string `json:"resourceName,omitempty"`
	ResourceID   int    `json:"resourceId,omitempty"`
	ResourceType string `json:"resourceType,omitempty"`
	Tags         string `json:"tags,omitempty"`
	// OfflineTargets is fail (the default, also when empty) or skip.
	OfflineTargets string `json:"offlineTargets,omitempty"`
}

// Deployment is a deployment job's strategy and its lifecycle hooks, keyed by preDeploy,
// deploy, routeTraffic, postRouteTraffic, onFailure and onSuccess.
type Deployment struct {
	Strategy    string           `json:"strategy"`
	MaxParallel string           `json:"maxParallel,omitempty"`
	Hooks       map[string]*Hook `json:"hooks"`
}

// Hook is one lifecycle hook. AutoDownload is set on deploy: the agent downloads the run's
// artifacts first, unless the hook opted out with download: none.
type Hook struct {
	Steps        []*Step `json:"steps"`
	AutoDownload bool    `json:"autoDownload,omitempty"`
}

// Step kinds. Every shorthand compiles to a task (ADR 0008).
const (
	StepCheckout = "checkout"
	StepTask     = "task"
)

type Step struct {
	Kind                    string            `json:"kind"`
	Name                    string            `json:"name,omitempty"`
	DisplayName             string            `json:"displayName"`
	Condition               string            `json:"condition"`
	ContinueOnError         bool              `json:"continueOnError"`
	Enabled                 bool              `json:"enabled"`
	TimeoutInMinutes        int               `json:"timeoutInMinutes"`
	RetryCountOnTaskFailure int               `json:"retryCountOnTaskFailure"`
	Env                     map[string]string `json:"env,omitempty"`
	// Target is where a task step runs: host or a resources.containers alias; "" is the default,
	// the job container in a container job, else the host (ADR 0030).
	Target string `json:"target,omitempty"`
	// A task step: the catalogue name, its major and pinned version, and its inputs under
	// their manifest names, as strings, with task defaults not filled in.
	Task    string            `json:"task,omitempty"`
	Major   int               `json:"major,omitempty"`
	Version string            `json:"version,omitempty"`
	Inputs  map[string]string `json:"inputs,omitempty"`
	// TaskID is the id of a plugin task (ADR 0029), which with Version names its bundle; "" for a
	// built-in task.
	TaskID string `json:"taskId,omitempty"`
	// A checkout step: the repository alias and the options as written.
	Repository string            `json:"repository,omitempty"`
	Checkout   map[string]string `json:"checkout,omitempty"`
}

// Encode writes p as indented JSON. Lists keep their order and map keys are sorted, so the
// same Plan always gives the same bytes.
func Encode(p *Plan) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
