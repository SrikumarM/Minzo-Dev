// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/batikair/pipelines/internal/protocol"
)

// CurlUpload@1 (docs/tasks/CurlUpload.md, ADR 0028). curl reads the credentials from a config
// file in Agent.TempDirectory, given with -K and deleted when curl ends, so they never reach its
// command line; FtpTransfer@1 (ftp.go) runs curl the same way.
func init() {
	taskRunners["CurlUpload@1"] = runCurlUpload
}

// runCurlUpload uploads every file that files matches in one curl run, -T <file> <url> per file.
func runCurlUpload(_ context.Context, s *stepRun) (string, error) {
	pattern := s.inputs["files"]
	if pattern == "" {
		return "", errors.New("the input files is required")
	}
	files, err := globFind(s.workDir, pattern, false, true)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no file matches '%s'", pattern)
	}
	var base string
	var auth protocol.ConnectionAuth
	if strings.EqualFold(inputOr(s, "authType", "ServiceEndpoint"), "UserAndPass") {
		base, auth = s.inputs["url"], protocol.ConnectionAuth{Username: s.inputs["username"], Password: s.inputs["password"]}
		s.m.Add(auth.Secrets()...) // a password typed in as plain text too
		if base == "" {
			return "", errors.New("the input url is required when authType = UserAndPass")
		}
	} else {
		c, err := s.connection("serviceEndpoint", "generic")
		if err == nil && c == nil {
			err = errors.New("the input serviceEndpoint is required when authType = ServiceEndpoint")
		}
		if err != nil {
			return "", err
		}
		base, auth = c.URL, c.Auth
	}
	// An explicit empty remotePath uploads to the URL itself; only a left-out one takes the default.
	remote, set := s.inputs["remotePath"]
	if !set {
		remote = inputOr(s, "remotePath", "upload/$(Build.BuildId)/")
	}
	target := strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(remote, "/")
	curl, err := stepLookPath(s, "curl")
	if err != nil {
		return "", err
	}
	opts, err := splitArgs(s.inputs["options"])
	if err != nil {
		return "", err
	}
	cfg, err := writeCurlConfig(s, auth, nil)
	if err != nil {
		return "", err
	}
	defer os.Remove(cfg)
	// Without --fail-early curl goes on after a failed file and exits with the last file's code.
	argv := []string{curl, "-K", cfg, "--fail-early"}
	if u, err := url.Parse(target); err == nil && (u.Scheme == "ftp" || u.Scheme == "ftps" || u.Scheme == "sftp") {
		argv = append(argv, "--ftp-create-dirs") // remotePath's folders may not exist yet
	}
	for _, f := range files {
		argv = append(argv, "-T", f, target)
	}
	if boolInput(s, "redirectStderr", true) {
		argv = append(argv, "--stderr", "-")
	}
	return runCLI(s, append(argv, opts...), s.workDir, s.env)
}

// writeCurlConfig writes a curl config file with auth and the lines extra to Agent.TempDirectory,
// readable by the agent's user only, and returns its path; the caller deletes it. A token goes
// as a bearer Authorization header, a user name and password as curl's user option.
func writeCurlConfig(s *stepRun, auth protocol.ConnectionAuth, extra []string) (string, error) {
	var b strings.Builder
	switch {
	case auth.Token != "":
		b.WriteString("header = " + curlQuote("Authorization: Bearer "+auth.Token) + "\n")
	case auth.Username != "" || auth.Password != "":
		b.WriteString("user = " + curlQuote(auth.Username+":"+auth.Password) + "\n")
	}
	for _, l := range extra {
		b.WriteString(l + "\n")
	}
	f, err := writeTemp(s.temp, "curl-*.cfg", []byte(b.String()))
	if err != nil {
		return "", fmt.Errorf("write the curl config: %w", err)
	}
	return f, nil
}

// curlQuote is v as a quoted value of a curl config file.
func curlQuote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(v) + `"`
}

// capture runs argv to its end in System.DefaultWorkingDirectory and returns its stdout lines,
// uncut, as they never reach the log; stderr goes to the step's log. Unlike runCLI, the exit code
// is the caller's to judge.
func capture(s *stepRun, argv, env []string) ([]string, procResult, error) {
	var mu sync.Mutex
	var out []string
	p, err := s.procs.startWith(argv, s.workDir, env, func(l string, _ bool) {
		mu.Lock()
		out = append(out, strings.TrimRight(l, "\r"))
		mu.Unlock()
	}, s.lineLimit, procOpts{onStderr: s.onLine, outLimit: func() int { return math.MaxInt32 }})
	if err != nil {
		return nil, procResult{}, err
	}
	r := s.wait(p)
	switch {
	case r.err != nil:
		return nil, r, r.err
	case r.stopped:
		return nil, r, errStepStopped
	case r.signal != "":
		return nil, r, fmt.Errorf("%s was ended by the signal %s", argv[0], r.signal)
	}
	mu.Lock()
	defer mu.Unlock()
	return out, r, nil
}
