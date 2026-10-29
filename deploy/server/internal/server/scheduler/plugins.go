// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/plugins"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// pluginTasks reads the plugin tasks the task steps of p pin, by id@version (ADR 0029); nil when it
// pins none, which costs no query.
func pluginTasks(ctx context.Context, db store.DB, p *plan.Plan) (map[string]*tasks.Task, error) {
	if p == nil {
		return nil, nil
	}
	var out map[string]*tasks.Task
	each := func(steps []*plan.Step) error {
		for _, s := range steps {
			key := s.TaskID + "@" + s.Version
			if s.TaskID == "" || out[key] != nil {
				continue
			}
			row, err := store.PluginTaskByVersion(ctx, db, s.TaskID, s.Version)
			if errors.Is(err, store.ErrNotFound) {
				continue // checkConnections fails the job that runs it
			}
			if err != nil {
				return err
			}
			t, err := plugins.Task(row)
			if err != nil {
				continue // a stored manifest that no longer decodes fails the job, as a missing task does
			}
			if out == nil {
				out = map[string]*tasks.Task{}
			}
			out[key] = t
		}
		return nil
	}
	for _, st := range p.Stages {
		for _, j := range st.Jobs {
			if err := each(j.Steps); err != nil {
				return nil, err
			}
			if d := j.Deployment; d != nil {
				for _, h := range slices.Sorted(maps.Keys(d.Hooks)) {
					if err := each(d.Hooks[h].Steps); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	return out, nil
}

// task resolves task step s: a plugin task from the run's loaded plugin tasks, else the catalogue.
func (rc *runCtx) task(s *plan.Step) (*tasks.Task, error) {
	if s.TaskID == "" {
		return rc.o.Tasks.Resolve(fmt.Sprintf("%s@%d", s.Task, s.Major))
	}
	if t := rc.plugins[s.TaskID+"@"+s.Version]; t != nil {
		return t, nil
	}
	return nil, fmt.Errorf("plugin task %s %s is no longer imported", s.Task, s.Version)
}

// pluginStep fills message step m of plugin task step s with what the agent needs (ADR 0029): the
// task's id, bundle sha256, handlers, minimumAgentVersion and the types of its connection and
// secureFile inputs, and the inputs with the task's defaults applied, since the agent does not
// read task.yaml. A task no longer imported is left as it is; checkConnections failed its job.
func (rc *runCtx) pluginStep(m map[string]any, s *plan.Step) {
	t := rc.plugins[s.TaskID+"@"+s.Version]
	if t == nil {
		return
	}
	var names []string // in the order the agent tries them
	for _, h := range tasks.Handlers {
		if _, ok := t.Plugin.Execution[h]; ok {
			names = append(names, h)
		}
	}
	task := protocol.StepTask{Name: s.Task, Version: s.Version, Handler: strings.Join(names, ","), ID: t.Plugin.ID,
		SHA256: t.Plugin.SHA256, Execution: t.Plugin.Execution, MinimumAgentVersion: t.Plugin.MinAgent}
	inputs := maps.Clone(s.Inputs)
	if inputs == nil {
		inputs = map[string]string{}
	}
	for _, in := range t.Inputs {
		if inputs[in.Name] == "" && in.Default != "" {
			inputs[in.Name] = in.Default
		}
		// The compiler matches a pickList value without case; the task gets the option as declared.
		if in.Type == "pickList" {
			if i := slices.IndexFunc(in.Options, func(o string) bool { return strings.EqualFold(o, inputs[in.Name]) }); i >= 0 {
				inputs[in.Name] = in.Options[i]
			}
		}
		if in.Type == "secureFile" || strings.HasPrefix(in.Type, "connection:") {
			if task.InputTypes == nil {
				task.InputTypes = map[string]string{}
			}
			task.InputTypes[in.Name] = in.Type
		}
	}
	m["task"], m["inputs"] = task, inputs
}
