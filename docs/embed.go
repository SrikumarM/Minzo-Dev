// SPDX-License-Identifier: Apache-2.0

// Package docs embeds the pages the server's Guide shows: every task page, the task catalogue
// that lists them, and the four authoring references (plan R55). Nothing under migration/ is
// embedded, so the Guide carries no text the brand lint refuses. A new or changed page reaches
// the Guide with the next server build (R57).
package docs

import "embed"

// FS holds the Guide pages, at their paths under docs/.
//
//go:embed tasks/*.md yaml-reference.md expressions.md variables.md logging-commands.md
var FS embed.FS
