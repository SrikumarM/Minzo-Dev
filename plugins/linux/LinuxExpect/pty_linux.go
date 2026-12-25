// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// startPty starts argv in dir as the leader of a new session whose terminal is a new
// pseudo-terminal, and returns the terminal's other end. echo false turns the terminal's echo off.
func startPty(argv []string, dir string, echo bool) (*proc, error) {
	// os.OpenFile puts the master in the runtime poller, so Close stops a Read that waits.
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	var name string
	ctl, err := m.SyscallConn() // not m.Fd(), which would take the master out of the poller
	if err == nil {
		cerr := ctl.Control(func(fd uintptr) {
			// grantpt has nothing to do on devpts, which gives the new terminal to the opener.
			if err = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err != nil {
				return
			}
			var n int
			n, err = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
			name = "/dev/pts/" + strconv.Itoa(n)
		})
		if err == nil {
			err = cerr
		}
	}
	if err != nil {
		m.Close()
		return nil, err
	}
	s, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		return nil, err
	}
	defer s.Close() // the child keeps its own copies
	if !echo {
		t, err := unix.IoctlGetTermios(int(s.Fd()), unix.TCGETS)
		if err == nil {
			t.Lflag &^= unix.ECHO
			err = unix.IoctlSetTermios(int(s.Fd()), unix.TCSETS, t)
		}
		if err != nil {
			m.Close()
			return nil, err
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s, s, s
	// Ctty 0 is the child's stdin, the new terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		m.Close()
		return nil, err
	}
	return &proc{
		term: m,
		wait: cmd.Wait,
		// The child leads its own session and process group, so this stops what it started too.
		kill: func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) },
	}, nil
}
