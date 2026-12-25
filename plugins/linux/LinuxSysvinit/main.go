// SPDX-License-Identifier: Apache-2.0

// LinuxSysvinit brings a service with a SysV init script to the wanted state and start-at-boot setting.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"minzo.dev/plugins/internal/task"
)

// detachWait is how long a detached script may run before the step goes on without it.
const detachWait = 60 * time.Second

// pipeWait is how long the step waits, after the script ends, for a process it started to let go of its output.
const pipeWait = 10 * time.Second

func main() {
	s := &system{root: "/", isRoot: os.Geteuid() == 0, self: os.Getpid(), look: exec.LookPath, run: command, sleep: time.Sleep}
	task.Main(func(r *task.Run) error { return run(r, s) })
}

// command runs argv with C messages; its output goes to the step log line by line.
func command(argv []string, daemonize bool) (int, error) {
	if daemonize {
		return detached(argv)
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	log := &task.LineLog{}
	c.Stdout, c.Stderr = log, log
	// A daemon the script starts may keep the output open; stop waiting for it a little after the script ends.
	c.WaitDelay = pipeWait
	err := c.Run()
	log.Flush()
	return exitCode(c, err)
}

// detached runs argv in a session of its own, output to a file, and waits at most detachWait for it.
func detached(argv []string) (int, error) {
	f, err := os.CreateTemp(os.Getenv("MZ_TEMP"), "sysvinit-*.log")
	if err != nil {
		return 0, fmt.Errorf("make the script's log file: %w", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	c := exec.Command(argv[0], argv[1:]...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	c.Stdout, c.Stderr = f, f // a file, not a pipe: nothing to wait for once the script ends
	detach(c)
	if err := c.Start(); err != nil {
		return exitCode(c, err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	code := 0
	select {
	case err := <-done:
		code, err = exitCode(c, err)
		if err != nil {
			return code, err
		}
	case <-time.After(detachWait):
		task.Log("%s still runs after %v; it is left running on its own", argv[0], detachWait)
	}
	if b, err := os.ReadFile(f.Name()); err == nil && len(b) > 0 {
		log := &task.LineLog{}
		log.Write(b)
		log.Flush()
	}
	return code, nil
}

func exitCode(c *exec.Cmd, err error) (int, error) {
	var ee *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return c.ProcessState.ExitCode(), nil
	case errors.As(err, &ee):
		return ee.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		return 0, fmt.Errorf("%s is not on PATH", c.Path)
	}
	return 0, fmt.Errorf("run %s: %w", c.Path, err)
}
