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

// Install creates or updates the SCM service for the binary at exe, with its recovery actions
// and its Event Log source. The folders were protected by configure.
func Install(exe, work, config string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	w := Windows
	cfg := mgr.Config{DisplayName: w.DisplayName, Description: w.Description, StartType: mgr.StartAutomatic,
		DelayedAutoStart: w.DelayedAutoStart, ServiceStartName: w.Account}
	s, err := m.OpenService(Name)
	if err == nil {
		cur, err := s.Config()
		if err != nil {
			s.Close()
			return err
		}
		cfg.ServiceType, cfg.ErrorControl = cur.ServiceType, cur.ErrorControl
		cfg.BinaryPathName = windows.EscapeArg(exe) + " " + strings.Join(w.Args, " ")
		err = s.UpdateConfig(cfg)
		if err != nil {
			s.Close()
			return err
		}
	} else if s, err = m.CreateService(Name, exe, cfg, w.Args...); err != nil {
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
	if err := eventlog.InstallAsEventCreate(w.EventSource, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil &&
		!strings.Contains(err.Error(), "registry key already exists") {
		return err
	}
	return nil
}

// Uninstall stops and deletes the service. A missing service is not an error.
func Uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		return nil
	}
	defer s.Close()
	s.Control(svc.Stop) //nolint:errcheck // it may not be running
	if err := s.Delete(); err != nil {
		return err
	}
	eventlog.Remove(Windows.EventSource) //nolint:errcheck // the source may be missing
	return nil
}

// IsService reports whether the service manager started this process.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// RunService runs fn under the service manager, logging to the Event Log, and returns fn's exit
// code. A Stop request is SignalStop on fn's channel and Shutdown is SignalKill (KTD18).
func RunService(fn func(<-chan Signal, *slog.Logger) int) int {
	el, err := eventlog.Open(Windows.EventSource)
	if err != nil {
		return 1
	}
	defer el.Close()
	h := &handler{fn: fn, log: slog.New(newEventHandler(el))}
	if err := svc.Run(Name, h); err != nil {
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
