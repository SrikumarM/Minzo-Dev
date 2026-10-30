// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/agent"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/version"
)

// registerAttempts bounds configure's tries against network errors and 5xx answers; retryDelay
// is the first wait between them, doubling after each. Tests change these and hostname.
var (
	registerAttempts = 5
	retryDelay       = time.Second
	hostname         = os.Hostname
)

// configure registers this machine and writes agent.json and credentials.json.
func configure(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("url", "", "server URL, https://")
	token := fs.String("token", "", "registration token (rt_...)")
	pool := fs.String("pool", "", "pool to join")
	name := fs.String("name", "", "agent name (default: the host name)")
	work := fs.String("work", agent.DefaultWork(getenv), "work folder")
	environment := fs.String("environment", "", "environment to join, as name or project/name")
	tags := fs.String("tags", "", "comma-separated tags of the environment resource")
	insecure := fs.Bool("insecure-dev", false, "allow an http:// URL (development only)")
	caps := map[string]string{}
	fs.Func("capability", "key=value user capability (repeatable)", func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return errors.New("want key=value")
		}
		caps[strings.TrimSpace(k)] = v
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	switch {
	case fs.NArg() > 0:
		fmt.Fprintf(stderr, "Agenthall configure: unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	case *server == "" || *token == "" || *pool == "":
		fmt.Fprintln(stderr, "Agenthall configure: --url, --token and --pool are required")
		return exitUsage
	case *tags != "" && *environment == "":
		fmt.Fprintln(stderr, "Agenthall configure: --tags needs --environment")
		return exitUsage
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "Agenthall configure: "+format+"\n", a...)
		return exitFailed
	}
	u, err := url.Parse(*server)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fail("--url %q must be an https:// URL", *server)
	}
	if u.Scheme == "http" && !*insecure {
		return fail("--url must be https://; --insecure-dev allows http:// for development only")
	}
	if *name == "" {
		h, err := hostname()
		if err != nil || !protocol.AgentNameRule.MatchString(h) {
			return fail("the host name %q is not a valid agent name; pass --name with 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'", h)
		}
		*name = h
	} else if !protocol.AgentNameRule.MatchString(*name) {
		return fail("--name must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'")
	}

	dir := agent.ConfigDir(getenv)
	// A relative work folder would be a named volume in a container job's docker run -v.
	if *work, err = filepath.Abs(*work); err != nil {
		return fail("--work %q: %v", *work, err)
	}
	for _, d := range []string{dir, *work} {
		if err := agent.PrepareDir(d); err != nil {
			return fail("cannot write %s: %v", d, err)
		}
	}

	req := protocol.RegisterRequest{Token: *token, Name: *name, Pool: *pool, OS: agent.OSName(), Arch: agent.Arch(),
		Version: version.Version, Capabilities: agent.Capabilities(*name, caps)}
	if *environment != "" {
		var ts []string
		for _, t := range strings.Split(*tags, ",") {
			if t = strings.TrimSpace(t); t != "" {
				ts = append(ts, t)
			}
		}
		req.Environments = []protocol.EnvironmentRequest{{Name: *environment, Tags: ts}}
	}
	c := agent.NewClient(*server, "")
	var reg protocol.RegisterResponse
	delay := retryDelay
	for attempt := 1; ; attempt++ {
		reg, err = c.Register(context.Background(), req)
		if err == nil || !agent.Retryable(err) || attempt == registerAttempts {
			break
		}
		fmt.Fprintf(stderr, "Agenthall configure: %v; retrying in %v\n", err, delay)
		time.Sleep(delay)
		delay *= 2
	}
	if err != nil {
		return fail("registration failed: %v", err)
	}

	cfg := agent.Config{URL: strings.TrimSuffix(*server, "/"), AgentID: reg.AgentID, Name: *name, Pool: *pool, Work: *work,
		Capabilities: caps, HeartbeatSeconds: reg.HeartbeatSeconds, PollWaitSeconds: reg.PollWaitSeconds,
		InstallID: agent.KeptInstallID(dir)}
	if err := agent.Save(dir, cfg, agent.Credentials{Secret: reg.Secret}); err != nil {
		return fail("registered as agent %d, but writing %s failed: %v. Running configure again re-registers and spends another token use", reg.AgentID, dir, err)
	}
	fmt.Fprintf(stdout, "registered agent %s (id %d) in pool %s; files in %s\n", *name, reg.AgentID, *pool, dir)
	return exitOK
}
