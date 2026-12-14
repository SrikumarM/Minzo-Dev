// SPDX-License-Identifier: Apache-2.0

// Package product is the agent's product name, read from its own file name: an agent installed as
// batikair-client names its default config folder, service and service account batikair, and one
// still called minzo-client stays minzo. The install scripts name the file after the server's
// branding (GET /api/org/identity product); the updater replaces the file in place, so the name, and
// everything named after it, is fixed for the life of an install.
package product

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Default is the product name of an agent whose file name carries none.
const Default = "minzo"

// Name is this agent's product name.
var Name = Of(executable())

// Exe is the command name to show in messages: <Name>-client.
func Exe() string { return Name + "-client" }

// <name>-client, optionally followed by -<os>-<arch> as downloaded; name as the server makes it.
var pattern = regexp.MustCompile(`^([a-z](?:[a-z0-9-]{0,18}[a-z0-9])?)-client(?:-|$)`)

// Of is the product name in the file name base, or Default.
func Of(base string) string {
	base = strings.TrimSuffix(strings.ToLower(filepath.Base(base)), ".exe")
	if m := pattern.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	return Default
}

func executable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}
