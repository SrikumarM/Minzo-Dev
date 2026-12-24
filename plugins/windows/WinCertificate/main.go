// SPDX-License-Identifier: Apache-2.0

// WinCertificate imports a certificate into a Windows certificate store, or removes one.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, sys) })
}
