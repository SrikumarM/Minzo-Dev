// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"archive/zip"
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// gitBundleVersion is the MinGit version a `-tags mingit` Windows build embeds (build-agents.sh
// downloads MinGit-<this>-64-bit.zip). It keys the extraction folder, so a self-update to a build
// with a newer MinGit unpacks afresh instead of reusing the old one.
const gitBundleVersion = "2.56.1"

// bundledGitDir unpacks the embedded MinGit (zipData) under work once, keyed by version, and returns
// the folder that holds the git launcher (MinGit's "cmd") to put on PATH. A finished extraction,
// marked by a .complete file, is reused; a half-finished one (no marker, e.g. after a crash) is
// cleared and redone. Empty zipData (a build without -tags mingit) returns ok=false. MinGit is a
// trusted, sha256-pinned artifact fixed at build time; extraction is still confined to an os.Root so
// a crafted entry path cannot escape the folder.
func bundledGitDir(zipData []byte, work, version string, log *slog.Logger) (dir string, ok bool) {
	if len(zipData) == 0 {
		return "", false
	}
	base := filepath.Join(work, "_externals", "mingit-"+version)
	cmdDir := filepath.Join(base, "cmd")
	marker := filepath.Join(base, ".complete")
	if _, err := os.Stat(marker); err == nil {
		return cmdDir, true
	}
	if err := os.RemoveAll(base); err != nil {
		log.Warn("could not clear the bundled git folder", "err", err)
		return "", false
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		log.Warn("could not create the bundled git folder", "err", err)
		return "", false
	}
	if err := extractZip(zipData, base); err != nil {
		log.Warn("could not unpack the bundled git", "err", err)
		return "", false
	}
	if _, err := os.Stat(filepath.Join(cmdDir, "git.exe")); err != nil {
		log.Warn("the bundled git archive has no cmd/git.exe", "err", err)
		return "", false
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		log.Warn("could not mark the bundled git complete", "err", err)
		return "", false
	}
	return cmdDir, true
}

// extractZip writes the zip in data into dir, through an os.Root so no entry can be written outside
// dir (including through a symlink). dir must already exist.
func extractZip(data []byte, dir string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, zf := range zr.File {
		name := filepath.FromSlash(strings.TrimSuffix(zf.Name, "/"))
		if name == "" {
			continue
		}
		if zf.FileInfo().IsDir() {
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
			continue
		}
		if parent := filepath.Dir(name); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		if err := writeZipFile(root, zf, name); err != nil {
			return err
		}
	}
	return nil
}

func writeZipFile(root *os.Root, zf *zip.File, name string) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	// |0o200: keep the file writable so a later re-extract can truncate it.
	f, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, zf.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, rc)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
