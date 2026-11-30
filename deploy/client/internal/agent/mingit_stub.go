// SPDX-License-Identifier: Apache-2.0

//go:build !windows || !mingit

package agent

import "log/slog"

// EnsureBundledGit is a no-op here: a Linux or macOS agent uses the system git, and a Windows build
// without -tags mingit embeds no MinGit. The Windows release build (build-agents.sh, -tags mingit)
// uses mingit_windows.go instead, which unpacks the bundled MinGit when the host has no git.
func EnsureBundledGit(work string, log *slog.Logger) {}
