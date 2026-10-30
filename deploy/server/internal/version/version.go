// SPDX-License-Identifier: Apache-2.0

// Package version holds the build version of both binaries.
package version

// Version is stamped at link time:
// -ldflags "-X github.com/batikair/pipelines/internal/version.Version=1.2.3".
var Version = "1.0.0"
