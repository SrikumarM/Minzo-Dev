// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package winps

import (
	"context"
	"errors"
)

// The package builds and tests on every OS; only Windows has powershell.exe 5.1.
func init() {
	launch = func(context.Context, string, []string) ([]byte, []byte, int, error) {
		return nil, nil, -1, errors.New("PowerShell tasks run on Windows agents only")
	}
}
