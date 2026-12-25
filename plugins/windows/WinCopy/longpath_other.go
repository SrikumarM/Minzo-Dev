// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// long and short exist so the copy logic builds and tests on every OS; only Windows has \\?\ paths.
func long(p string) string  { return p }
func short(p string) string { return p }
