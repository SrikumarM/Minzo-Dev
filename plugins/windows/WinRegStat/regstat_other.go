// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

type winReader struct{}

func (winReader) ReadKey(string, string) (*key, error) {
	return nil, errors.New("WinRegStat runs only on a Windows agent")
}
