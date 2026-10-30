// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/batikair/pipelines/internal/protocol"
)

// jobMessage is the job message of docs/api/agent-protocol.md as the executor reads it.
type jobMessage struct {
	protocol.JobMessage
	// Run holds the optional fields of the run object: Attempt (>1 after a rerun) is absent from an
	// older server.
	Run struct {
		Attempt int `json:"attempt"`
	} `json:"run"`
	Job struct {
		Name string `json:"name"`
		// Pool, Strategy, Environment and Demands are optional and only read for the Initialize job
		// log: an older server leaves them out and nothing is printed for them.
		Pool        string   `json:"pool"`
		DisplayName string   `json:"displayName"`
		Kind        string   `json:"kind"`
		Strategy    string   `json:"strategy"`
		Demands     []string `json:"demands"`
		Environment *struct {
			Name string `json:"name"`
		} `json:"environment"`
		Workspace *struct {
			Clean string `json:"clean"`
		} `json:"workspace"`
	} `json:"job"`
	Variables    map[string]string `json:"variables"`
	ReadOnly     []string          `json:"readOnlyVariables"`
	Secrets      map[string]string `json:"secrets"`
	Repositories []repository      `json:"repositories"`
	// Connections are the registry, package-feed and generic connections the steps name, by name; none for a
	// fork run's job (R25, R27).
	Connections map[string]protocol.Connection `json:"connections"`
	// PipelineResources are the aliases of the run's pipeline resources, whose folders a
	// download must not take for an artifact (R40).
	PipelineResources []string       `json:"pipelineResources"`
	Steps             []*messageStep `json:"steps"`
	// Container, Services and Targets are a container job's job container, its services by name
	// and the other containers its steps target, by alias (ADR 0030, containers.go).
	Container *protocol.Container            `json:"container"`
	Services  map[string]*protocol.Container `json:"services"`
	Targets   map[string]*protocol.Container `json:"targets"`
}

// repository is a repository the job may check out through the git proxy.
type repository struct {
	Alias string `json:"alias"`
	URL   string `json:"url"`
	SHA   string `json:"sha"`
	Ref   string `json:"ref"`
	Name  string `json:"name"`
}

// Step kinds.
const (
	stepCheckout = "checkout"
	stepTask     = "task"
)

// messageStep is one step of a job message.
type messageStep struct {
	Seq                     int    `json:"seq"`
	Kind                    string `json:"kind"`
	Hook                    string `json:"hook"`
	Name                    string `json:"name"`
	DisplayName             string `json:"displayName"`
	Condition               string `json:"condition"`
	ContinueOnError         bool   `json:"continueOnError"`
	TimeoutInMinutes        int    `json:"timeoutInMinutes"`
	RetryCountOnTaskFailure int    `json:"retryCountOnTaskFailure"`
	// Task is the step's task; a plugin task's has its id, bundle sha256 and handlers (plugin.go).
	Task   protocol.StepTask `json:"task"`
	Inputs map[string]string `json:"inputs"`
	Env    map[string]string `json:"env"`
	Alias  string            `json:"alias"`
	// AutoDownload marks the download the scheduler adds to a deploy hook: a run without
	// artifacts makes it succeed (R14).
	AutoDownload bool `json:"autoDownload"`
	// PostCache marks the post-job step the scheduler adds for each PipelineCache@1 step: the seq
	// of that step, whose resolved key and hit it saves under (KTD7).
	PostCache int `json:"postCache"`
	// Target is where the step runs: "" for the job's default, host, or a container alias;
	// InitContainers marks the Initialize containers step the scheduler adds first (ADR 0030).
	Target         string `json:"target"`
	InitContainers bool   `json:"initContainers"`
	// Options holds every field of the step as sent, so checkout reads its options (path, clean,
	// fetchDepth, …), which the server passes as strings.
	Options map[string]any `json:"-"`
}

func (s *messageStep) UnmarshalJSON(b []byte) error {
	type plain messageStep
	if err := json.Unmarshal(b, (*plain)(s)); err != nil {
		return err
	}
	return json.Unmarshal(b, &s.Options)
}

// decodeMessage reads a job message and checks what the executor relies on.
func decodeMessage(raw json.RawMessage) (*jobMessage, error) {
	var m jobMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m.DispatchID == 0 || m.JobToken == "" {
		return nil, errors.New("it has no dispatchId or jobToken")
	}
	for i, s := range m.Steps {
		switch {
		case s == nil || s.Seq != i+1:
			return nil, fmt.Errorf("step %d is missing or out of order", i+1)
		case s.Kind != stepCheckout && s.Kind != stepTask:
			return nil, fmt.Errorf("step %d has kind %q", s.Seq, s.Kind)
		}
	}
	return &m, nil
}
