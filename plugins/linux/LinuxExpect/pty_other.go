// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "errors"

func startPty([]string, string, bool) (*proc, error) {
	return nil, errors.New("LinuxExpect runs only on a Linux agent")
}
