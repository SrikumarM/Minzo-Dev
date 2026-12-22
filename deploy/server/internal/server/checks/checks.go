// SPDX-License-Identifier: Apache-2.0

// Package checks validates the checks stored on an environment and evaluates the two that need
// only the run, branch_control and required_template (ADR 0018). The API validates with it before
// it stores a list; the scheduler's stage gate evaluates with it. It touches no database.
package checks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/compiler"
)

// The kinds of check (docs/environments-and-approvals.md section 3).
const (
	BranchControlKind    = "branch_control"
	RequiredTemplateKind = "required_template"
	ApprovalKind         = "approval"
	ExclusiveLockKind    = "exclusive_lock"
)

// MaxTimeoutMinutes is the longest approval wait, 30 days, the server job ceiling.
const MaxTimeoutMinutes = 43200

// Check is one check of an environment's list.
type Check struct {
	Kind   string          `json:"kind"`
	Config json.RawMessage `json:"config"`
}

// BranchControl is a branch_control config. Every entry is a full ref.
type BranchControl struct {
	AllowedBranches []string `json:"allowedBranches"`
}

// RequiredTemplate is a required_template config. Repository is a repository resource's name and
// Connection its endpoint; "" is the pipeline's own connection.
type RequiredTemplate struct {
	Repository string   `json:"repository"`
	Connection string   `json:"connection,omitempty"`
	Paths      []string `json:"paths"`
	Refs       []string `json:"refs"`
}

// Approval is an approval config with its defaults filled. ApproverUsers are usernames.
type Approval struct {
	ApproverRoles  []string `json:"approverRoles"`
	ApproverUsers  []string `json:"approverUsers"`
	MinApprovals   int      `json:"minApprovals"`
	AllowRequester bool     `json:"allowRequester"`
	TimeoutMinutes int      `json:"timeoutMinutes"`
	Instructions   string   `json:"instructions"`
}

type exclusiveLock struct{}

// FileKinds are the kinds of check a secure file can have (ADR 0076).
var FileKinds = []string{ApprovalKind, BranchControlKind}

// Validate checks list, an environment's checks in order, and returns it normalized: each config
// as its kind's type writes it, approval defaults filled and branch entries as full refs. known
// reports whether a role id exists. The error names each bad check by its index from 0.
func Validate(list []Check, known func(string) bool) ([]Check, error) {
	var errs []error
	seen := map[string]bool{}
	out := make([]Check, len(list))
	for i, c := range list {
		var v any
		var err error
		switch c.Kind {
		case BranchControlKind:
			v, err = DecodeBranchControl(c.Config)
		case RequiredTemplateKind:
			v, err = DecodeRequiredTemplate(c.Config)
		case ApprovalKind:
			var a Approval
			if a, err = DecodeApproval(c.Config); err == nil {
				for _, r := range a.ApproverRoles {
					if !known(r) {
						err = fmt.Errorf("approverRoles: unknown role %q", r)
						break
					}
				}
			}
			v = a
		case ExclusiveLockKind:
			v, err = exclusiveLock{}, strict(c.Config, &exclusiveLock{})
		default:
			err = errors.New("unknown kind; use branch_control, required_template, approval or exclusive_lock")
		}
		if err == nil && seen[c.Kind] {
			err = errors.New("an environment has at most one check of each kind")
		}
		seen[c.Kind] = true
		if err != nil {
			errs = append(errs, fmt.Errorf("check %d (%s): %w", i, c.Kind, err))
			continue
		}
		out[i].Kind = c.Kind
		out[i].Config, _ = json.Marshal(v)
	}
	return out, errors.Join(errs...)
}

// DecodeBranchControl reads a branch_control config; an entry without refs/ becomes
// refs/heads/<entry>.
func DecodeBranchControl(raw json.RawMessage) (BranchControl, error) {
	var b BranchControl
	if err := strict(raw, &b); err != nil {
		return b, err
	}
	if err := entries("allowedBranches", b.AllowedBranches); err != nil {
		return b, err
	}
	for i, e := range b.AllowedBranches {
		b.AllowedBranches[i] = compiler.FullRef(e)
	}
	return b, nil
}

// DecodeRequiredTemplate reads a required_template config; a ref without refs/ becomes refs/heads/<ref>.
func DecodeRequiredTemplate(raw json.RawMessage) (RequiredTemplate, error) {
	var t RequiredTemplate
	if err := strict(raw, &t); err != nil {
		return t, err
	}
	if t.Repository == "" {
		return t, errors.New("repository is required")
	}
	if err := entries("paths", t.Paths); err != nil {
		return t, err
	}
	if err := entries("refs", t.Refs); err != nil {
		return t, err
	}
	for i, e := range t.Refs {
		t.Refs[i] = compiler.FullRef(e)
	}
	return t, nil
}

// DecodeApproval reads an approval config and fills the defaults: minApprovals 1, allowRequester
// false and timeoutMinutes 1440.
func DecodeApproval(raw json.RawMessage) (Approval, error) {
	a := Approval{MinApprovals: 1, TimeoutMinutes: 1440}
	if err := strict(raw, &a); err != nil {
		return a, err
	}
	switch {
	case len(a.ApproverRoles) == 0 && len(a.ApproverUsers) == 0:
		return a, errors.New("name at least one approver in approverRoles or approverUsers")
	case a.MinApprovals < 1:
		return a, errors.New("minApprovals must be at least 1")
	case a.TimeoutMinutes < 1 || a.TimeoutMinutes > MaxTimeoutMinutes:
		return a, fmt.Errorf("timeoutMinutes must be from 1 to %d", MaxTimeoutMinutes)
	}
	a.ApproverRoles, a.ApproverUsers = nonNil(a.ApproverRoles), nonNil(a.ApproverUsers)
	return a, nil
}

// Branch returns nil when branch, a run's full Build.SourceBranch, passes the branch_control
// config of what, such as "environment 'production'" or "secure file 'key.pem'", and otherwise
// the reason it does not. A config that does not decode fails.
func Branch(what string, config json.RawMessage, branch string) error {
	b, err := DecodeBranchControl(config)
	if err != nil {
		return fmt.Errorf("%s: branch_control: the stored config is invalid: %v", what, err)
	}
	for _, e := range b.AllowedBranches {
		if compiler.Glob(e, branch) {
			return nil
		}
	}
	return fmt.Errorf("%s: branch_control: %s matches none of %s", what, branch, strings.Join(b.AllowedBranches, ", "))
}

// Template returns nil when p passes the required_template config of environment env: p extends
// a template at one of the paths, read from the repository resource named in the config, pinned
// at a ref (as refs/heads/<ref> when written short) that matches one of the refs. A template from
// the pipeline's own repository, or from a repository pinned by commit, never passes. Otherwise it
// returns the reason, naming the closest miss. A config that does not decode fails.
func Template(env string, config json.RawMessage, p *plan.Plan) error {
	t, err := DecodeRequiredTemplate(config)
	if err != nil {
		return fmt.Errorf("environment '%s': required_template: the stored config is invalid: %v", env, err)
	}
	miss := fmt.Sprintf("the pipeline extends none of %s from %s", strings.Join(t.Paths, ", "), t.Repository)
	for _, u := range p.TemplatesUsed {
		i := slices.IndexFunc(p.Resources.Repositories, func(r plan.Repository) bool { return r.Alias == u.Alias })
		if !u.Extends || u.Alias == "self" || i < 0 || repositoryName(p.Resources.Repositories[i]) != t.Repository || !slices.Contains(t.Paths, u.Path) {
			continue
		}
		r := p.Resources.Repositories[i]
		ref := compiler.FullRef(r.Ref)
		switch {
		case !strings.EqualFold(r.Endpoint, t.Connection):
			miss = fmt.Sprintf("%s comes from connection '%s', not '%s'", t.Repository, r.Endpoint, t.Connection)
		case r.Ref == r.SHA:
			miss = fmt.Sprintf("%s is pinned to commit %s, not to a ref", t.Repository, r.SHA)
		case slices.ContainsFunc(t.Refs, func(want string) bool { return compiler.Glob(want, ref) }):
			return nil
		default:
			miss = fmt.Sprintf("%s is pinned to %s, which matches none of %s", t.Repository, ref, strings.Join(t.Refs, ", "))
		}
	}
	return fmt.Errorf("environment '%s': required_template: %s", env, miss)
}

// repositoryName is the name a required_template config names repository r by: library:<name> for
// a template library, so a library never passes for a git repository of the same name (ADR 0027).
func repositoryName(r plan.Repository) string {
	if r.Type == "library" {
		return "library:" + r.Name
	}
	return r.Name
}

// strict decodes the JSON object raw into v and refuses unknown fields.
func strict(raw json.RawMessage, v any) error {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return errors.New("config must be a JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// entries refuses an empty list or an empty entry.
func entries(field string, list []string) error {
	if len(list) == 0 || slices.Contains(list, "") {
		return fmt.Errorf("%s needs at least one entry, and no entry may be empty", field)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
