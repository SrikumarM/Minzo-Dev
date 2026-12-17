// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"minzo.dev/minzo/internal/protocol"
)

// cloudBinaries maps a cloud connection's provider to the CLI the agent runs and signs in.
var cloudBinaries = map[string]string{"aws": "aws", "azure": "az", "oci": "oci"}

// cloudSession signs the provider's CLI in with the connection and returns the environment the CLI
// reads, a cleanup to run when the step ends, and whether a sign-in command ran but failed (an
// issue is already recorded, so the caller fails the step).
//
// When private is true — always for CloudCommand@1, and for CloudCli@1 unless useGlobalConfig — the
// credentials go into a per-step config dir under Agent.TempDirectory, which done removes, so a
// later job on the same agent cannot read them and does not inherit the sign-in. AWS and OCI get a
// 0600 credentials/config file; Azure signs in with `az login` into a private AZURE_CONFIG_DIR. An
// ambient connection signs in with the agent's own instance identity and writes no secret. When
// private is false the step reuses whatever CLI configuration the agent already holds; nothing is
// written and no sign-in runs.
//
// exposeCreds adds the raw credential variables to the returned environment as well, for a script
// that authenticates an SDK itself rather than through the CLI. It is not a security boundary: the
// script runs as the same account and can read the private config dir either way.
func cloudSession(s *stepRun, bin, provider string, a protocol.CloudAuth, region string, private, exposeCreds, visibleLogin bool) (env []string, done func(), failed bool, err error) {
	done = func() {}
	extra := map[string]string{}
	var dir string
	// A private config dir isolates the sign-in (Azure's token cache included) and is removed at the
	// step's end. Ambient AWS/OCI write nothing into it, but Azure's managed-identity login does.
	if private {
		if dir, err = os.MkdirTemp(s.temp, "cloud-*"); err != nil {
			return nil, done, false, fmt.Errorf("make the CLI config dir: %w", err)
		}
		done = func() { os.RemoveAll(dir) }
	}
	fail := func(e error) ([]string, func(), bool, error) { done(); return nil, func() {}, false, e }

	switch provider {
	case "aws":
		putEnv(extra, "AWS_REGION", region)
		putEnv(extra, "AWS_DEFAULT_REGION", region)
		switch {
		case a.Ambient:
			// The agent's instance profile; nothing to write.
		case dir != "":
			creds := "[default]\naws_access_key_id = " + a.AccessKeyID + "\naws_secret_access_key = " + a.SecretAccessKey + "\n"
			if a.SessionToken != "" {
				creds += "aws_session_token = " + a.SessionToken + "\n"
			}
			cfg := ""
			profile := "default"
			if a.RoleARN != "" {
				profile = "role"
				cfg = "[profile role]\nrole_arn = " + a.RoleARN + "\nsource_profile = default\n"
				if a.ExternalID != "" {
					cfg += "external_id = " + a.ExternalID + "\n"
				}
				if region != "" {
					cfg += "region = " + region + "\n"
				}
			}
			if err = os.WriteFile(filepath.Join(dir, "credentials"), []byte(creds), 0o600); err != nil {
				return fail(fmt.Errorf("write the AWS credentials: %w", err))
			}
			if err = os.WriteFile(filepath.Join(dir, "config"), []byte(cfg), 0o600); err != nil {
				return fail(fmt.Errorf("write the AWS config: %w", err))
			}
			extra["AWS_SHARED_CREDENTIALS_FILE"] = filepath.Join(dir, "credentials")
			extra["AWS_CONFIG_FILE"] = filepath.Join(dir, "config")
			extra["AWS_PROFILE"] = profile
		}
		if exposeCreds && !a.Ambient {
			if a.RoleARN != "" { // the keys are the base user's, and the AWS tools prefer them over the role's profile
				return fail(errors.New("exposeCredentials does not work with a connection that assumes a role: its keys would replace the role"))
			}
			putEnv(extra, "AWS_ACCESS_KEY_ID", a.AccessKeyID)
			putEnv(extra, "AWS_SECRET_ACCESS_KEY", a.SecretAccessKey)
			putEnv(extra, "AWS_SESSION_TOKEN", a.SessionToken)
		}

	case "oci":
		putEnv(extra, "OCI_CLI_REGION", region)
		putEnv(extra, "OCI_REGION", region)
		switch {
		case a.Ambient:
			extra["OCI_CLI_AUTH"] = "instance_principal"
		case dir != "":
			key := filepath.Join(dir, "oci_api_key.pem")
			if err = os.WriteFile(key, []byte(a.PrivateKey), 0o600); err != nil {
				return fail(fmt.Errorf("write the OCI key: %w", err))
			}
			cfg := "[DEFAULT]\nuser=" + a.UserOCID + "\nfingerprint=" + a.Fingerprint + "\ntenancy=" + a.TenancyOCID + "\nkey_file=" + key + "\n"
			if region != "" {
				cfg += "region=" + region + "\n"
			}
			if err = os.WriteFile(filepath.Join(dir, "config"), []byte(cfg), 0o600); err != nil {
				return fail(fmt.Errorf("write the OCI config: %w", err))
			}
			extra["OCI_CLI_CONFIG_FILE"] = filepath.Join(dir, "config")
		}

	case "azure":
		if dir != "" {
			extra["AZURE_CONFIG_DIR"] = dir
		}
		if exposeCreds {
			putEnv(extra, "AZURE_TENANT_ID", a.TenantID)
			putEnv(extra, "AZURE_CLIENT_ID", a.ClientID)
			putEnv(extra, "AZURE_CLIENT_SECRET", a.ClientSecret)
			putEnv(extra, "AZURE_SUBSCRIPTION_ID", a.SubscriptionID)
		}

	default:
		return fail(fmt.Errorf("unknown cloud provider %q", provider))
	}

	out := slices.Clone(s.env)
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		out = append(out, k+"="+extra[k])
	}

	// Azure is the one CLI that will not act on environment credentials alone; it must be signed in.
	if provider == "azure" && private {
		var login []string
		if a.Ambient {
			login = []string{bin, "login", "--identity", "--output", "none"}
			if a.ClientID != "" {
				login = append(login, "--client-id", a.ClientID)
			}
		} else {
			login = []string{bin, "login", "--service-principal", "--username", a.ClientID,
				"--password", a.ClientSecret, "--tenant", a.TenantID, "--output", "none"}
		}
		ok, lerr := s.signIn(login, out, visibleLogin)
		if lerr != nil {
			return fail(fmt.Errorf("az login: %w", lerr))
		}
		if !ok {
			return out, done, true, nil
		}
		if a.SubscriptionID != "" {
			if ok, lerr = s.signIn([]string{bin, "account", "set", "--subscription", a.SubscriptionID}, out, visibleLogin); lerr != nil {
				return fail(fmt.Errorf("az account set: %w", lerr))
			} else if !ok {
				return out, done, true, nil
			}
		}
	}
	return out, done, false, nil
}

// signIn runs a sign-in command to its end. It returns false, with an issue already recorded, when
// the command ran but failed, and an error only when it could not run. The password is masked in
// the logged command line because it is a connection secret; it is still visible in the process
// list while az runs (see docs/security.md).
func (s *stepRun) signIn(argv, env []string, visible bool) (bool, error) {
	onLine := func(string, bool) {}
	if visible {
		s.command(argv)
		onLine = s.onLine
	}
	res, err := runLines(s, argv, s.workDir, env, "", onLine, nil)
	if err != nil {
		return false, err
	}
	return res == protocol.Succeeded, nil
}

func putEnv(m map[string]string, k, v string) {
	if v != "" {
		m[k] = v
	}
}

// cloudConn resolves the required cloud connection of input name and the CLI its provider runs.
func cloudConn(s *stepRun, name string) (*protocol.Connection, string, error) {
	conn, err := s.connection(name, "cloud")
	if err != nil {
		return nil, "", err
	}
	if conn == nil {
		return nil, "", fmt.Errorf("the input %s is required", name)
	}
	bin, ok := cloudBinaries[conn.Provider]
	if !ok {
		return nil, "", fmt.Errorf("connection '%s' has an unknown cloud provider %q", s.inputs[name], conn.Provider)
	}
	return conn, bin, nil
}

// cloudAuth is the connection's cloud credentials, never nil.
func cloudAuth(conn *protocol.Connection) protocol.CloudAuth {
	if conn.Auth.Cloud != nil {
		return *conn.Auth.Cloud
	}
	return protocol.CloudAuth{}
}
