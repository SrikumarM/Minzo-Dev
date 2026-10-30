// SPDX-License-Identifier: Apache-2.0

// Package cli is the Agenthall command line: configure, run, service install and uninstall, and
// version (docs/agents.md).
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
	"syscall"
	"time"

	"github.com/batikair/pipelines/internal/agent"
	"github.com/batikair/pipelines/internal/agent/executor"
	"github.com/batikair/pipelines/internal/agent/service"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/version"
)

// Exit codes (KTD13).
const (
	exitOK      = 0
	exitFailed  = 1
	exitUsage   = 2
	exitRefused = 3
)

const usage = `usage:
  Agenthall configure --url URL --token TOKEN --pool POOL [--name NAME] [--work DIR]
                      [--environment ENV [--tags a,b]] [--capability key=value ...] [--insecure-dev]
  Agenthall run
  Agenthall service install | uninstall
  Agenthall version
`

// Run runs the command in args and returns the exit code.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "version" && len(rest) == 0:
		fmt.Fprintf(stdout, "Agenthall %s\n", version.Version)
		return exitOK
	case cmd == "configure":
		return configure(rest, stdout, stderr, getenv)
	case cmd == "run" && len(rest) == 0:
		if service.IsService() {
			return service.RunService(func(sig <-chan service.Signal, log *slog.Logger) int { return runAgent(sig, log, getenv) })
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
		return runAgent(sig, slog.New(slog.NewTextHandler(stderr, nil)), getenv)
	case cmd == "service" && len(rest) == 1 && (rest[0] == "install" || rest[0] == "uninstall"):
		return serviceCmd(rest[0], stdout, stderr, getenv)
	}
	fmt.Fprint(stderr, usage)
	return exitUsage
}

// runAgent runs the agent until a stop signal ends it or its secret is refused.
func runAgent(sig <-chan service.Signal, log *slog.Logger, getenv func(string) string) int {
	dir := agent.LoadDir(getenv)
	c, cr, err := agent.Load(dir)
	if err != nil {
		log.Error("cannot start", "err", err)
		return exitFailed
	}
	if err := agent.CleanWork(c.Work); err != nil {
		log.Warn("the work folder's _temp and _spool could not be emptied", "err", err)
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
	caps := agent.Capabilities(c.Name, c.Capabilities)
	cfg := executor.Config{Client: client, Work: c.Work, Secret: cr.Secret, Agent: agentVariables(c), Capabilities: len(caps),
		InstallID: installID}
	l := &agent.Loop{Client: client, Log: log.With("agent", c.Name),
		Caps: caps, Heartbeat: seconds(c.HeartbeatSeconds, 10),
		PollWait: seconds(c.PollWaitSeconds, 30),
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

func serviceCmd(action string, stdout, stderr io.Writer, getenv func(string) string) int {
	dir := agent.LoadDir(getenv)
	if action == "uninstall" {
		if err := service.Uninstall(); err != nil {
			fmt.Fprintln(stderr, "Agenthall: service uninstall:", err)
			return exitFailed
		}
		fmt.Fprintln(stdout, "service removed")
		return exitOK
	}
	c, _, err := agent.Load(dir)
	if err != nil {
		fmt.Fprintln(stderr, "Agenthall: service install:", err)
		return exitFailed
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		fmt.Fprintln(stderr, "Agenthall: service install:", err)
		return exitFailed
	}
	if err := service.Install(exe, c.Work, dir); err != nil {
		fmt.Fprintln(stderr, "Agenthall: service install:", err)
		return exitFailed
	}
	fmt.Fprintln(stdout, "service installed; start it with systemctl enable --now agenthall or Start-Service agenthall (on macOS launchd has started it)")
	return exitOK
}
