// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"encoding/json"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
)

func known(id string) bool { return id == "admin" || id == "release_manager" }

func list(items ...string) []Check {
	var out []Check
	for _, it := range items {
		kind, cfg, _ := strings.Cut(it, " ")
		out = append(out, Check{Kind: kind, Config: json.RawMessage(cfg)})
	}
	return out
}

// TestValidate covers R2 and AE16.
func TestValidate(t *testing.T) {
	got, err := Validate(list(
		`branch_control {"allowedBranches": ["main", "refs/heads/release/*"]}`,
		`required_template {"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*", "main"]}`,
		`approval {"approverRoles": ["release_manager"]}`,
		`exclusive_lock {}`), known)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{
		`{"allowedBranches":["refs/heads/main","refs/heads/release/*"]}`,
		`{"repository":"platform/pipeline-templates","paths":["pipelines/dotnet-iis.yml"],"refs":["refs/tags/v*","refs/heads/main"]}`,
		`{"approverRoles":["release_manager"],"approverUsers":[],"minApprovals":1,"allowRequester":false,"timeoutMinutes":1440,"instructions":""}`,
		`{}`,
	} {
		if string(got[i].Config) != want {
			t.Errorf("check %d: config %s, want %s", i, got[i].Config, want)
		}
	}

	for _, c := range []struct {
		name string
		list []Check
		err  string
	}{
		{"two approvals", list(`approval {"approverRoles": ["admin"]}`, `approval {"approverRoles": ["admin"]}`), "check 1 (approval): an environment has at most one"},
		{"unknown kind", list(`business_hours {}`), "check 0 (business_hours): unknown kind"},
		{"unknown field", list(`exclusive_lock {"wait": true}`), `unknown field "wait"`},
		{"timeout", list(`approval {"approverRoles": ["admin"], "timeoutMinutes": 43201}`), "timeoutMinutes must be from 1 to 43200"},
		{"negative minimum", list(`approval {"approverRoles": ["admin"], "minApprovals": -1}`), "minApprovals must be at least 1"},
		{"no approvers", list(`approval {"approverRoles": [], "approverUsers": []}`), "name at least one approver"},
		{"unknown role", list(`approval {"approverRoles": ["owner"]}`), `unknown role "owner"`},
		{"no branches", list(`branch_control {"allowedBranches": []}`), "allowedBranches needs at least one entry"},
		{"not an object", list(`exclusive_lock null`), "config must be a JSON object"},
		{"no repository", list(`required_template {"paths": ["a.yml"], "refs": ["refs/tags/*"]}`), "repository is required"},
	} {
		if _, err := Validate(c.list, known); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: err %v, want %q", c.name, err, c.err)
		}
	}
}

// TestBranch covers R8 and KTD11.
func TestBranch(t *testing.T) {
	cfg := json.RawMessage(`{"allowedBranches": ["refs/heads/main", "refs/heads/release/*", "refs/pull/*/head"]}`)
	for branch, ok := range map[string]bool{
		"refs/heads/main": true, "refs/heads/release/2026.10": true, "refs/pull/7/head": true,
		"refs/tags/main": false, "refs/heads/feature/x": false, "main": false,
	} {
		err := Branch("production", cfg, branch)
		if (err == nil) != ok {
			t.Errorf("%s: err %v, want pass %v", branch, err, ok)
		}
	}
	err := Branch("environment 'production'", cfg, "refs/heads/feature/x")
	if want := "environment 'production': branch_control: refs/heads/feature/x matches none of"; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("reason %v, want %q", err, want)
	}
	if err := Branch("production", json.RawMessage(`{"allowedBranches": "main"}`), "refs/heads/main"); err == nil ||
		!strings.Contains(err.Error(), "stored config is invalid") {
		t.Errorf("a config that does not decode: %v", err)
	}
}

// TestTemplate covers R9 and AE11.
func TestTemplate(t *testing.T) {
	cfg := json.RawMessage(`{"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}`)
	sha := strings.Repeat("2", 40)
	pinned := func(ref string, uses ...plan.TemplateUse) *plan.Plan {
		p := &plan.Plan{TemplatesUsed: uses}
		p.Resources.Repositories = []plan.Repository{{Alias: "templates", Name: "platform/pipeline-templates", Ref: ref, SHA: sha}}
		return p
	}
	extended := plan.TemplateUse{Alias: "templates", Path: "pipelines/dotnet-iis.yml", SHA: sha, Extends: true}
	included := extended
	included.Extends = false
	own := plan.TemplateUse{Alias: "self", Path: "pipelines/dotnet-iis.yml", Extends: true}
	for _, c := range []struct {
		name string
		p    *plan.Plan
		err  string // "": passes
	}{
		{"tag", pinned("refs/tags/v3.2.0", extended), ""},
		{"branch", pinned("refs/heads/main", extended), "pinned to refs/heads/main, which matches none of refs/tags/v*"},
		{"short name", pinned("v3.2.0", extended), "pinned to refs/heads/v3.2.0"},
		{"commit", pinned(sha, extended), "pinned to commit"},
		{"included", pinned("refs/tags/v3.2.0", included), "extends none of pipelines/dotnet-iis.yml"},
		{"own repository", pinned("refs/tags/v3.2.0", own), "extends none of"},
		{"no template", pinned("refs/tags/v3.2.0"), "extends none of"},
		{"another connection", func() *plan.Plan {
			p := pinned("refs/tags/v3.2.0", extended)
			p.Resources.Repositories[0].Endpoint = "other-host"
			return p
		}(), "comes from connection 'other-host', not ''"},
	} {
		err := Template("production", cfg, c.p)
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: err %v, want %q", c.name, err, c.err)
		}
	}
	if err := Template("production", json.RawMessage(`not json`), pinned("refs/tags/v3.2.0", extended)); err == nil {
		t.Error("a config that does not decode passed")
	}
}
