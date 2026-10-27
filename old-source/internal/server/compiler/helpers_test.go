// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

const (
	fixedCommit    = "1111111111111111111111111111111111111111"
	templatesSHA   = "2222222222222222222222222222222222222222"
	fixedRef       = "refs/heads/main"
	examplesFolder = "../../../examples"
)

// fakeResolver pins every repository to a commit named after its alias and knows a fixed
// set of pools, environments and connections.
type fakeResolver struct {
	pins  map[string]string
	pools []string
	envs  []string
	conns map[string]string // connection name to kind
	asked []string
}

func (r *fakeResolver) Pin(repo ytree.Repo, ref string) (string, error) {
	r.asked = append(r.asked, repo.Alias+"@"+ref)
	if sha, ok := r.pins[repo.Alias]; ok {
		return sha, nil
	}
	return "", errors.New("unknown repository")
}

func (r *fakeResolver) PoolExists(name string) bool {
	for _, p := range r.pools {
		if p == name {
			return true
		}
	}
	return false
}

func (r *fakeResolver) EnvironmentExists(name string) bool { return slices.Contains(r.envs, name) }

func (r *fakeResolver) CheckConnection(name, kind string) error {
	switch k, ok := r.conns[name]; {
	case !ok:
		return fmt.Errorf("connection '%s' does not exist", name)
	case k != kind:
		return fmt.Errorf("connection '%s' is a %s connection, not %s", name, k, kind)
	}
	return nil
}

func newResolver() *fakeResolver {
	return &fakeResolver{
		pins:  map[string]string{"templates": templatesSHA, "tpl": templatesSHA},
		pools: []string{"linux-docker-builds", "linux-docker-prod", "windows-builds"},
		envs:  []string{"staging", "production"},
		conns: map[string]string{"api": "generic", "registry": "registry", "internal-registry": "registry"},
	}
}

// fixedContext is the trigger context every expected Plan is compiled with.
func fixedContext(file string) Context {
	return Context{File: file, Commit: fixedCommit, Ref: fixedRef, Variables: map[string]string{
		"Build.Reason":           "IndividualCI",
		"Build.SourceBranch":     fixedRef,
		"Build.SourceBranchName": "main",
		"Build.SourceVersion":    fixedCommit,
		"Build.IsRedeploy":       "False",
	}}
}

var (
	compilerOnce sync.Once
	compilerInst *Compiler
	compilerErr  error
)

func newCompiler(t *testing.T) *Compiler {
	t.Helper()
	compilerOnce.Do(func() { compilerInst, compilerErr = New() })
	if compilerErr != nil {
		t.Fatal(compilerErr)
	}
	return compilerInst
}

// compileFiles compiles files keyed "alias:path" with "self:pipeline.yml" as the root.
func compileFiles(t *testing.T, files map[string]string, opts ...func(*Context, *fakeResolver)) Result {
	t.Helper()
	src := ytree.DirSource{}
	r := newResolver()
	for key, text := range files {
		alias, p, _ := strings.Cut(key, ":")
		if _, ok := src[alias]; !ok {
			sha := fixedCommit
			if alias != "self" {
				sha = templatesSHA
			}
			src[alias] = ytree.DirRepo{Dir: t.TempDir(), SHA: sha}
		}
		full := filepath.Join(src[alias].Dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := fixedContext("pipeline.yml")
	for _, o := range opts {
		o(&ctx, r)
	}
	return newCompiler(t).Compile(ctx, src, r)
}

// compileOK compiles and fails the test on any error. Warnings are returned.
func compileOK(t *testing.T, files map[string]string, opts ...func(*Context, *fakeResolver)) (*plan.Plan, []diag.Diagnostic) {
	t.Helper()
	res := compileFiles(t, files, opts...)
	if res.Plan == nil {
		t.Fatalf("compile failed: %v", res.Diagnostics)
	}
	return res.Plan, res.Diagnostics
}

// compileFails compiles and checks that one diagnostic starts with want, which is
// "file:line:col: message".
func compileFails(t *testing.T, files map[string]string, want string, opts ...func(*Context, *fakeResolver)) {
	t.Helper()
	res := compileFiles(t, files, opts...)
	if res.Plan != nil {
		t.Fatalf("compile succeeded, want %q", want)
	}
	for _, d := range res.Diagnostics {
		if strings.HasPrefix(d.String(), want) {
			return
		}
	}
	t.Fatalf("diagnostics %v\nwant one starting %q", res.Diagnostics, want)
}

// pipeline wraps steps in a minimal steps-shape pipeline on a known pool.
func pipeline(steps string) map[string]string {
	return map[string]string{"self:pipeline.yml": "pool: linux-docker-builds\nsteps:\n" + steps}
}
