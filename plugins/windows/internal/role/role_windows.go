// SPDX-License-Identifier: Apache-2.0

//go:build windows

package role

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// Needs fails with "this task needs <role>" when the service name, which the role installs, is not installed.
func Needs(name, role string) error {
	return Check(name, fmt.Sprintf("this task needs %s: the %s service is not installed on this machine. Run the step on an agent on such a server", role, name))
}

// Check fails with the error missing when the service name is not installed. Opening it with no rights to
// spare is enough: access denied means it exists.
func Check(name, missing string) error {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(m)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	h, err := windows.OpenService(m, n, windows.SERVICE_QUERY_STATUS)
	switch {
	case err == nil:
		windows.CloseServiceHandle(h)
		return nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return errors.New(missing)
	}
	return fmt.Errorf("open the service %s: %w", name, err)
}
