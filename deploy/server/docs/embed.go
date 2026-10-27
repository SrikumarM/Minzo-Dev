// SPDX-License-Identifier: Apache-2.0

// Package docs embeds the pages the server's Guide shows. This build carries none: the folder
// holds only a placeholder, so the Guide is empty and the web UI says "No pages in this build".
// Add task pages as tasks/*.md and the reference pages to the embed line to fill it.
package docs

import "embed"

// FS holds the Guide pages, at their paths under docs/.
//
//go:embed .gitkeep
var FS embed.FS
