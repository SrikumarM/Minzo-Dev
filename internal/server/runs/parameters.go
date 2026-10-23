// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/template"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// Params are the runtime parameters a pipeline's root file declares at the head of a branch.
type Params struct {
	Branch     string  `json:"branch"`
	SHA        string  `json:"sha"`
	Parameters []Param `json:"parameters"`
	// Diagnostics say why the branch or the declarations are refused; Parameters are then empty.
	Diagnostics []diag.Diagnostic `json:"-"`
}

// Param is one declared parameter, with default and values converted as the Plan converts them.
type Param struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Type        string `json:"type"`
	Default     any    `json:"default"` // nil when required
	Values      []any  `json:"values"`
	Required    bool   `json:"required"`
}

// Parameters reads the declarations of req's root file at the head of req.Branch, resolved as
// Prepare resolves it, without compiling (KTD12). A missing branch, an unreadable file or a bad
// declaration comes back as Diagnostics; an error wrapping ErrHost means the fetch failed.
func (c *Creator) Parameters(ctx context.Context, req Request) (*Params, error) {
	req = withBranch(req)
	pl := req.Pipeline
	conn, err := store.ConnectionByID(ctx, c.DB, pl.ConnectionID)
	if err != nil {
		return nil, err
	}
	remote, err := gitprovider.RemoteOf(c.Sealer, conn, pl.Repo)
	if err != nil {
		return nil, err
	}
	mirror := c.Mirrors.Mirror(pl.RepositoryID, remote)
	if err := mirror.Fetch(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrHost, err)
	}
	out := &Params{Branch: req.Branch, Parameters: []Param{}}
	if out.SHA, err = mirror.RevParse(ctx, req.Branch); err != nil {
		out.Diagnostics = c.Failed(req, err).Diagnostics
		return out, nil
	}
	var l diag.List
	at := diag.Pos{File: pl.YAMLPath, Line: 1, Col: 1}
	data, err := mirror.ReadFile(ctx, out.SHA, pl.YAMLPath)
	switch {
	case errors.Is(err, fs.ErrNotExist): // the messages of compiler.Compile
		l.Errorf(at, "pipeline file '%s' not found at commit %s", pl.YAMLPath, out.SHA)
	case err != nil:
		l.Errorf(at, "cannot read pipeline file '%s': %v", pl.YAMLPath, err)
	default:
		if root := ytree.Parse(pl.YAMLPath, data, &ytree.Budget{}, &l); root != nil {
			for _, d := range template.RootParams(root, &l) {
				p := Param{Name: d.Name, DisplayName: d.DisplayName, Type: d.Type, Values: []any{}, Required: d.Default == nil}
				if d.Default != nil {
					p.Default = compiler.Value(d.Default)
				}
				for _, v := range d.Values {
					p.Values = append(p.Values, compiler.Value(v))
				}
				out.Parameters = append(out.Parameters, p)
			}
		}
	}
	if l.HasErrors() {
		out.Parameters, out.Diagnostics = []Param{}, l.Items()
	}
	return out, nil
}
