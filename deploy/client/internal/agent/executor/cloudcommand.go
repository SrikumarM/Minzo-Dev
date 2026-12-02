// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// CloudCommand@1 (docs/tasks/CloudCommand.md, design/cloud-tasks-plan.md) signs in to a cloud
// connection's provider and runs that provider's CLI with an argument list, no shell: a pipeline
// value cannot inject a second command.
func init() {
	taskRunners["CloudCommand@1"] = runCloudCommand
}

// cloudBinaries maps a provider to the CLI the agent runs.
var cloudBinaries = map[string]string{"aws": "aws", "azure": "az", "oci": "oci"}

// cloudCommandToken is a single token of the command path (a subcommand name), kept conservative so
// the command input cannot smuggle a flag or an injection attempt; flags and values go in arguments.
var cloudCommandToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func runCloudCommand(_ context.Context, s *stepRun) (string, error) {
	conn, err := s.connection("cloudConnection", "cloud")
	if err != nil {
		return "", err
	}
	if conn == nil {
		return "", errors.New("the input cloudConnection is required")
	}
	binary, ok := cloudBinaries[conn.Provider]
	if !ok {
		return "", fmt.Errorf("connection '%s' has an unknown cloud provider %q", s.inputs["cloudConnection"], conn.Provider)
	}
	bin, err := stepLookPath(s, binary)
	if err != nil {
		return "", fmt.Errorf("%s is not on the agent's PATH; install it on the image or with an install step", binary)
	}

	// command is the whole command path, split on whitespace; each token is a safe subcommand name.
	var cmd []string
	for _, t := range strings.Fields(s.inputs["command"]) {
		if !cloudCommandToken.MatchString(t) {
			return "", fmt.Errorf("command token %q is not a valid %s subcommand; flags and values go in arguments", t, binary)
		}
		cmd = append(cmd, t)
	}
	if len(cmd) == 0 {
		return "", errors.New("the input command is required")
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}

	cl := conn.Auth.Cloud
	if cl == nil {
		cl = &protocol.CloudAuth{}
	}
	env, done, err := cloudEnv(s, conn.Provider, *cl, inputOr(s, "region", conn.Region))
	if err != nil {
		return "", err
	}
	defer done()

	dir := s.workDir
	if d := s.inputs["workingDirectory"]; d != "" {
		dir = s.underWorkDir(d)
	}
	argv := append(append([]string{bin}, cmd...), args...)
	stderrInput(s) // failOnStandardError -> failOnStderr
	s.command(argv)
	return runScript(s, argv, dir, env, "", false)
}

// cloudEnv returns s.env plus the variables the provider's CLI reads for its credentials and
// region, and a cleanup to run when the step ends. For OCI the private key is written to a 0600
// file in Agent.TempDirectory and passed by path, never on the command line; cleanup removes it.
// With ambient credentials no secret is set and the CLI takes the agent's instance identity.
func cloudEnv(s *stepRun, provider string, a protocol.CloudAuth, region string) (env []string, done func(), err error) {
	done = func() {}
	extra := map[string]string{}
	switch provider {
	case "aws":
		putEnv(extra, "AWS_ACCESS_KEY_ID", a.AccessKeyID)
		putEnv(extra, "AWS_SECRET_ACCESS_KEY", a.SecretAccessKey)
		putEnv(extra, "AWS_SESSION_TOKEN", a.SessionToken)
		putEnv(extra, "AWS_ROLE_ARN", a.RoleARN)
		putEnv(extra, "AWS_REGION", region)
		putEnv(extra, "AWS_DEFAULT_REGION", region)
	case "azure":
		putEnv(extra, "AZURE_TENANT_ID", a.TenantID)
		putEnv(extra, "AZURE_CLIENT_ID", a.ClientID)
		putEnv(extra, "AZURE_CLIENT_SECRET", a.ClientSecret)
		putEnv(extra, "AZURE_SUBSCRIPTION_ID", a.SubscriptionID)
	case "oci":
		putEnv(extra, "OCI_CLI_USER", a.UserOCID)
		putEnv(extra, "OCI_CLI_TENANCY", a.TenancyOCID)
		putEnv(extra, "OCI_CLI_FINGERPRINT", a.Fingerprint)
		putEnv(extra, "OCI_CLI_REGION", region)
		putEnv(extra, "OCI_REGION", region)
		if a.Ambient {
			putEnv(extra, "OCI_CLI_AUTH", "instance_principal")
		}
		if a.PrivateKey != "" {
			file, werr := writeTemp(s.temp, "oci-key-*.pem", []byte(a.PrivateKey))
			if werr != nil {
				return nil, nil, fmt.Errorf("write the OCI key: %w", werr)
			}
			extra["OCI_CLI_KEY_FILE"] = file
			done = func() { os.Remove(file) }
		}
	default:
		return nil, nil, fmt.Errorf("unknown cloud provider %q", provider)
	}
	out := slices.Clone(s.env)
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		out = append(out, k+"="+extra[k])
	}
	return out, done, nil
}

func putEnv(m map[string]string, k, v string) {
	if v != "" {
		m[k] = v
	}
}
