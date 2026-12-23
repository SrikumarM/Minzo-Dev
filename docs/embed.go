// SPDX-License-Identifier: Apache-2.0

// Package docs embeds the pages the server's Guide shows: every task page, the task catalogue
// that lists them, and the documentation pages of the Guide's page tree (internal/server/guide,
// sections). Each is a byte-identical copy of the same file under the repository's docs/. Nothing
// under migration/ is embedded, so the Guide carries no text the brand lint refuses. A new or
// changed page reaches the Guide with the next server build (R57). charts/ holds the SVG files
// scripts/charts.sh draws from the pages' Mermaid charts; only it has no copy under docs/.
package docs

import "embed"

// FS holds the Guide pages, at their paths under docs/, and the drawn charts.
//
//go:embed *.md tasks/*.md api/*.md runbooks/*.md charts/*.svg
var FS embed.FS
