// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"fmt"
	"io/fs"

	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

// ReadFile reads path at commit sha of the repository that alias names in this run, from its
// mirror, fetching the commit first when the mirror lacks it. A missing file is an error that
// wraps fs.ErrNotExist, as ytree.FileSource requires.
func (s *session) ReadFile(repo ytree.Repo, sha, path string) ([]byte, error) {
	r := s.repos[repo.Alias]
	if r == nil {
		return nil, fmt.Errorf("repository '%s' is not pinned", repo.Alias)
	}
	if r.files != nil {
		return libraryFile(r.files, repo.Alias, path)
	}
	if err := r.mirror.EnsureCommit(s.ctx, sha, r.pull); err != nil {
		return nil, err
	}
	return r.mirror.ReadFile(s.ctx, sha, path)
}

// libraryFile reads path from the files of a pinned template library version.
func libraryFile(files map[string]string, alias, path string) ([]byte, error) {
	body, ok := files[path]
	if !ok {
		return nil, fmt.Errorf("%s@%s: %w", path, alias, fs.ErrNotExist)
	}
	return []byte(body), nil
}
