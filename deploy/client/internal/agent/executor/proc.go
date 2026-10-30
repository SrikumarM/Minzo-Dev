// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"
)

// procWaitDelay is how long a step's output is still read into its log after its main process
// exits, so a background child holding stdout cannot keep the step open.
const procWaitDelay = 2 * time.Second

// jobProcs holds the process tree of every step a job started. A tree outlives its step's main
// process, so a service one step starts can serve later steps; killAll ends them all (KTD11).
type jobProcs struct {
	mu    sync.Mutex
	trees []*procTree
	open  []*stepProc // steps whose output pipes a process may still hold
}

// stepProc is one running step process. Its stdout and stderr are pipes the agent owns, not
// os/exec: os/exec closes them procWaitDelay after the main process exits, and a background
// service writing to them later would die of SIGPIPE.
type stepProc struct {
	cmd            *exec.Cmd
	tree           *procTree
	procs          *jobProcs
	stdout, stderr *lineWriter
	pipes          [2]*os.File   // the read ends of stdout and stderr
	drained        chan struct{} // closed once both pipes reached their end or were closed
	mu             sync.Mutex    // held while a line writer runs
	detached       bool          // wait returned: output is still read, but dropped
	stopOnce       sync.Once
	onExit         func()
}

// procResult is how a step process ended.
type procResult struct {
	exitCode int    // -1 when a signal ended the process
	signal   string // the signal that ended the process, outside Windows
	stopped  bool   // stop or killAll ended the process tree
	err      error  // a failure to wait, other than the exit status
}

// start runs argv in dir with env and sends each line of its stdout and stderr to onLine, from
// two goroutines, until wait returns. Lines are cut at lineLimit() bytes, and onLine's cut says
// so.
func (j *jobProcs) start(argv []string, dir string, env []string, onLine func(line string, cut bool), lineLimit func() int) (*stepProc, error) {
	return j.startWith(argv, dir, env, onLine, lineLimit, procOpts{})
}

// procOpts are start options the script tasks need.
type procOpts struct {
	onStderr func(line string, cut bool) // stderr lines go here instead of to onLine
	cmdLine  string                      // Windows: the exact command line, which Go's argument quoting cannot give cmd.exe
	outLimit func() int                  // stdout lines are cut here instead of at lineLimit
	onExit   func()                      // runs in wait once the main process has exited
}

// startWith is start with the options o.
func (j *jobProcs) startWith(argv []string, dir string, env []string, onLine func(string, bool), lineLimit func() int, o procOpts) (*stepProc, error) {
	if len(argv) == 0 {
		return nil, errors.New("start step process: empty command")
	}
	var pipes, ends [2]*os.File
	for i := range pipes {
		r, w, err := os.Pipe()
		if err != nil {
			closeFiles(pipes[:]...)
			closeFiles(ends[:]...)
			return nil, fmt.Errorf("start step process: %w", err)
		}
		pipes[i], ends[i] = r, w
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = ends[0], ends[1]
	p := &stepProc{
		cmd:     cmd,
		procs:   j,
		stdout:  &lineWriter{emit: onLine, limit: lineLimit},
		stderr:  &lineWriter{emit: onLine, limit: lineLimit},
		pipes:   pipes,
		drained: make(chan struct{}),
		onExit:  o.onExit,
	}
	if o.onStderr != nil {
		p.stderr.emit = o.onStderr
	}
	if o.outLimit != nil {
		p.stdout.limit = o.outLimit
	}
	setProcAttr(cmd)
	if o.cmdLine != "" {
		setCmdLine(cmd, o.cmdLine)
	}
	err := cmd.Start()
	closeFiles(ends[:]...) // the child has its own copies; the pipes end when every holder is gone
	if err != nil {
		closeFiles(pipes[:]...)
		return nil, fmt.Errorf("start step process: %w", err)
	}
	tree, err := attachProcTree(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		closeFiles(pipes[:]...)
		return nil, fmt.Errorf("start step process: %w", err)
	}
	p.tree = tree
	var readers sync.WaitGroup
	readers.Go(func() { p.read(pipes[0], p.stdout) })
	readers.Go(func() { p.read(pipes[1], p.stderr) })
	go func() {
		readers.Wait()
		close(p.drained)
	}()
	j.mu.Lock()
	j.trees = append(j.trees, tree)
	j.open = append(j.open, p)
	j.mu.Unlock()
	return p, nil
}

// read sends pipe r to w until wait returns, then reads it to its end and drops what it reads, so
// a background process can keep writing. The end comes when the last process holding the pipe
// exits, or killAll closes it.
func (p *stepProc) read(r *os.File, w *lineWriter) {
	defer r.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		p.mu.Lock()
		if !p.detached {
			_, _ = w.Write(buf[:n])
		}
		p.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func closeFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

// killAll ends every process tree the job's steps started and returns once they are gone or
// were sent SIGKILL, and their output pipes are closed. Call it at job end and on cancel, stop
// and kill.
func (j *jobProcs) killAll() {
	j.mu.Lock()
	trees, open := j.trees, j.open
	j.trees, j.open = nil, nil
	j.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range trees {
		wg.Go(func() {
			t.kill()
			t.release()
		})
	}
	wg.Wait()
	// A pipe ends once its processes are gone; close one a process outside the tree still holds.
	for _, p := range open {
		wg.Go(func() {
			select {
			case <-p.drained:
			case <-time.After(procWaitDelay):
				closeFiles(p.pipes[:]...)
			}
		})
	}
	wg.Wait()
}

// stop ends the step's process tree without waiting: SIGTERM and SIGKILL 5 s later outside
// Windows, the Job Object terminated on Windows. wait then returns with stopped set.
func (p *stepProc) stop() {
	p.stopOnce.Do(func() { go p.tree.kill() })
}

// wait returns once the main process has exited and its output is read, or procWaitDelay after
// the exit if a background process still holds the pipes. No line reaches onLine after it
// returns. A tree found empty then is dropped, so killAll never signals an id the system may have
// reused. Call it once.
func (p *stepProc) wait() procResult {
	err := p.cmd.Wait()
	if p.onExit != nil {
		p.onExit()
	}
	select {
	case <-p.drained:
	case <-time.After(procWaitDelay):
	}
	p.mu.Lock()
	p.detached = true
	p.stdout.flush()
	p.stderr.flush()
	p.mu.Unlock()
	r := procResult{exitCode: -1, stopped: p.tree.killed.Load()}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		r.err = err
	}
	if ps := p.cmd.ProcessState; ps != nil {
		r.exitCode = ps.ExitCode()
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			r.signal = ws.Signal().String()
		}
	}
	drained, empty := closed(p.drained), p.tree.empty()
	p.procs.mu.Lock()
	if drained {
		p.procs.open = slices.DeleteFunc(p.procs.open, func(o *stepProc) bool { return o == p })
	}
	if empty {
		p.procs.trees = slices.DeleteFunc(p.procs.trees, func(t *procTree) bool { return t == p.tree })
	}
	p.procs.mu.Unlock()
	return r
}
