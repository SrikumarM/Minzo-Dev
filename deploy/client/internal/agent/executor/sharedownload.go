// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/batikair/pipelines/internal/protocol"
)

// ShareArtifactDownload@1 (docs/tasks/ShareArtifactDownload.md, ADR 0028).
func init() {
	taskRunners["ShareArtifactDownload@1"] = runShareArtifactDownload
}

// runShareArtifactDownload copies the files of <filesharePath>/<artifactName> that itemPattern
// keeps to <downloadPath>/<artifactName>, keeping their relative paths. Every match is found
// before the first write. A link is followed only to a place inside the artifact folder.
// shortcut: files are copied one at a time, which parallelizationLimit allows but does not ask
// for; copy in parallel when downloads from slow shares take too long (TD-194)
func runShareArtifactDownload(ctx context.Context, s *stepRun) (string, error) {
	share := s.inputs["filesharePath"]
	if !filepath.IsAbs(share) {
		return "", fmt.Errorf("filesharePath '%s' is not a UNC path or an absolute folder; on Linux, mount the share and give its folder", share)
	}
	name := s.inputs["artifactName"]
	if err := protocol.ArtifactNameError(name); err != nil {
		return "", err
	}
	if n, err := wholeInput(s, "parallelizationLimit", 8); err != nil || n < 1 {
		return "", errors.New("the input parallelizationLimit must be a whole number, 1 or more")
	}
	src := filepath.Join(share, name)
	fi, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("read the artifact folder: %w", err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("the artifact %s is not a folder", src)
	}
	// The walk starts at the real folder, so a share path that is itself a link is walked too.
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	pattern := newItemPattern(s.inputs["itemPattern"])
	var files []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		// Every entry, folders too: a Windows junction is no ModeSymlink, and the walk enters it.
		to, err := filepath.EvalSymlinks(p)
		if err != nil {
			return err
		}
		if r, err := filepath.Rel(root, to); err != nil || !filepath.IsLocal(r) {
			return fmt.Errorf("%s links to %s, outside the artifact folder", filepath.Join(src, rel), to)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			if fi, err := os.Stat(to); err != nil || fi.IsDir() {
				return err // a folder link: its files are copied from where they are
			}
		}
		if pattern.keep(filepath.ToSlash(rel)) {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	dst := filepath.Join(s.underWorkDir(inputOr(s, "downloadPath", "$(System.ArtifactsDirectory)")), name)
	for _, rel := range files {
		from, to := filepath.Join(root, rel), filepath.Join(dst, rel)
		fi, err := os.Stat(from)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(to), 0o755)
		}
		if err == nil {
			err = copyFile(ctx, from, to, fi, false)
		}
		if err != nil {
			return "", fmt.Errorf("copy %s to %s: %w", from, to, err)
		}
	}
	s.log(fmt.Sprintf("Copied %d files from %s to %s", len(files), src, dst))
	return protocol.Succeeded, nil
}
