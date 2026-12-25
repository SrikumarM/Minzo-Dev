// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "errors"

var errNotLinux = errors.New("only on Linux")

func inodeFlags(string) (uint32, error) { return 0, errNotLinux }

func xattr(string, string, bool) (string, error) { return "", errNotLinux }
