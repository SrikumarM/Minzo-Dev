// SPDX-License-Identifier: Apache-2.0

//go:build windows && mingit

package agent

import (
	_ "embed"
	"log/slog"
	"os"
	"os/exec"
)

// mingitZip is the MinGit zip build-agents.sh downloads before a `-tags mingit` Windows build. A
// build without the tag uses mingit_stub.go instead, so nothing is embedded and the file is not read.
//
//go:embed mingit.zip
var mingitZip []byte

// EnsureBundledGit puts the embedded MinGit on PATH when the Windows host has no git, so the agent
// needs no separate Git for Windows install (the checkout failure "exec: \"git\": executable file
// not found in %PATH%"). A git already on PATH wins, so a managed install is untouched. Only MinGit's
// "cmd" folder is prepended, not usr\bin or mingw64\bin, so MinGit's own bash does not become the
// agent's bash capability. Call it before Capabilities so the git capability and checkout both find it.
func EnsureBundledGit(work string, log *slog.Logger) {
	if _, err := exec.LookPath("git"); err == nil {
		return
	}
	cmdDir, ok := bundledGitDir(mingitZip, work, gitBundleVersion, log)
	if !ok {
		return
	}
	os.Setenv("PATH", cmdDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	log.Info("using the agent's bundled git", "version", gitBundleVersion, "dir", cmdDir)
}
