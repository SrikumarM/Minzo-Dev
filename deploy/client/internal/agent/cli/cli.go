// SPDX-License-Identifier: Apache-2.0

// Package cli is the minzo-client command line: configure, run, service (install, uninstall, status,
// start, stop, restart), and version (docs/agents.md).
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/agent/product"
	"minzo.dev/minzo/internal/agent/service"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/version"
)

// Exit codes (KTD13).
const (
	exitOK      = 0
	exitFailed  = 1
	exitUsage   = 2
	exitRefused = 3
	exitUpdate  = 4
)

// usage names the command as installed: minzo-client, or <product>-client for a branded install.
var usage = strings.NewReplacer("minzo-client", product.Exe()).Replace(`usage:
  minzo-client configure --url URL --token TOKEN --pool POOL [--name NAME] [--work DIR]
                      [--tags a,b] [--environment ENV] [--capability key=value ...]
                      [--env NAME ... | --no-env] [--insecure-dev]
  minzo-client run
  minzo-client service install | uninstall | status | start | stop | restart | name
  minzo-client version
`)

// Run runs the command in args and returns the exit code.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "version" && len(rest) == 0:
		// "minzo-client <version>" on every install: the updater of every agent, older ones included,
		// checks a downloaded binary by this exact line.
		fmt.Fprintf(stdout, "minzo-client %s\n", version.Version)
		return exitOK
	case cmd == "configure":
		return configure(rest, stdout, stderr, getenv)
	case cmd == "run":
		dir, ok := runDir(rest, getenv)
		if !ok {
			break
		}
		name := serviceName(dir, getenv)
		if service.IsService() {
			return service.RunService(name, func(sig <-chan service.Signal, log *slog.Logger) int { return runAgent(dir, sig, log) })
		}
		osig := make(chan os.Signal, 2)
		signal.Notify(osig, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(osig)
		sig := make(chan service.Signal, 2)
		go func() {
			for range osig {
				sig <- service.SignalStop
			}
		}()
		return runAgent(dir, sig, slog.New(slog.NewTextHandler(stderr, nil)))
	case cmd == "service" && len(rest) == 1 && isServiceAction(rest[0]):
		return serviceCmd(rest[0], stdout, stderr, getenv)
	}
	fmt.Fprint(stderr, usage)
	return exitUsage
}

// runAgent runs the agent, reading its config from dir, until a stop signal ends it or its secret
// is refused.
func runAgent(dir string, sig <-chan service.Signal, log *slog.Logger) int {
	if err := agent.ApplyEnv(dir); err != nil {
		log.Error("cannot apply saved environment", "err", err)
		return exitFailed
	}
	if err := agent.ApplyDotEnv(dir, log); err != nil {
		log.Error("cannot read .env", "err", err)
		return exitFailed
	}
	c, cr, err := agent.Load(dir)
	if err != nil {
		log.Error("cannot start", "err", err)
		return exitFailed
	}
	if err := agent.CleanWork(c.Work); err != nil {
		log.Warn("the work folder's _temp and _spool could not be emptied", "err", err)
	}
	// On a Windows release build (-tags mingit) with no git on PATH, put the bundled MinGit there, so
	// checkout and the git capability work without a separate Git for Windows install. A no-op on
	// Linux and macOS, and when a git is already on PATH. Before Capabilities, so git is detected.
	agent.EnsureBundledGit(c.Work, log)
	if exe, err := os.Executable(); err == nil {
		// The binary a self-update replaced (ADR 0034); the new one started, so it is not needed.
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			_ = os.Remove(exe + ".old")
		}
	}
	installID, err := agent.InstallIDOf(c)
	if err != nil {
		log.Warn("the install id could not be kept in the work folder, so container jobs cannot run", "err", err)
		installID = ""
	}
	if err := executor.RemoveStaleContainers(installID); err != nil {
		log.Warn("the containers and networks a container job left could not be removed", "err", err)
	}
	client := agent.NewClient(c.URL, cr.Secret)
	if len(cr.PrivateKey) == 0 {
		public, private, keyErr := agent.NewKey()
		if keyErr != nil {
			log.Error("cannot create agent key", "err", keyErr)
			return exitFailed
		}
		if keyErr = client.UpgradeKey(context.Background(), public); keyErr != nil {
			log.Error("cannot upgrade the legacy agent credential", "err", keyErr)
			return exitFailed
		}
		if keyErr = agent.SaveKey(dir, c, private); keyErr != nil {
			log.Error("the server accepted the agent key but it could not be saved", "err", keyErr)
			return exitFailed
		}
		cr.Secret, cr.PrivateKey = "", private
		client = agent.NewClient(c.URL, "")
	}
	client.UseKey(c.AgentID, cr.PrivateKey)
	cr.SealKey = agent.EnsureSealKey(context.Background(), dir, cr.SealKey, client, log)
	if cr.SealKey != nil {
		client.UseSealKey(cr.SealKey)
	}
	caps := agent.Capabilities(c.Name, c.Tags, c.Capabilities)
	cfg := executor.Config{Client: client, Work: c.Work, Secret: cr.Secret, Agent: agentVariables(c), Capabilities: len(caps),
		InstallID: installID, CanRestart: service.CanRestart}
	l := &agent.Loop{Client: client, Log: log.With("agent", c.Name),
		Caps: caps, Heartbeat: seconds(c.HeartbeatSeconds, 10),
		PollWait: seconds(c.PollWaitSeconds, 30),
		Version:  version.Version,
		Restart:  service.RestartMachine, Marker: filepath.Join(dir, "restart.json"),
		SealKey: cr.SealKey, AgentID: c.AgentID,
		Update: func(ctx context.Context, u protocol.AgentUpdate) error {
			return agent.StageUpdate(ctx, client, u)
		},
		Runner: func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
			return executor.Run(ctx, cfg, ctl, raw)
		}}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-sig:
				if s == service.SignalKill {
					l.Kill()
				} else {
					l.Stop()
				}
			case <-done:
				return
			}
		}
	}()
	log.Info("starting", "version", version.Version, "server", c.URL, "pool", c.Pool, "agentId", c.AgentID)
	if err := l.Run(context.Background()); errors.Is(err, agent.ErrRefused) {
		log.Error(err.Error())
		return exitRefused
	} else if errors.Is(err, agent.ErrUpdateReady) {
		log.Info("update staged; exiting for the service manager to restart", "version", version.Version)
		return exitUpdate
	}
	log.Info("stopped")
	return exitOK
}

// agentVariables returns the Agent.* variables the agent gives every job (docs/variables.md).
func agentVariables(c agent.Config) map[string]string {
	host, _ := os.Hostname()
	home := ""
	if exe, err := os.Executable(); err == nil {
		home = filepath.Dir(exe)
	}
	return map[string]string{"Agent.Id": strconv.FormatInt(c.AgentID, 10), "Agent.Name": c.Name,
		"Agent.MachineName": host, "Agent.OS": agent.OSName(), "Agent.OSArchitecture": agent.Arch(),
		"Agent.Version": version.Version, "Agent.HomeDirectory": home}
}

func seconds(n, def int) time.Duration {
	if n <= 0 {
		n = def
	}
	return time.Duration(n) * time.Second
}

// isServiceAction reports whether s is a `service` subcommand.
func isServiceAction(s string) bool {
	switch s {
	case "install", "uninstall", "status", "start", "stop", "restart", "name":
		return true
	}
	return false
}

func serviceCmd(action string, stdout, stderr io.Writer, getenv func(string) string) int {
	dir := agent.ConfigDir(getenv)
	if d, err := filepath.Abs(dir); err == nil { // the service does not start in this folder
		dir = d
	}
	name := serviceName(dir, getenv)
	// name prints the service name, so the install scripts never build it themselves.
	if action == "name" {
		fmt.Fprintln(stdout, name)
		return exitOK
	}
	// Day-2 control of an already-installed unit: status, start, stop, restart. The service manager
	// does the work, so these never read agent.json beyond the name and need no running config.
	switch action {
	case "status", "start", "stop", "restart":
		var err error
		var done string
		switch action {
		case "status":
			err = service.Status(name)
		case "start":
			err, done = service.Start(name), "service started"
		case "stop":
			err, done = service.Stop(name), "service stopped"
		case "restart":
			err, done = service.Restart(name), "service restarted"
		}
		if err != nil {
			fmt.Fprintln(stderr, product.Exe()+": service "+action+":", err)
			return exitFailed
		}
		if done != "" {
			fmt.Fprintln(stdout, done)
		}
		return exitOK
	}
	if action == "uninstall" {
		if err := service.Uninstall(name); err != nil {
			fmt.Fprintln(stderr, product.Exe()+": service uninstall:", err)
			return exitFailed
		}
		fmt.Fprintln(stdout, "service removed")
		return exitOK
	}
	c, _, err := agent.Load(dir)
	if err != nil {
		fmt.Fprintln(stderr, product.Exe()+": service install:", err)
		return exitFailed
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		fmt.Fprintln(stderr, product.Exe()+": service install:", err)
		return exitFailed
	}
	// A self-contained install (ADR 0066), chosen by a non-default config folder, runs as the
	// installing human on Linux; the default install runs as the minzo service account (user empty).
	user := ""
	if !sameDir(dir, agent.DefaultDir(getenv)) {
		user = installUser(getenv)
	}
	service.SetBrand(c.Brand)
	if err := service.Install(exe, c.Work, dir, name, user); err != nil {
		fmt.Fprintln(stderr, product.Exe()+": service install:", err)
		return exitFailed
	}
	fmt.Fprintf(stdout, "service installed; start it with systemctl enable --now %s or Start-Service %s (on macOS launchd has started it)\n", name, name)
	return exitOK
}

// runDir is the config folder for `run`: --config-dir if given, else MZ_AGENT_CONFIG_DIR or the OS
// default. Never the program's own folder, as agent.ConfigDir has it for the typed commands: the
// default service runs plain `run`, and its jobs may write that folder. ok is false for any other
// arguments, which are a usage error.
func runDir(rest []string, getenv func(string) string) (dir string, ok bool) {
	switch {
	case len(rest) == 0:
		if d := getenv("MZ_AGENT_CONFIG_DIR"); d != "" {
			return d, true
		}
		return agent.DefaultDir(getenv), true
	case len(rest) == 2 && rest[0] == "--config-dir":
		return rest[1], true
	}
	return "", false
}

// serviceName is the product name ("minzo" for minzo-client) for a default install (the OS default
// config folder) and the per-agent <product>.<pool>.<name> for a self-contained install (ADR 0066),
// read from agent.json in dir.
func serviceName(dir string, getenv func(string) string) string {
	if sameDir(dir, agent.DefaultDir(getenv)) {
		return service.Name
	}
	// The error is left out: Load fills c before it reads the key, which only the agent's user may read.
	if c, _, _ := agent.Load(dir); c.Pool != "" && c.Name != "" {
		return service.InstanceName(c.Pool, c.Name)
	}
	return service.Name
}

func sameDir(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

// installUser is the human a self-contained Linux service runs as: the one who ran sudo, else the
// current user. Ignored on Windows (LocalSystem) and macOS (the current user).
func installUser(getenv func(string) string) string {
	if u := getenv("SUDO_USER"); u != "" {
		return u
	}
	return getenv("USER")
}
