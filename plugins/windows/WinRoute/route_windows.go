// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"minzo.dev/plugins/internal/task"
)

// keptKey holds one value per route Windows adds again at every start, named destination,mask,gateway,metric.
// The IP Helper calls (CreateIpForwardEntry2, DeleteIpForwardEntry2) change only the routes in use, which a
// restart drops, so changes go through route.exe -p, which also writes this key. The state is read from the
// key, never from route.exe's output, which Windows translates.
const keptKey = `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\PersistentRoutes`

var errAdmin = errors.New("this change needs an agent running as administrator")

type winRoutes struct{}

func open() routes { return winRoutes{} }

func (winRoutes) List() ([]route, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, keptKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf(`read HKLM\%s: %w`, keptKey, err)
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, fmt.Errorf(`read HKLM\%s: %w`, keptKey, err)
	}
	var out []route
	for _, n := range names {
		if rt, ok := parseKept(n); ok {
			out = append(out, rt)
		}
	}
	return out, nil
}

func (w winRoutes) Add(rt route) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errAdmin
	}
	// route add refuses a route already in use, so a copy that is not kept across restarts goes first.
	routeExe(false, "delete", rt.dest.Addr().String(), "mask", rt.mask(), rt.gateway.String())
	if err := routeExe(true, "-p", "add", rt.dest.Addr().String(), "mask", rt.mask(), rt.gateway.String(), "metric", strconv.Itoa(rt.metric)); err != nil {
		return err
	}
	list, err := w.List()
	if err != nil {
		return err
	}
	if !slices.Contains(list, rt) {
		return errors.New("route.exe ended, yet the route is not among the routes kept across restarts; see its output above")
	}
	return nil
}

func (w winRoutes) Delete(rt route) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errAdmin
	}
	// Its exit code is not trusted: it fails for a route that is kept but not in use. The key is checked instead.
	routeExe(true, "delete", rt.dest.Addr().String(), "mask", rt.mask(), rt.gateway.String())
	list, err := w.List()
	if err != nil || !slices.Contains(list, rt) {
		return err
	}
	// route.exe left the kept copy, so its value goes from the key itself.
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, keptKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf(`open HKLM\%s: %w`, keptKey, err)
	}
	defer k.Close()
	name := fmt.Sprintf("%s,%s,%s,%d", rt.dest.Addr(), rt.mask(), rt.gateway, rt.metric)
	if err := k.DeleteValue(name); err != nil {
		return fmt.Errorf(`remove %s from HKLM\%s: %w`, name, keptKey, err)
	}
	return nil
}

// routeExe runs route.exe from the system folder with argv, no shell; log sends its output to the step log.
func routeExe(log bool, args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("find the system folder: %w", err)
	}
	cmd := exec.Command(filepath.Join(dir, "route.exe"), args...)
	var out task.LineLog
	if log {
		cmd.Stdout, cmd.Stderr = &out, &out
	}
	err = cmd.Run()
	out.Flush()
	if err != nil {
		return fmt.Errorf("route.exe failed: %w", err)
	}
	return nil
}
