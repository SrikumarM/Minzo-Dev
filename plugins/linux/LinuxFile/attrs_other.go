// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import (
	"io/fs"
	"os"
	"time"
)

// The task runs on Linux only; these let its tests build on other systems.

func getFlags(string) (uint32, error) { return 0, errUnsupported }
func setFlags(string, uint32) error   { return errUnsupported }
func getLabel(string) (string, error) { return "", errUnsupported }
func setLabel(string, string) error   { return errUnsupported }

func fileTimes(fi fs.FileInfo) (atime, mtime time.Time) { return fi.ModTime(), fi.ModTime() }

func setTimes(path string, atime, mtime time.Time) error { return os.Chtimes(path, atime, mtime) }
