// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/protocol"
)

// Container jobs (ADR 0030, docs/agents.md#container-jobs). The Initialize containers step the
// scheduler puts first creates the job's network, writes the registry logins into the job's docker
// config, pulls the images, starts the services and then the job container and the other step
// targets. The work folder, the tools folder and the task bundles are mounted at their own paths,
// so every folder variable means the same path inside a container and on the host. A step that
// runs in a container starts each process through docker exec, its environment passed through the
// docker CLI's own environment or an env file, never its arguments. Everything a job creates is
// labeled with the agent install's id and the dispatch id: the job's end removes it by those
// labels, and the agent's start and each job's start remove what an earlier job of this install
// left behind.

// containerHealthWait is how long Initialize containers waits for a service to report healthy.
var containerHealthWait = 5 * time.Minute

// defaultContainerPath is the PATH of a container whose image sets none.
const defaultContainerPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// hostTasks run on the host in a container job too: SshKeySetup@1 adds to the agent account's
// ~/.ssh and stops its ssh-agent by process id at the job's end, which only works on the host.
var hostTasks = map[string]bool{"SshKeySetup": true}

// hostTask says task t runs on the host in a container job: a hostTasks task, or a built-in
// Install task, which writes the tool cache that a container mounts read-only by default.
func hostTask(t protocol.StepTask) bool {
	return t.ID == "" && (hostTasks[t.Name] || strings.HasPrefix(t.Name, "Install"))
}

// jobContainers are the network and the containers a job created, which the job's end removes by
// their labels.
type jobContainers struct {
	docker  string   // the docker CLI
	env     []string // its environment: the agent's, with the job's docker config
	network string
	temp    string   // the job's temp folder, where env files go
	labels  []string // mz.agent=<install id> and mz.dispatch=<dispatch id>

	mu      sync.Mutex
	closed  bool // removed: nothing more may be created
	job     *runningContainer
	targets map[string]*runningContainer // by alias
}

// runningContainer is a started job or target container and its image's PATH.
type runningContainer struct {
	c    *jobContainers
	name string
	path string
}

// open says whether the job may still create a container: false once its end removed them.
func (jc *jobContainers) open() bool {
	jc.mu.Lock()
	defer jc.mu.Unlock()
	return !jc.closed
}

// remove removes the job's containers, then its network, found by their labels.
func (jc *jobContainers) remove() error {
	jc.mu.Lock()
	jc.closed = true
	jc.mu.Unlock()
	return jc.removeLabeled(true, jc.labels...)
}

// removeLabeled removes the containers, then the networks, that carry every label of labels. With
// strict false a daemon that cannot be listed is no error: it holds nothing to remove now.
func (jc *jobContainers) removeLabeled(strict bool, labels ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var filters []string
	for _, l := range labels {
		filters = append(filters, "--filter", "label="+l)
	}
	var errs []error
	for _, kind := range [][]string{{"ps", "-aq"}, {"network", "ls", "-q"}} {
		out, err := jc.output(ctx, slices.Concat(kind, filters)...)
		if err != nil {
			if strict {
				errs = append(errs, fmt.Errorf("docker %s: %w", kind[0], err))
			}
			continue
		}
		if ids := strings.Fields(out); len(ids) > 0 {
			rm := []string{"rm", "-f"}
			if kind[0] == "network" {
				rm = []string{"network", "rm"}
			}
			errs = append(errs, jc.quiet(ctx, append(rm, ids...)...))
		}
	}
	return errors.Join(errs...)
}

// quiet runs docker with args and returns its error with its output.
func (jc *jobContainers) quiet(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, jc.docker, args...)
	cmd.Env = jc.env
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("docker %s: %v: %s", args[0], err, strings.TrimSpace(string(b)))
	}
	return nil
}

// output runs docker with args and returns its stdout.
func (jc *jobContainers) output(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, jc.docker, args...)
	cmd.Env = jc.env
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err
}

// runInitContainers is the Initialize containers step: the network, the logins, the pulls, the
// services, then the job container and the other targets. A failure fails the step, and with it
// every later step that runs in a container.
func runInitContainers(ctx context.Context, s *stepRun) (string, error) {
	j := s.j
	docker, err := exec.LookPath("docker")
	if err != nil {
		return "", errors.New("a container job needs the docker CLI on the agent's PATH")
	}
	if j.cfg.InstallID == "" {
		return "", errors.New("the agent has no install id to label its containers with: restart the agent")
	}
	cfg, err := jobDockerConfig(j.temp, agentDockerConfig())
	if err != nil {
		return "", err
	}
	// HOME of the container steps: the agent's uid has no home, nor a name, in the image.
	if err := os.MkdirAll(j.containerHome(), 0o700); err != nil {
		return "", err
	}
	id := strconv.FormatInt(j.msg.DispatchID, 10)
	// The install id tells apart the containers of agents of different servers on one daemon.
	prefix := "mz_" + j.cfg.InstallID[:min(8, len(j.cfg.InstallID))] + "_" + id
	jc := &jobContainers{docker: docker, env: append(os.Environ(), "DOCKER_CONFIG="+cfg), network: prefix, temp: j.temp,
		labels: []string{"mz.agent=" + j.cfg.InstallID, "mz.dispatch=" + id}, targets: map[string]*runningContainer{}}
	j.ctrs = jc
	labels := []string{"--label", jc.labels[0], "--label", jc.labels[1]}
	// run runs docker with args, the flags that pass env, the container's environment, after the
	// subcommand.
	run := func(env []string, args ...string) (bool, error) {
		pass, cliEnv, done, err := jc.passEnv(env)
		if err != nil {
			return false, err
		}
		defer done()
		args = slices.Concat(args[:1], pass, args[1:])
		r, err := runCLI(s, append([]string{docker}, args...), "", append(slices.Clip(jc.env), cliEnv...))
		return err == nil && r == protocol.Succeeded, err
	}

	if ok, err := run(nil, append(append([]string{"network", "create"}, labels...), jc.network)...); !ok {
		return protocol.Failed, err
	}

	services := slices.Sorted(maps.Keys(j.msg.Services))
	targets := slices.Sorted(maps.Keys(j.msg.Targets))
	var all []*protocol.Container
	for _, n := range services {
		all = append(all, j.msg.Services[n])
	}
	if j.msg.Container != nil {
		all = append(all, j.msg.Container)
	}
	for _, a := range targets {
		all = append(all, j.msg.Targets[a])
	}
	pulled := map[string]bool{}
	for _, c := range all {
		if c.Endpoint != "" {
			conn, err := s.connectionNamed("endpoint", "registry", c.Endpoint)
			if err != nil {
				return "", fmt.Errorf("container '%s': %w", cmp.Or(c.Alias, c.Image), err)
			}
			host := registryHost(conn.URL)
			if err := setDockerAuth(cfg, registryKey(host), registryAuth(conn)); err != nil {
				return "", err
			}
			s.log("Logged in to " + host + " in the job's docker config")
		}
		if !pulled[c.Image] {
			pulled[c.Image] = true
			if ok, err := run(nil, "pull", c.Image); !ok {
				return protocol.Failed, err
			}
		}
	}

	for _, n := range services {
		c, name := j.msg.Services[n], prefix+"_"+n
		args, env, err := containerArgs(c, j.vars.get)
		if err != nil {
			return "", fmt.Errorf("service '%s': %w", n, err)
		}
		if !jc.open() {
			return protocol.Failed, nil
		}
		argv := append(append([]string{"run", "-d", "--name", name, "--network", jc.network, "--network-alias", n}, labels...), args...)
		if ok, err := run(env, append(argv, c.Image)...); !ok {
			return protocol.Failed, err
		}
	}
	for _, n := range services {
		if err := jc.healthy(ctx, s, prefix+"_"+n); err != nil {
			return "", fmt.Errorf("service '%s': %w", n, err)
		}
	}

	start := func(c *protocol.Container, name string) (*runningContainer, error) {
		args, env, err := containerArgs(c, j.vars.get)
		if err != nil {
			return nil, err
		}
		tools, tasks := filepath.Join(j.cfg.Work, "_tool"), filepath.Join(j.cfg.Work, "_tasks")
		if err := os.MkdirAll(tasks, 0o750); err != nil { // else docker creates it, owned by root
			return nil, err
		}
		bind := func(dir string, ro bool) []string {
			if ro {
				return []string{"-v", dir + ":" + dir + ":ro"}
			}
			return []string{"-v", dir + ":" + dir}
		}
		mounts := slices.Concat(bind(j.cfg.Work, c.MountReadOnly.Work), bind(tools, c.MountReadOnly.Tools), bind(tasks, c.MountReadOnly.Tasks))
		if c.MapDockerSocket {
			mounts = append(mounts, "-v", "/var/run/docker.sock:/var/run/docker.sock")
		}
		if !jc.open() {
			return nil, errors.New("the job ended")
		}
		argv := slices.Concat([]string{"create", "--name", name, "--network", jc.network}, labels, mounts, args,
			[]string{"--entrypoint", "tail", c.Image, "-f", "/dev/null"})
		if ok, err := run(env, argv...); !ok {
			return nil, cmp.Or(err, errors.New("docker create failed"))
		}
		if ok, err := run(nil, "start", name); !ok {
			return nil, cmp.Or(err, errors.New("docker start failed"))
		}
		path := defaultContainerPath
		if out, err := jc.output(ctx, "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", name); err == nil {
			for _, kv := range strings.Split(out, "\n") {
				if v, ok := strings.CutPrefix(kv, "PATH="); ok {
					path = v
				}
			}
		}
		return &runningContainer{c: jc, name: name, path: path}, nil
	}
	if c := j.msg.Container; c != nil {
		rc, err := start(c, prefix+"_job")
		if err != nil {
			return "", fmt.Errorf("job container: %w", err)
		}
		jc.mu.Lock()
		jc.job = rc
		jc.mu.Unlock()
	}
	for _, a := range targets {
		rc, err := start(j.msg.Targets[a], prefix+"_job."+a)
		if err != nil {
			return "", fmt.Errorf("container '%s': %w", a, err)
		}
		jc.mu.Lock()
		jc.targets[a] = rc
		jc.mu.Unlock()
	}
	return protocol.Succeeded, nil
}

// containerArgs are the docker flags of c's ports, volumes and options, and its env as NAME=value
// for passEnv, the values' $(var) macros expanded with get.
func containerArgs(c *protocol.Container, get func(string) (string, bool)) (args, env []string, err error) {
	for _, k := range slices.Sorted(maps.Keys(c.Env)) {
		env = append(env, k+"="+expr.ExpandMacros(c.Env[k], get))
	}
	for _, p := range c.Ports {
		args = append(args, "-p", p)
	}
	for _, v := range c.Volumes {
		args = append(args, "-v", v)
	}
	opts, err := splitArgs(c.Options)
	return append(args, opts...), env, err
}

// passEnv turns env, the NAME=value environment of a container's process, into docker flags with
// no value in an argument: -e NAME, its value in cliEnv, the docker CLI's environment. A DOCKER_
// name there would change the daemon or the config of the docker CLI itself, so it goes into a
// 0600 --env-file in the job's temp folder instead, which done removes. Its value may not hold a
// line break.
func (jc *jobContainers) passEnv(env []string) (args, cliEnv []string, done func(), err error) {
	done = func() {}
	var file []string
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		switch {
		case !ok || k == "":
		case strings.HasPrefix(k, "DOCKER_"):
			if strings.ContainsAny(kv, "\r\n") {
				return nil, nil, done, fmt.Errorf("the value of %s holds a line break, which docker cannot pass to a container", k)
			}
			file = append(file, kv)
		default:
			args = append(args, "-e", k)
			cliEnv = append(cliEnv, kv)
		}
	}
	if len(file) > 0 {
		f, err := writeTemp(jc.temp, "docker-env-*", []byte(strings.Join(file, "\n")+"\n"))
		if err != nil {
			if f != "" {
				os.Remove(f)
			}
			return nil, nil, done, fmt.Errorf("write the env file: %w", err)
		}
		args = append(args, "--env-file", f)
		done = func() { os.Remove(f) }
	}
	return args, cliEnv, done, nil
}

// containerHome is HOME of the steps that run in a container: <Agent.TempDirectory>/home.
func (j *job) containerHome() string { return filepath.Join(j.temp, "home") }

// healthy waits until container name, a service, is healthy, when its image or options give it a
// health check, for at most containerHealthWait.
func (jc *jobContainers) healthy(ctx context.Context, s *stepRun, name string) error {
	deadline := time.Now().Add(containerHealthWait)
	for logged := false; ; {
		status, err := jc.output(ctx, "inspect", "-f", "{{if .State.Health}}{{.State.Health.Status}}{{end}}", name)
		switch {
		case err != nil:
			return fmt.Errorf("docker inspect: %w", err)
		case status == "" || status == "healthy":
			return nil
		case status == "unhealthy":
			return errors.New("its health check reports unhealthy")
		case time.Now().After(deadline):
			return fmt.Errorf("it was not healthy after %s", containerHealthWait)
		case !logged:
			logged = true
			s.log("Waiting for " + name + " to be healthy")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// container is the running container step s runs in, nil for the host: a checkout, the
// Initialize containers step, a host task, target: host, and every step of a job without a job
// container that names no target. An error names a container that is not running.
func (j *job) container(s *messageStep) (*runningContainer, error) {
	if s.Kind == stepCheckout || s.InitContainers || hostTask(s.Task) || s.Target == "host" ||
		s.Target == "" && j.msg.Container == nil {
		return nil, nil
	}
	job := s.Target == "" || j.msg.Container != nil && s.Target == j.msg.Container.Alias
	what := "the job container"
	if !job {
		what = "the container " + s.Target
	}
	var rc *runningContainer
	if jc := j.ctrs; jc != nil {
		jc.mu.Lock()
		rc = jc.targets[s.Target]
		if job {
			rc = jc.job
		}
		jc.mu.Unlock()
	}
	if rc == nil {
		return nil, errors.New(what + " is not running, because Initialize containers did not finish")
	}
	return rc, nil
}

// execArgv wraps argv to run in the container through docker exec in dir as the agent's user,
// with env passed by passEnv. It returns the docker argv; the CLI's environment, its own with the
// values of the -e flags after it; and done, to call once the docker CLI has exited.
// shortcut: stopping the step ends the docker exec client only, so its process in the container runs until the job's end removes the container, signal it in the container when a step outliving its timeout causes trouble (TD-224)
func (rc *runningContainer) execArgv(argv []string, dir string, env []string) (out, cliEnv []string, done func(), err error) {
	pass, cliEnv, done, err := rc.c.passEnv(env)
	if err != nil {
		return nil, nil, done, err
	}
	out = []string{rc.c.docker, "exec", "-i"}
	if dir != "" {
		out = append(out, "--workdir", dir)
	}
	out = append(out, "--user", strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()))
	return slices.Concat(out, pass, []string{rc.name}, argv), append(slices.Clip(rc.c.env), cliEnv...), done, nil
}

// lookPath finds program name on PATH inside the container, the step's PATH from env.
func (rc *runningContainer) lookPath(ctx context.Context, name string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, rc.c.docker, "exec", "-e", "PATH", rc.name, "sh", "-c", `command -v "$1"`, "_", name)
	cmd.Env = append(slices.Clip(rc.c.env), "PATH="+envValue(env, "PATH"))
	b, _ := cmd.Output()
	if p := strings.TrimSpace(string(b)); strings.HasPrefix(p, "/") {
		return p, nil
	}
	return "", fmt.Errorf("%s is not on the PATH of the container %s", name, rc.name)
}

// start starts argv for the step: in its container through docker exec, or on the host.
func (s *stepRun) start(argv []string, dir string, env []string, onLine func(string, bool), o procOpts) (*stepProc, error) {
	if s.ctr != nil && len(argv) > 0 {
		var err error
		if argv, env, o.onExit, err = s.ctr.execArgv(argv, dir, env); err != nil {
			return nil, err
		}
		dir = ""
	}
	p, err := s.procs.startWith(argv, dir, env, onLine, s.lineLimit, o)
	if err != nil && o.onExit != nil {
		o.onExit()
	}
	return p, err
}

// homeDir is the step's home folder: HOME of its environment in a container, so a file written
// there is seen inside, and the agent account's on the host.
func (s *stepRun) homeDir() (string, error) {
	if s.ctr == nil {
		return os.UserHomeDir()
	}
	if h := envValue(s.env, "HOME"); h != "" {
		return h, nil
	}
	return "", errors.New("the step's environment has no HOME")
}

// bashPath is the bash a script step runs: on the container's PATH, or BashPath on the host.
func (s *stepRun) bashPath() (string, error) {
	if s.ctr != nil {
		return stepLookPath(s, "bash")
	}
	return BashPath()
}

// RemoveStaleContainers removes the containers and networks labeled with this agent install's id,
// which a job left when the agent stopped or their removal failed. It runs at the agent's start
// and at each job's start. Only a Linux agent runs container jobs; without the docker CLI, or
// with its daemon unreachable, there is nothing to remove.
func RemoveStaleContainers(installID string) error {
	docker, err := exec.LookPath("docker")
	if err != nil || installID == "" || runtime.GOOS != "linux" {
		return nil
	}
	jc := &jobContainers{docker: docker, env: os.Environ()}
	return jc.removeLabeled(false, "mz.agent="+installID)
}
