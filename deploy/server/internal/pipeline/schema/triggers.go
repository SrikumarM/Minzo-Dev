// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

// Triggers are the run-starting rules the server reads from a pipeline file (M6). They are
// not part of the Plan.
type Triggers struct {
	Trigger      *Trigger // nil when the key is absent: every branch push starts a run
	PR           *Trigger // nil when the key is absent
	Schedules    []Schedule
	Repositories []RepositoryTrigger // in file order
	Pipelines    []PipelineTrigger
}

// RepositoryTrigger starts this pipeline when a repository resource changes. Name and Endpoint
// are literals, so the server knows the repository without compiling (KTD11).
type RepositoryTrigger struct {
	Alias    string
	Name     string // the repository path on its host
	Endpoint string // the connection's name; "": the pipeline's own connection
	Trigger  *Trigger
}

// Trigger is a push or pull request trigger. None is `trigger: none`.
type Trigger struct {
	None       bool
	Batch      bool
	AutoCancel bool // pr only; default true
	Drafts     bool // pr only; default true
	Branches   Filter
	Paths      Filter
	Tags       Filter
}

type Filter struct {
	Include []string
	Exclude []string
}

type Schedule struct {
	Cron        string
	DisplayName string
	Branches    Filter
	Batch       bool
	Always      bool
}

// PipelineTrigger starts this pipeline when a run of a pipeline resource completes.
type PipelineTrigger struct {
	Alias, Source, Project string
	Enabled                bool
	Branches               Filter
	Stages                 []string
	Tags                   []string
}

// ReadTriggers reads the trigger rules of a root file as written, before expansion, so the
// server can read them even from a pipeline that fails to compile.
func ReadTriggers(root *ytree.Node, l *diag.List) Triggers {
	b := &builder{l: l, raw: true}
	if root.Kind != ytree.Map {
		return b.trig
	}
	f := map[string]*ytree.Node{}
	for _, k := range []string{"trigger", "pr", "schedules"} {
		if v := root.Get(k); v != nil {
			b.noTemplateExpr(v, k)
			f[k] = v
		}
	}
	b.triggers(f)
	if res := root.Get("resources"); res != nil {
		b.resources(res)
	}
	return b.trig
}

func (b *builder) triggers(f map[string]*ytree.Node) {
	if v := f["trigger"]; v != nil {
		b.trig.Trigger = b.trigger(v, "trigger")
	}
	if v := f["pr"]; v != nil {
		b.trig.PR = b.trigger(v, "pr")
	}
	if v := f["schedules"]; v != nil {
		if v.Kind != ytree.List {
			b.errorf(v.Pos, "schedules must be a list")
			return
		}
		for _, item := range v.Items {
			sf := b.fields(item, "schedule", scheduleKeys, "a schedule")
			if sf["cron"] == nil {
				b.errorf(item.Pos, "a schedule needs 'cron'")
				continue
			}
			s := Schedule{Cron: b.text(sf["cron"], "cron"), DisplayName: b.textOr(sf["displayName"], ""),
				Batch: b.boolean(sf["batch"], false), Always: b.boolean(sf["always"], false)}
			if br := sf["branches"]; br != nil {
				s.Branches = b.filter(br, "branches")
			}
			b.trig.Schedules = append(b.trig.Schedules, s)
		}
	}
}

// trigger reads `none`, a list of branch patterns, or the full mapping form.
func (b *builder) trigger(n *ytree.Node, key string) *Trigger {
	t := &Trigger{AutoCancel: key == "pr", Drafts: key == "pr"}
	switch n.Kind {
	case ytree.Scalar:
		if n.Value != "none" {
			b.errorf(n.Pos, "%s must be none, a list of branches or a mapping, not %s", key, describe(n))
		}
		t.None = true
	case ytree.List:
		t.Branches.Include = b.stringList(n, "branches")
	case ytree.Map:
		keys := triggerKeys
		if key == "pr" {
			keys = prKeys
		}
		f := b.fields(n, key, keys, key)
		t.Batch = b.boolean(f["batch"], false)
		t.AutoCancel = b.boolean(f["autoCancel"], t.AutoCancel)
		t.Drafts = b.boolean(f["drafts"], t.Drafts)
		for _, x := range []struct {
			key string
			dst *Filter
		}{{"branches", &t.Branches}, {"paths", &t.Paths}, {"tags", &t.Tags}} {
			if v := f[x.key]; v != nil {
				*x.dst = b.filter(v, x.key)
			}
		}
	}
	return t
}

func (b *builder) filter(n *ytree.Node, what string) Filter {
	if n.Kind == ytree.List {
		return Filter{Include: b.stringList(n, what)}
	}
	f := b.fields(n, "filter", filterKeys, what)
	var out Filter
	if v := f["include"]; v != nil {
		out.Include = b.stringList(v, what+".include")
	}
	if v := f["exclude"]; v != nil {
		out.Exclude = b.stringList(v, what+".exclude")
	}
	return out
}

func (b *builder) pipelineTrigger(p plan.Pipeline, n *ytree.Node) PipelineTrigger {
	t := PipelineTrigger{Alias: p.Alias, Source: p.Source, Project: p.Project, Enabled: true}
	if n.Kind == ytree.Scalar {
		t.Enabled = b.boolean(n, true)
		return t
	}
	f := b.fields(n, "pipelineTrigger", pipeTrigKeys, "trigger")
	t.Enabled = b.boolean(f["enabled"], true)
	if v := f["branches"]; v != nil {
		t.Branches = b.filter(v, "branches")
	}
	if v := f["stages"]; v != nil {
		t.Stages = b.stringList(v, "stages")
	}
	if v := f["tags"]; v != nil {
		t.Tags = b.stringList(v, "tags")
	}
	return t
}
