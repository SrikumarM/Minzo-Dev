// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// Context is what the trigger that starts a run supplies.
type Context struct {
	// File is the pipeline file's path in its repository, such as "pipeline.yml".
	File string
	// Commit is the SHA of the pipeline's own repository that the run builds, and Ref the ref
	// it came from, such as refs/heads/main.
	Commit, Ref string
	// Variables are the predefined variables that docs/variables.md marks available at
	// compile time, such as Build.SourceBranch and Build.Reason.
	Variables map[string]string
	// Parameters are the runtime parameter values of the run request, as strings.
	Parameters map[string]string
}

// Resolver answers what only the server knows.
type Resolver interface {
	// Pin resolves a repository resource's ref (a branch, tag or commit) to a commit SHA.
	Pin(repo ytree.Repo, ref string) (string, error)
	// PoolExists reports whether an agent pool of that name exists.
	PoolExists(name string) bool
	// EnvironmentExists reports whether the pipeline's project has an environment of that name.
	EnvironmentExists(name string) bool
	// CheckConnection says why a step input of type connection:<kind> may not name connection
	// name: it is missing from the pipeline's project, of another kind, or forbidden in steps
	// (R12). nil: it may.
	CheckConnection(name, kind string) error
}

// PluginResolver is a Resolver that also reads the imported plugin tasks (ADR 0029). A Resolver
// without it resolves built-in tasks only.
type PluginResolver interface {
	// PluginTask returns the highest imported major.x.y of the plugin task called name, in any
	// case; nil, nil when none is imported.
	PluginTask(name string, major int) (*tasks.Task, error)
}
