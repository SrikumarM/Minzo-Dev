// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package textfile

import "io/fs"

// Owner is the user and group id of fi; ok is false where the OS has none.
func Owner(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
