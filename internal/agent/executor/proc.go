// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// procWaitDelay is how long a step's output pipes stay open after its main process exits, so a
// background child holding stdout cannot keep the step open.
const procWaitDelay = 2 * time.Second

// jobProcs holds the process tree of every step a job started. A tree outlives its step's main
// process, so a service one step starts can serve later steps; killAll ends them all (KTD11).
type jobProcs struct {
	mu    sync.Mutex
	trees []*procTree
}

// stepProc is one running step process.
type stepProc struct {
	cmd            *exec.Cmd
	tree           *procTree
	stdout, stderr *lineWriter
	stopOnce       sync.Once
}

// procResult is how a step process ended.
type procResult struct {
	exitCode int    // -1 when a signal ended the process
	signal   string // the signal that ended the process, outside Windows
	stopped  bool   // stop or killAll ended the process tree
	err      error  // a failure to wait, other than the exit status
}

// start runs argv in dir with env and sends each line of its stdout and stderr to onLine, from
// two goroutines. Lines are cut at lineLimit() bytes.
func (j *jobProcs) start(argv []string, dir string, env []string, onLine func(string), lineLimit func() int) (*stepProc, error) {
	return j.startWith(argv, dir, env, onLine, lineLimit, procOpts{})
}

// procOpts are start options the script tasks need.
type procOpts struct {
	onStderr func(string) // stderr lines go here instead of to onLine
	cmdLine  string       // Windows: the exact command line, which Go's argument quoting cannot give cmd.exe
}

// startWith is start with the options o.
func (j *jobProcs) startWith(argv []string, dir string, env []string, onLine func(string), lineLimit func() int, o procOpts) (*stepProc, error) {
	if len(argv) == 0 {
		return nil, errors.New("start step process: empty command")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = procWaitDelay
	p := &stepProc{
		cmd:    cmd,
		stdout: &lineWriter{emit: onLine, limit: lineLimit},
		stderr: &lineWriter{emit: onLine, limit: lineLimit},
	}
	if o.onStderr != nil {
		p.stderr.emit = o.onStderr
	}
	cmd.Stdout, cmd.Stderr = p.stdout, p.stderr
	setProcAttr(cmd)
	if o.cmdLine != "" {
		setCmdLine(cmd, o.cmdLine)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start step process: %w", err)
	}
	tree, err := attachProcTree(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("start step process: %w", err)
	}
	p.tree = tree
	j.mu.Lock()
	j.trees = append(j.trees, tree)
	j.mu.Unlock()
	return p, nil
}

// killAll ends every process tree the job's steps started and returns once they are gone or
// were sent SIGKILL. Call it at job end and on cancel, stop and kill.
func (j *jobProcs) killAll() {
	j.mu.Lock()
	trees := j.trees
	j.trees = nil
	j.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range trees {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t.kill()
			t.release()
		}()
	}
	wg.Wait()
}

// stop ends the step's process tree without waiting: SIGTERM and SIGKILL 5 s later outside
// Windows, the Job Object terminated on Windows. wait then returns with stopped set.
func (p *stepProc) stop() {
	p.stopOnce.Do(func() { go p.tree.kill() })
}

// wait returns once the main process has exited and its output is read, or procWaitDelay after
// the exit if a background process still holds the pipes. Call it once.
func (p *stepProc) wait() procResult {
	err := p.cmd.Wait()
	p.stdout.flush()
	p.stderr.flush()
	r := procResult{exitCode: -1, stopped: p.tree.killed.Load()}
	var exitErr *exec.ExitError
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) && !errors.As(err, &exitErr) {
		r.err = err
	}
	if ps := p.cmd.ProcessState; ps != nil {
		r.exitCode = ps.ExitCode()
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			r.signal = ws.Signal().String()
		}
	}
	return r
}
