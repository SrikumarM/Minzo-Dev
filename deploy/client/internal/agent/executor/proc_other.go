// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"errors"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

// procKillGrace is the time between SIGTERM and SIGKILL to a process group (R35).
const procKillGrace = 5 * time.Second

// procTree is a step's process group; its id is the main process id.
// shortcut: a process that calls setsid or setpgid leaves the group and is not killed, track
// descendants with a cgroup once a step escaping cleanup is seen in practice (TD-55).
type procTree struct {
	pgid   int
	killed atomic.Bool
	gone   atomic.Bool // the group was seen empty; its id may be reused, so never signal it again
}

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcTree(cmd *exec.Cmd) (*procTree, error) {
	return &procTree{pgid: cmd.Process.Pid}, nil
}

// kill sends SIGTERM to the group, then SIGKILL if any member is left after procKillGrace.
func (t *procTree) kill() {
	t.killed.Store(true)
	if !t.signal(syscall.SIGTERM) {
		return
	}
	for deadline := time.Now().Add(procKillGrace); time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		if !t.signal(0) {
			return
		}
	}
	t.signal(syscall.SIGKILL)
}

// signal sends sig to the group and reports whether the group still has members.
func (t *procTree) signal(sig syscall.Signal) bool {
	if t.gone.Load() {
		return false
	}
	if err := syscall.Kill(-t.pgid, sig); errors.Is(err, syscall.ESRCH) {
		t.gone.Store(true)
		return false
	}
	return true
}

// empty reports whether the group has no members left; it then counts as gone.
func (t *procTree) empty() bool { return !t.signal(0) }

func (t *procTree) release() {}
