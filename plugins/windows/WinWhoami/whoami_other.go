// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

type winReader struct{}

func (winReader) Token() (token, error) {
	return token{}, errors.New("WinWhoami runs only on a Windows agent")
}
