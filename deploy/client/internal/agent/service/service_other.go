// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !windows && !darwin

package service

import (
	"errors"
	"log/slog"

	"minzo.dev/minzo/internal/agent/product"
)

var errUnsupported = errors.New("services are supported on Linux, Windows and macOS; run `" + product.Exe() + " run` under your own supervisor")

// Install is not supported on this system.
func Install(exe, work, config, name, user string) error { return errUnsupported }

// Uninstall is not supported on this system.
func Uninstall(config, name string) error { return errUnsupported }

// Status, Start, Stop and Restart are not supported on this system.
func Status(name string) error  { return errUnsupported }
func Start(name string) error   { return errUnsupported }
func Stop(name string) error    { return errUnsupported }
func Restart(name string) error { return errUnsupported }

// IsService is always false on this system.
func IsService() bool { return false }

// RunService is not used on this system.
func RunService(string, func(<-chan Signal, *slog.Logger) int) int { return 1 }
