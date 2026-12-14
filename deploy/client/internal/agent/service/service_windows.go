// SPDX-License-Identifier: Apache-2.0

//go:build windows

package service

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

// Install creates or updates the SCM service for the binary at exe, named name and with its Event
// Log source (both empty for the default install; name set for a self-contained install, ADR 0066,
// which also bakes --config-dir into the launch command). user is ignored: the Windows service
// stays LocalSystem. The folders were protected by configure.
func Install(exe, work, config, name, user string) error {
	svcName := name
	if svcName == "" {
		svcName = Name
	}
	args := Windows.Args
	if name != "" && name != Name {
		// A Windows service carries no environment, so thread the config folder on the command line.
		args = []string{"run", "--config-dir", config}
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	w := Windows
	cfg := mgr.Config{DisplayName: Brand + " agent", Description: "Runs pipeline jobs for the " + Brand + " server.", StartType: mgr.StartAutomatic,
		DelayedAutoStart: w.DelayedAutoStart, ServiceStartName: w.Account}
	s, err := m.OpenService(svcName)
	if err == nil {
		cur, err := s.Config()
		if err != nil {
			s.Close()
			return err
		}
		if !agentBinary(cur.BinaryPathName) {
			s.Close()
			return foreign(svcName)
		}
		cfg.ServiceType, cfg.ErrorControl = cur.ServiceType, cur.ErrorControl
		cfg.BinaryPathName = binaryPath(exe, args)
		err = s.UpdateConfig(cfg)
		if err != nil {
			s.Close()
			return err
		}
	} else if s, err = m.CreateService(svcName, exe, cfg, args...); err != nil {
		return err
	}
	defer s.Close()
	actions := make([]mgr.RecoveryAction, w.Restarts)
	for i := range actions {
		actions[i] = mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: w.RestartDelay}
	}
	if err := s.SetRecoveryActions(actions, uint32(w.ResetPeriod.Seconds())); err != nil {
		return err
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(false); err != nil {
		return err
	}
	if err := eventlog.InstallAsEventCreate(svcName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil &&
		!strings.Contains(err.Error(), "registry key already exists") {
		return err
	}
	return nil
}

// agentBinary reports whether a service's BinaryPathName runs an agent (a *-client.exe), so a
// product name such as spooler never takes over or deletes a Windows service.
func agentBinary(path string) bool { return strings.Contains(strings.ToLower(path), "-client.exe") }

func foreign(name string) error {
	return fmt.Errorf("the service %s exists and does not run the agent; it will not replace or remove another service", name)
}

// binaryPath is the service's BinaryPathName: the exe and each argument escaped, so a space in the
// config folder passed to --config-dir does not split into two arguments.
func binaryPath(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, windows.EscapeArg(exe))
	for _, a := range args {
		parts = append(parts, windows.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

// Uninstall stops and deletes the service named name (empty for the default). A missing service is
// not an error.
func Uninstall(config, name string) error {
	svcName := name
	if svcName == "" {
		svcName = Name
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		return nil
	}
	defer s.Close()
	if cur, err := s.Config(); err != nil {
		return err
	} else if !agentBinary(cur.BinaryPathName) {
		return foreign(svcName)
	}
	s.Control(svc.Stop) //nolint:errcheck // it may not be running
	if err := s.Delete(); err != nil {
		return err
	}
	eventlog.Remove(svcName) //nolint:errcheck // the source may be missing
	return nil
}

// withService opens the installed service named name (empty for the default) and runs fn on it.
func withService(name string, fn func(*mgr.Service) error) error {
	svcName := name
	if svcName == "" {
		svcName = Name
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		return fmt.Errorf("open service %s: %w", svcName, err)
	}
	defer s.Close()
	return fn(s)
}

func stateText(st svc.State) string {
	switch st {
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "start pending"
	case svc.StopPending:
		return "stop pending"
	case svc.Running:
		return "running"
	case svc.ContinuePending:
		return "continue pending"
	case svc.PausePending:
		return "pause pending"
	case svc.Paused:
		return "paused"
	default:
		return "unknown"
	}
}

// Status prints the service's state, Start and Stop drive it, and Restart stops it, waits for it to
// stop, then starts it. Each needs Administrator.
func Status(name string) error {
	return withService(name, func(s *mgr.Service) error {
		q, err := s.Query()
		if err != nil {
			return err
		}
		svcName := name
		if svcName == "" {
			svcName = Name
		}
		fmt.Fprintf(os.Stderr, "%s: %s\n", svcName, stateText(q.State))
		return nil
	})
}

func Start(name string) error {
	return withService(name, func(s *mgr.Service) error { return s.Start() })
}

func Stop(name string) error {
	return withService(name, func(s *mgr.Service) error {
		_, err := s.Control(svc.Stop)
		return err
	})
}

func Restart(name string) error {
	return withService(name, func(s *mgr.Service) error {
		s.Control(svc.Stop) //nolint:errcheck // it may already be stopped; start it anyway
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if q, err := s.Query(); err == nil && q.State == svc.Stopped {
				break
			}
			time.Sleep(time.Second)
		}
		return s.Start()
	})
}

// IsService reports whether the service manager started this process.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// RunService runs fn under the service manager, logging to the Event Log, and returns fn's exit
// code. A Stop request is SignalStop on fn's channel and Shutdown is SignalKill (KTD18).
func RunService(name string, fn func(<-chan Signal, *slog.Logger) int) int {
	if name == "" {
		name = Name
	}
	el, err := eventlog.Open(name)
	if err != nil {
		return 1
	}
	defer el.Close()
	h := &handler{fn: fn, log: slog.New(newEventHandler(el))}
	if err := svc.Run(name, h); err != nil {
		el.Error(1, "service: "+err.Error())
		return 1
	}
	return h.code
}

type handler struct {
	fn   func(<-chan Signal, *slog.Logger) int
	log  *slog.Logger
	code int
}

// stopCheckpoint is how often a stopping service tells the manager it is still working, and
// stopWaitHint how long the manager waits for the next word before it gives up on it.
const (
	stopCheckpoint = 10 * time.Second
	stopWaitHint   = 30 * time.Second
)

func (h *handler) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.StartPending}
	signals := make(chan Signal, 2)
	done := make(chan int, 1)
	go func() { done <- h.fn(signals, h.log) }()
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	s <- status
	var tick <-chan time.Time
	send := func(sig Signal) {
		select {
		case signals <- sig:
		default:
		}
	}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- status
			case svc.Stop, svc.Shutdown:
				if c.Cmd == svc.Stop {
					send(SignalStop)
				} else {
					send(SignalKill)
				}
				// The job winds down for up to the stop budget; keep the manager waiting for it.
				if status.State != svc.StopPending {
					status = svc.Status{State: svc.StopPending, Accepts: svc.AcceptShutdown, WaitHint: uint32(stopWaitHint.Milliseconds())}
					t := time.NewTicker(stopCheckpoint)
					defer t.Stop()
					tick = t.C
				}
				status.CheckPoint++
				s <- status
			}
		case <-tick:
			status.CheckPoint++
			s <- status
		case h.code = <-done:
			// A service-specific exit code is a non-crash failure, so exit 3 does not restart.
			// Exit 4 follows a self-update swap (ADR 0034): leaving without reporting STOPPED counts
			// as a crash, so the recovery actions start the new binary.
			if h.code == 4 {
				os.Exit(4)
			}
			return true, uint32(h.code)
		}
	}
}
