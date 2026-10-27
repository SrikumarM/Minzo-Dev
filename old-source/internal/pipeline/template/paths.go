// SPDX-License-Identifier: Apache-2.0

package template

import (
	"fmt"
	"path"
	"strings"
)

// file is a pipeline or template file whose text is being expanded.
type file struct {
	repo  string // repository alias; "self" is the root pipeline's repository
	path  string // clean path inside the repository
	label string // how diagnostics name the file
}

// label names a file the way diagnostics show it: the path, plus @alias outside self.
func label(repo, p string) string {
	if repo == "self" {
		return p
	}
	return p + "@" + repo
}

// resolve finds the file a template reference names (docs/yaml-reference.md, "Paths and
// repositories"). A relative path is relative to the including file and stays in its
// repository; a leading '/' starts at that repository's root; @alias starts at the root of
// that repository, and @self at the root pipeline's.
func resolve(ref string, from *file) (*file, error) {
	p, repo := ref, from.repo
	if i := strings.LastIndexByte(ref, '@'); i >= 0 {
		p, repo = ref[:i], ref[i+1:]
		if repo == "" {
			return nil, fmt.Errorf("template reference '%s' has an empty repository alias", ref)
		}
		p = "/" + strings.TrimPrefix(p, "/")
	}
	if strings.TrimSpace(p) == "" || p == "/" {
		return nil, fmt.Errorf("template reference '%s' has no path", ref)
	}
	if !strings.HasPrefix(p, "/") && repo == from.repo {
		p = path.Join(path.Dir(from.path), p)
	}
	clean := path.Clean(strings.TrimPrefix(p, "/"))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, fmt.Errorf("template path '%s' climbs above the root of its repository", ref)
	}
	return &file{repo: repo, path: clean, label: label(repo, clean)}, nil
}
