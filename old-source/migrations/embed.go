// SPDX-License-Identifier: Apache-2.0

// Package migrations embeds the server's SQL migrations. Each file is NNNN_name.sql, runs once,
// in number order, and is never edited after it ships (internal/server/store applies them).
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
