// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"minzo.dev/minzo/internal/agent"
	"minzo.dev/minzo/internal/agent/product"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/version"
)

// registerAttempts bounds configure's tries against network errors and 5xx answers; retryDelay
// is the first wait between them, doubling after each. Tests change these and hostname.
var (
	registerAttempts = 5
	retryDelay       = time.Second
	registerTimeout  = 30 * time.Second
	hostname         = os.Hostname
)

// tokenLike matches a registration token in any message configure prints, such as a token typed
// where another flag's value or a stray argument was expected.
var tokenLike = regexp.MustCompile(`mz_[A-Za-z0-9_-]+`)

// redacting hides registration tokens in what it writes.
type redacting struct{ w io.Writer }

func (r redacting) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, tokenLike.ReplaceAllString(string(p), "mz_***")); err != nil {
		return 0, err
	}
	return len(p), nil
}

// notFromServer reports whether a registration answer cannot be the server's agent API: not JSON,
// or an error page without the API's error code, such as a proxy's or a web page's 404.
func notFromServer(err error) bool {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	var ae *agent.APIError
	return errors.As(err, &se) || errors.As(err, &te) || errors.As(err, &ae) && ae.Code == "" && ae.Status < 500
}

// configure registers this machine and writes agent.json and agent.key.
func configure(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	stderr = redacting{stderr}
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("url", "", "server URL, https://")
	token := fs.String("token", "", "registration token (mz_...); prefer --token-file or MINZO_TOKEN so it is not in the process arguments")
	tokenFile := fs.String("token-file", "", "read the registration token from this file instead of --token")
	pool := fs.String("pool", "", "pool to join")
	name := fs.String("name", "", "agent name (default: the host name)")
	work := fs.String("work", agent.DefaultWork(), "work folder")
	environment := fs.String("environment", "", "environment to join, as name or project/name")
	tags := fs.String("tags", "", "comma-separated tags of this agent, by which deployments select it")
	insecure := fs.Bool("insecure-dev", false, "allow an http:// URL (development only)")
	noEnv := fs.Bool("no-env", false, "do not save PATH for service jobs")
	var envNames []string
	fs.Func("env", "environment variable to save (repeatable; PATH is saved automatically)", func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" || strings.Contains(s, "=") {
			return errors.New("want a variable name")
		}
		envNames = append(envNames, s)
		return nil
	})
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
	// A registration token on the command line is readable by any local user through
	// /proc/<pid>/cmdline and is logged by sudo, so prefer a 0600 file or MINZO_TOKEN; --token stays
	// for compatibility (F15, F31).
	tok := strings.TrimSpace(*token)
	if tok == "" && *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			fmt.Fprintf(stderr, "%s configure: cannot read --token-file: %v\n", product.Exe(), err)
			return exitUsage
		}
		if tok = strings.TrimSpace(string(b)); tok == "" {
			fmt.Fprintf(stderr, "%s configure: --token-file %s is empty; put the registration token (mz_...) in it\n", product.Exe(), *tokenFile)
			return exitUsage
		}
	}
	if tok == "" {
		tok = strings.TrimSpace(getenv("MINZO_TOKEN"))
	}
	switch {
	case fs.NArg() > 0:
		fmt.Fprintf(stderr, "%s configure: unexpected argument %q; every value needs its flag before it, such as --pool NAME\n", product.Exe(), fs.Arg(0))
		return exitUsage
	case *server == "" || tok == "" || *pool == "":
		fmt.Fprintln(stderr, product.Exe()+" configure: --url, a token (--token, --token-file or MINZO_TOKEN) and --pool are required")
		return exitUsage
	case *noEnv && len(envNames) > 0:
		fmt.Fprintln(stderr, product.Exe()+" configure: --no-env cannot be combined with --env")
		return exitUsage
	case strings.ContainsFunc(tok, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("\"'`", r)
	}):
		// Never echoed: the server would only answer 401, which does not say the paste was wrong.
		fmt.Fprintln(stderr, product.Exe()+" configure: the token has quotes, spaces or line breaks in it; give only the mz_... value")
		return exitUsage
	case strings.TrimSpace(*work) == "":
		fmt.Fprintln(stderr, product.Exe()+" configure: --work is empty; give a folder, or leave the flag out for the default")
		return exitUsage
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, product.Exe()+" configure: "+format+"\n", a...)
		return exitFailed
	}
	u, err := url.Parse(*server)
	switch {
	case strings.TrimSpace(*server) != *server:
		return fail("--url %q has a space before or after it; remove it", *server)
	case err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return fail("--url %q must be an https:// URL, such as https://ci.example.com or https://10.0.0.5:8443", *server)
	case u.Scheme == "http" && !*insecure:
		return fail("--url must be https://; --insecure-dev allows http:// for development only")
	case u.User != nil:
		// It would be saved in agent.json and logged at every start.
		return fail("--url must not hold a user name or password; the token is the only credential")
	case u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(*server, "?") || strings.HasSuffix(*server, "#"):
		return fail("--url must not have a ? or # part; give only the server's address")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return fail("--url port %s is not a port; use a number from 1 to 65535", p)
		}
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
	if *work, err = agent.ResolveWork(*work); err != nil {
		return fail("--work %q: %v", *work, err)
	}
	for _, d := range []string{dir, *work} {
		if err := agent.PrepareDir(d); err != nil {
			return fail("cannot write %s: %v", d, err)
		}
	}

	public, private, err := agent.NewKey()
	if err != nil {
		return fail("create agent key: %v", err)
	}
	seal, err := agent.NewSealKey()
	if err != nil {
		return fail("create seal key: %v", err)
	}
	// Repeats go, ignoring case, as the server drops them: Agent.Tags lists what a deployment selects by.
	var ts []string
	for _, t := range strings.Split(*tags, ",") {
		t = strings.TrimSpace(t)
		if t != "" && !slices.ContainsFunc(ts, func(o string) bool { return strings.EqualFold(o, t) }) {
			ts = append(ts, t)
		}
	}
	req := protocol.RegisterRequest{Token: tok, Name: *name, Pool: *pool, OS: agent.OSName(), Arch: agent.Arch(),
		Version: version.Version, Capabilities: agent.Capabilities(*name, ts, caps), PublicKey: base64.RawStdEncoding.EncodeToString(public),
		SealKey: base64.RawStdEncoding.EncodeToString(seal.PublicKey().Bytes())}
	// The server takes an environment's tags as the agent's too. Tags goes alone only without one,
	// so a server older than it still accepts every request it knew.
	if *environment != "" {
		req.Environments = []protocol.EnvironmentRequest{{Name: *environment, Tags: ts}}
	} else {
		req.Tags = ts
	}
	c := agent.NewClient(*server, "")
	var reg protocol.RegisterResponse
	delay := retryDelay
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), registerTimeout)
		reg, err = c.Register(ctx, req)
		cancel()
		var e *agent.APIError
		if errors.As(err, &e) && e.Status == http.StatusBadRequest && strings.Contains(e.Message, `"sealKey"`) && req.SealKey != "" {
			// A server older than seal keys refuses the field before it spends a token use: register
			// without it, and that server sends the agent's secrets unsealed, as it always did.
			req.SealKey, seal = "", nil
			attempt--
			continue
		}
		if err == nil || !agent.Retryable(err) || notFromServer(err) || attempt == registerAttempts {
			break
		}
		fmt.Fprintf(stderr, "%s configure: %v; retrying in %v\n", product.Exe(), err, delay)
		time.Sleep(delay)
		delay *= 2
	}
	const checkURL = "the answer did not come from the server's agent API: check that --url is the server's address, such as https://ci.example.com"
	switch {
	case err != nil && notFromServer(err):
		return fail("registration failed: %v; %s", err, checkURL)
	case err != nil:
		return fail("registration failed: %v", err)
	case reg.AgentID == 0: // agent.json without an id is a config run cannot start from
		return fail("registration failed: no agent id in the answer; %s", checkURL)
	}

	cfg := agent.Config{URL: strings.TrimSuffix(*server, "/"), AgentID: reg.AgentID, PoolID: reg.PoolID, Name: *name, Pool: *pool, Work: *work,
		Capabilities: caps, Tags: ts, HeartbeatSeconds: reg.HeartbeatSeconds, PollWaitSeconds: reg.PollWaitSeconds,
		InstallID: agent.KeptInstallID(dir), Brand: reg.Brand}
	// Before agent.key, so a failure leaves no seal key of the earlier registration next to the new one.
	if seal != nil {
		if err := agent.SaveSealKey(dir, seal); err != nil {
			return fail("registered as agent %d, but writing %s failed: %v. Running configure again re-registers and spends another token use", reg.AgentID, filepath.Join(dir, agent.SealKeyFile), err)
		}
	} else if err := os.Remove(filepath.Join(dir, agent.SealKeyFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail("registered as agent %d, but removing %s failed: %v", reg.AgentID, filepath.Join(dir, agent.SealKeyFile), err)
	}
	if err := agent.SaveKey(dir, cfg, private); err != nil {
		return fail("registered as agent %d, but writing %s failed: %v. Running configure again re-registers and spends another token use", reg.AgentID, dir, err)
	}
	if *noEnv {
		if err := agent.RemoveEnv(dir); err != nil {
			return fail("registered as agent %d, but removing %s failed: %v", reg.AgentID, filepath.Join(dir, agent.EnvFile), err)
		}
	} else {
		saved := map[string]string{"PATH": getenv("PATH")}
		for _, k := range envNames {
			saved[k] = getenv(k)
		}
		if err := agent.SaveEnv(dir, saved); err != nil {
			return fail("registered as agent %d, but writing %s failed: %v", reg.AgentID, filepath.Join(dir, agent.EnvFile), err)
		}
	}
	if err := agent.CreateDotEnv(dir); err != nil {
		return fail("registered as agent %d, but creating %s failed: %v", reg.AgentID, filepath.Join(dir, agent.DotEnvFile), err)
	}
	fmt.Fprintf(stdout, "registered agent %s (id %d) in pool %s; files in %s\n", *name, reg.AgentID, *pool, dir)
	return exitOK
}
