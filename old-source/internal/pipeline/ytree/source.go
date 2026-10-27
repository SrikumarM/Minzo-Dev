// SPDX-License-Identifier: Apache-2.0

package ytree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Repo is a repository resource. Alias "self" is the pipeline's own repository.
type Repo struct {
	Alias    string
	Name     string
	Type     string
	Endpoint string
}

// FileSource reads one file of a repository at a pinned commit. path is relative to the
// repository root, uses '/', and never climbs above the root. A missing file returns an error
// that wraps fs.ErrNotExist.
type FileSource interface {
	ReadFile(repo Repo, sha, path string) ([]byte, error)
}

// DirSource serves each repository alias from a local folder that stands for one commit. A
// read at any other commit fails, so a test proves that every read used the pinned SHA.
type DirSource map[string]DirRepo

// DirRepo is one folder of a DirSource and the commit it stands for.
type DirRepo struct {
	Dir string
	SHA string
}

func (s DirSource) ReadFile(repo Repo, sha, p string) ([]byte, error) {
	r, ok := s[repo.Alias]
	if !ok {
		return nil, fmt.Errorf("repository '%s' is not available", repo.Alias)
	}
	if sha != r.SHA {
		return nil, fmt.Errorf("repository '%s' read at commit %q, but it was pinned to %q", repo.Alias, sha, r.SHA)
	}
	if clean := path.Clean(p); clean != p || strings.HasPrefix(p, "../") || p == ".." || path.IsAbs(p) {
		return nil, fmt.Errorf("path '%s' is not a clean path inside the repository", p)
	}
	data, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(p)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s@%s: %w", p, repo.Alias, fs.ErrNotExist) // no host path in diagnostics
	}
	return data, err
}
