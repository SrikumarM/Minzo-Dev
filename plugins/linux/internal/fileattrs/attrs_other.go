// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package fileattrs

// The tasks run on Linux only; these let their tests build on other systems.

func GetFlags(string) (uint32, error) { return 0, errUnsupported }
func SetFlags(string, uint32) error   { return errUnsupported }
func getLabel(string) (string, error) { return "", errUnsupported }
func setLabel(string, string) error   { return errUnsupported }
