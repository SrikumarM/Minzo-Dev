// SPDX-License-Identifier: Apache-2.0

// Package docs embeds the pages the server's Guide shows: every task page, the task catalogue
// that lists them, and the four authoring references (plan R55). They are copies of the same
// pages under the repository's docs/, kept here because the image is built from deploy/server
// alone. A changed page reaches the Guide when it is copied here and the server is rebuilt (R57).
// shortcut: the pages are copied by hand, add a check that compares them with docs/ when they drift (TD-143)
package docs

import "embed"

// FS holds the Guide pages, at their paths under docs/.
//
//go:embed tasks/*.md yaml-reference.md templates.md expressions.md variables.md logging-commands.md
var FS embed.FS
