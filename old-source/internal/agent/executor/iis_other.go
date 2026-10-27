// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"context"
	"errors"
)

// The IIS tasks need IIS, so they fail on other agents (KTD12).

func runIISSiteDeploy(context.Context, *stepRun) (string, error) {
	return "", errors.New("task 'IISSiteDeploy' runs only on Windows agents")
}

func runIISSiteManage(context.Context, *stepRun) (string, error) {
	return "", errors.New("task 'IISSiteManage' runs only on Windows agents")
}
