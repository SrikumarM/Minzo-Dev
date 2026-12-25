// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "minzo.dev/plugins/windows/internal/dism"

func open() (dism.System, error) { return dism.Machine{}, nil }
