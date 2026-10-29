// SPDX-License-Identifier: Apache-2.0

// Package sdk embeds the task SDKs that the agent hands to plugin task processes (ADR 0029): the
// Node package @ci/task-sdk in node/ and the PowerShell module TaskSdk in powershell/.
package sdk

import "embed"

// FS holds node/ and powershell/.
//
//go:embed node powershell
var FS embed.FS
