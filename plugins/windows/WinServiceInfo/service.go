// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// entry is one service as the service manager lists it.
type entry struct{ Name, DisplayName string }

// raw is one service as Windows gives it, with Windows' own codes; convert names them.
type raw struct {
	Name, DisplayName, Description, Path, Username, LoadOrderGroup  string
	Dependencies, DependencyOf, RequiredPrivileges                  []string
	ServiceType, StartType, ErrorControl, SidType, LaunchProtection uint32
	DelayedAutoStart                                                bool
	State, ControlsAccepted, Win32ExitCode, ServiceExitCode         uint32
	CheckPoint, WaitHint, ProcessID, Flags                          uint32
	PreShutdownTimeoutMs, FailureResetPeriodSec                     uint32
	FailureActions                                                  []rawAction
	FailureCommand, FailureRebootMsg                                string
	FailureNonCrash                                                 bool
	Triggers                                                        []rawTrigger
}

type rawAction struct{ Type, DelayMs uint32 }

type rawTrigger struct {
	Type, Action uint32
	SubTypeGUID  string
}

// system is the machine's service manager. Read fails with errNoService when the service went away.
type system interface {
	List() ([]entry, error)
	Read(name string) (raw, error)
}

var errNoService = errors.New("no such service")

// info is one service in the result.
type info struct {
	Name                            string    `json:"name"`
	DisplayName                     string    `json:"displayName"`
	Description                     string    `json:"description"`
	Path                            string    `json:"path"`
	Username                        string    `json:"username"`
	State                           string    `json:"state"`
	StartMode                       string    `json:"startMode"`
	ServiceType                     string    `json:"serviceType"`
	DesktopInteract                 bool      `json:"desktopInteract"`
	ErrorControl                    string    `json:"errorControl"`
	SidInfo                         string    `json:"sidInfo"`
	LaunchProtection                string    `json:"launchProtection"`
	LoadOrderGroup                  string    `json:"loadOrderGroup"`
	Dependencies                    []string  `json:"dependencies"`
	DependencyOf                    []string  `json:"dependencyOf"`
	RequiredPrivileges              []string  `json:"requiredPrivileges"`
	ControlsAccepted                []string  `json:"controlsAccepted"`
	ServiceFlags                    []string  `json:"serviceFlags"`
	ProcessID                       uint32    `json:"processId"`
	Win32ExitCode                   uint32    `json:"win32ExitCode"`
	ServiceExitCode                 uint32    `json:"serviceExitCode"`
	CheckPoint                      uint32    `json:"checkPoint"`
	WaitHintMs                      uint32    `json:"waitHintMs"`
	PreShutdownTimeoutMs            uint32    `json:"preShutdownTimeoutMs"`
	FailureActions                  []action  `json:"failureActions"`
	FailureResetPeriodSec           uint32    `json:"failureResetPeriodSec"`
	FailureCommand                  string    `json:"failureCommand"`
	FailureRebootMsg                string    `json:"failureRebootMsg"`
	FailureActionsOnNonCrashFailure bool      `json:"failureActionsOnNonCrashFailure"`
	Triggers                        []trigger `json:"triggers"`
}

type action struct {
	Type    string `json:"type"`
	DelayMs uint32 `json:"delayMs"`
}

type trigger struct {
	Type        string `json:"type"`
	Action      string `json:"action"`
	SubTypeGUID string `json:"subTypeGuid"`
}

// Windows' codes (winsvc.h). The names are the ones WinService takes, where it has the setting.
var (
	states = map[uint32]string{1: "stopped", 2: "start_pending", 3: "stop_pending", 4: "started", 5: "continue_pending",
		6: "pause_pending", 7: "paused"}
	startModes = map[uint32]string{0: "boot", 1: "system", 2: "auto", 3: "manual", 4: "disabled"}
	types      = map[uint32]string{0x10: "win32_own_process", 0x20: "win32_share_process", 0x50: "user_own_service",
		0x60: "user_share_service", 0x1: "kernel_driver", 0x2: "file_system_driver", 0x4: "adapter", 0x8: "recognizer_driver"}
	errorControls = map[uint32]string{0: "ignore", 1: "normal", 2: "severe", 3: "critical"}
	sidTypes      = map[uint32]string{0: "none", 1: "unrestricted", 3: "restricted"}
	protections   = map[uint32]string{0: "none", 1: "windows", 2: "windows_light", 3: "antimalware_light"}
	actionTypes   = map[uint32]string{0: "none", 1: "restart", 2: "reboot", 3: "run_command"}
	triggerTypes  = map[uint32]string{1: "device_interface_arrival", 2: "ip_address_availability", 3: "domain_join",
		4: "firewall_port_event", 5: "group_policy", 6: "network_endpoint", 7: "custom_system_state_change", 20: "custom", 21: "aggregate"}
	triggerActions = map[uint32]string{1: "start_service", 2: "stop_service"}
	controls       = []string{"stop", "pause_continue", "shutdown", "param_change", "netbind_change", "hardware_profile_change",
		"power_event", "session_change", "pre_shutdown", "time_change", "trigger_event", "user_logoff"}
)

// interactive and userInstance are flags on the service type, not types of their own.
const (
	interactive  = 0x100
	userInstance = 0x80
)

// name returns the name of code in m, or the code in hex when Windows has a newer one.
func name(m map[uint32]string, code uint32) string {
	if n, ok := m[code]; ok {
		return n
	}
	return fmt.Sprintf("0x%x", code)
}

func convert(r raw) info {
	start := name(startModes, r.StartType)
	if start == "auto" && r.DelayedAutoStart {
		start = "delayed"
	}
	in := info{Name: r.Name, DisplayName: r.DisplayName, Description: r.Description, Path: r.Path, Username: r.Username,
		State: name(states, r.State), StartMode: start, ServiceType: name(types, r.ServiceType&^(interactive|userInstance)),
		DesktopInteract: r.ServiceType&interactive != 0, ErrorControl: name(errorControls, r.ErrorControl),
		SidInfo: name(sidTypes, r.SidType), LaunchProtection: name(protections, r.LaunchProtection), LoadOrderGroup: r.LoadOrderGroup,
		Dependencies: nonNil(r.Dependencies), DependencyOf: nonNil(r.DependencyOf), RequiredPrivileges: nonNil(r.RequiredPrivileges),
		ControlsAccepted: []string{}, ServiceFlags: []string{}, ProcessID: r.ProcessID, Win32ExitCode: r.Win32ExitCode,
		ServiceExitCode: r.ServiceExitCode, CheckPoint: r.CheckPoint, WaitHintMs: r.WaitHint, PreShutdownTimeoutMs: r.PreShutdownTimeoutMs,
		FailureActions: []action{}, FailureResetPeriodSec: r.FailureResetPeriodSec, FailureCommand: r.FailureCommand,
		FailureRebootMsg: r.FailureRebootMsg, FailureActionsOnNonCrashFailure: r.FailureNonCrash, Triggers: []trigger{}}
	for i, c := range controls {
		if r.ControlsAccepted&(1<<i) != 0 {
			in.ControlsAccepted = append(in.ControlsAccepted, c)
		}
	}
	if r.Flags&1 != 0 {
		in.ServiceFlags = append(in.ServiceFlags, "runs_in_system_process")
	}
	for _, a := range r.FailureActions {
		in.FailureActions = append(in.FailureActions, action{name(actionTypes, a.Type), a.DelayMs})
	}
	for _, t := range r.Triggers {
		in.Triggers = append(in.Triggers, trigger{name(triggerTypes, t.Type), name(triggerActions, t.Action), t.SubTypeGUID})
	}
	return in
}

// nonNil keeps an empty list as [] in the JSON, so a later step can read it without a null check.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// wildcard is pattern as a regular expression: * any text, ? one character, the rest literal, without case.
func wildcard(pattern string) *regexp.Regexp {
	return regexp.MustCompile("(?is)^" + strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(strings.ToValidUTF8(pattern, "\uFFFD"))) + "$")
}

func readInputs() (string, error) {
	n := task.Input("name")
	if err := check.Line("name", n); err != nil {
		return "", err
	}
	if len(n) > 256 {
		return "", fmt.Errorf("the input name is %d characters long; a service name has at most 256", len(n))
	}
	return n, nil
}

// match picks the services the name input means: all, the wildcard's matches on the key name, or the one
// service whose key name or display name it is.
func match(pattern string, all []entry) []entry {
	if pattern == "" {
		return all
	}
	var out []entry
	if strings.ContainsAny(pattern, "*?") {
		re := wildcard(pattern)
		for _, e := range all {
			if re.MatchString(e.Name) {
				out = append(out, e)
			}
		}
		return out
	}
	for _, e := range all {
		if strings.EqualFold(e.Name, pattern) || strings.EqualFold(e.DisplayName, pattern) {
			out = append(out, e)
		}
	}
	return out
}

func run(s system) error {
	pattern, err := readInputs()
	if err != nil {
		return err
	}
	all, err := s.List()
	if err != nil {
		return err
	}
	services := []info{}
	for _, e := range match(pattern, all) {
		r, err := s.Read(e.Name)
		switch {
		case errors.Is(err, errNoService):
			continue // deleted since it was listed
		case err != nil:
			task.Warning(fmt.Sprintf("The service %s is left out: %v", e.Name, err))
			continue
		}
		services = append(services, convert(r))
	}
	slices.SortFunc(services, func(a, b info) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	task.Log("Found %d services", len(services))
	exists := strconv.FormatBool(len(services) > 0)
	return infoout.Write("WinServiceInfo", map[string]any{"exists": len(services) > 0, "services": services},
		map[string]string{"exists": exists, "count": strconv.Itoa(len(services))})
}
