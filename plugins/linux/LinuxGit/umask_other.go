// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

// setUmask does nothing where there is no umask; the task runs on Linux only.
func setUmask(int) {}
