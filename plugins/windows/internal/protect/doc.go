// SPDX-License-Identifier: Apache-2.0

// Package protect finds the volumes WinInitializeDisk, WinPartition and WinFormat must never change: those
// that hold Windows, the agent, the task and the job's folders.
package protect
