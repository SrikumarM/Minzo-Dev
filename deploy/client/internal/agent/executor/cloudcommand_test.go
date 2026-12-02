// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// Fake provider CLIs for the sign-in tests. Each proves the agent signed it in the way its real CLI
// needs: AWS and OCI read the private credentials/config file, and az refuses every command until
// its own `login` subcommand has written a session into AZURE_CONFIG_DIR.
const (
	fakeAws = `echo "AWSREGION=$AWS_REGION"; echo "AWSPROFILE=$AWS_PROFILE"
test -n "$AWS_SHARED_CREDENTIALS_FILE" && grep -q aws_access_key_id "$AWS_SHARED_CREDENTIALS_FILE" && echo AWSKEY=yes
test -n "$AWS_CONFIG_FILE" && echo "AWSCONFIG=$(tr '\n' ';' < "$AWS_CONFIG_FILE")"
case "$*" in *fail*) exit 1;; esac
case "$*" in *warn*) echo to-stderr >&2;; esac`

	fakeAz = `if [ "$1" = login ]; then
  echo "CFGDIR=$AZURE_CONFIG_DIR"
  case "$*" in *"--password bad"*) echo "sign-in refused" >&2; exit 1;; esac
  mkdir -p "$AZURE_CONFIG_DIR"; : > "$AZURE_CONFIG_DIR/.session"; exit 0
fi
[ "$1" = account ] && exit 0
if [ ! -f "$AZURE_CONFIG_DIR/.session" ]; then echo "run az login first" >&2; exit 1; fi`

	fakeOci = `echo "OCIREGION=$OCI_CLI_REGION"
test -f "$OCI_CLI_CONFIG_FILE" && echo "OCIDIR=$(dirname "$OCI_CLI_CONFIG_FILE")" && grep -q key_file "$OCI_CLI_CONFIG_FILE" && echo OCICFG=yes`
)

func cloudConns() map[string]protocol.Connection {
	return map[string]protocol.Connection{
		"aws1": {Kind: "cloud", Provider: "aws", Region: "home-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIA123", SecretAccessKey: "aws-s3cret"}}},
		"awsrole1": {Kind: "cloud", Provider: "aws", Region: "home-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIA123", SecretAccessKey: "aws-s3cret",
				RoleARN: "arn:aws:iam::1:role/deploy", ExternalID: "extid-1"}}},
		"az1": {Kind: "cloud", Provider: "azure",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{TenantID: "tenant-1", ClientID: "client-1", ClientSecret: "az-s3cret", SubscriptionID: "sub-1"}}},
		"azbad": {Kind: "cloud", Provider: "azure",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{TenantID: "tenant-1", ClientID: "client-1", ClientSecret: "bad"}}},
		"oci1": {Kind: "cloud", Provider: "oci", Region: "ap-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{UserOCID: "ocid1.user", TenancyOCID: "ocid1.tenancy",
				Fingerprint: "aa:bb", PrivateKey: "-----BEGIN KEY-----\noci-s3cret\n-----END KEY-----"}}},
	}
}

// cloudCommandMsg is a job whose steps are CloudCommand@1 against the given input maps, after a Fake
// step that makes a "sub" folder and prints the working directories.
func cloudCommandMsg(conns map[string]protocol.Connection, steps ...map[string]string) map[string]any {
	ss := []map[string]any{workStep("mkdir -p sub")}
	for _, in := range steps {
		ss = append(ss, installStep("CloudCommand", in))
	}
	m := fakeMessage(ss...)
	m["connections"] = conns
	return m
}

// TestCloudCommand covers CloudCommand@1: each provider's CLI and sign-in (AWS/OCI private
// credentials files, an assume-role profile, and a real `az login`), the quote-aware argv with no
// shell, the working directory, masked secrets, the private config dir removed after both a passing
// and a failing step, and the failure paths.
func TestCloudCommand(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"aws": fakeAws, "az": fakeAz, "oci": fakeOci})
	conns := cloudConns()

	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCommandMsg(conns,
		map[string]string{"cloudConnection": "aws1", "region": "ap-southeast-1", "command": "s3 sync", "arguments": `--src 'a b' ;danger $(whoami)`, "workingDirectory": "sub"},
		map[string]string{"cloudConnection": "awsrole1", "command": "sts get-caller-identity"},
		map[string]string{"cloudConnection": "az1", "command": "webapp deploy", "arguments": "--name app"},
		map[string]string{"cloudConnection": "oci1", "command": "os object bulk-upload", "arguments": "--bucket-name b"},
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	wd, src := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY"), envLine(t, f, 1, "BUILD_SOURCESDIRECTORY")

	// AWS: the region input overrides the connection's; the argv is split with no shell, in the
	// working directory; sign-in is a private credentials file, not an env variable.
	wantCall(t, toolCalls(t, f, 2)[0], filepath.Join(wd, "sub"), "s3", "sync", "--src", "a b", ";danger", "$(whoami)")
	if envLine(t, f, 2, "AWSREGION") != "ap-southeast-1" || envLine(t, f, 2, "AWSPROFILE") != "default" || !hasLine(t, f, 2, "AWSKEY=yes") {
		t.Fatalf("aws sign-in %q", f.stepOutput(t, 2))
	}

	// AWS assume-role: a role profile with the role ARN and external id in the config file.
	if envLine(t, f, 3, "AWSPROFILE") != "role" {
		t.Fatalf("aws role profile %q", f.stepOutput(t, 3))
	}
	cfg := envLine(t, f, 3, "AWSCONFIG")
	if !strings.Contains(cfg, "role_arn = arn:aws:iam::1:role/deploy") || !strings.Contains(cfg, "external_id = extid-1") {
		t.Fatalf("aws role config %q", cfg)
	}

	// Azure: a real `az login --service-principal` signs in before the command, with the secret
	// masked in the command line; the command then runs against that session.
	if !hasLine(t, f, 4, "##[command]") || !hasLine(t, f, 4, "az login --service-principal --username client-1 --password *** --tenant tenant-1 --output none") {
		t.Fatalf("no masked az login: %q", f.stepOutput(t, 4))
	}
	azCfg := envLine(t, f, 4, "CFGDIR")
	if azCfg == "" {
		t.Fatalf("no azure config dir: %q", f.stepOutput(t, 4))
	}
	if _, err := os.Stat(azCfg); !os.IsNotExist(err) {
		t.Fatalf("the azure config dir %q was not removed: %v", azCfg, err)
	}

	// OCI: a private config file names the key file; the config dir is removed after the step.
	wantCall(t, toolCalls(t, f, 5)[0], src, "os", "object", "bulk-upload", "--bucket-name", "b")
	if envLine(t, f, 5, "OCIREGION") != "ap-1" || !hasLine(t, f, 5, "OCICFG=yes") {
		t.Fatalf("oci sign-in %q", f.stepOutput(t, 5))
	}
	ociDir := envLine(t, f, 5, "OCIDIR")
	if _, err := os.Stat(ociDir); !os.IsNotExist(err) {
		t.Fatalf("the oci config dir %q was not removed: %v", ociDir, err)
	}

	// No credential reached the log, in any step.
	for seq := 2; seq <= 5; seq++ {
		for _, secret := range []string{"aws-s3cret", "az-s3cret", "oci-s3cret"} {
			if hasLine(t, f, seq, secret) {
				t.Fatalf("step %d leaked %q: %q", seq, secret, f.stepOutput(t, seq))
			}
		}
	}

	// The failure paths, each in its own job so a failed step does not skip the next.
	fails := []struct {
		in   map[string]string
		want string
	}{
		{map[string]string{"cloudConnection": "aws1", "command": "s3 --evil"}, "not a valid aws subcommand"},
		{map[string]string{"cloudConnection": "aws1", "command": "s3 ls", "arguments": "fail"}, "exited with code 1"},
		{map[string]string{"cloudConnection": "aws1", "command": "s3 ls", "arguments": "warn", "failOnStandardError": "true"}, "wrote to stderr"},
	}
	for _, c := range fails {
		f = &fakeReports{}
		runInWork(t, f, t.TempDir(), cloudCommandMsg(conns, c.in))
		wantResults(t, f, protocol.Succeeded, protocol.Failed)
		if !issueWith(f, 2, c.want) {
			t.Fatalf("%v: issues %v", c.in, f.record(2).Issues)
		}
	}

	// A failed `az login` fails the step, and the private config dir is still removed.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCommandMsg(conns,
		map[string]string{"cloudConnection": "azbad", "command": "group list"}))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	badDir := envLine(t, f, 2, "CFGDIR")
	if _, err := os.Stat(badDir); badDir == "" || !os.IsNotExist(err) {
		t.Fatalf("the azure config dir %q survived a failed login: %v", badDir, err)
	}

	// A missing CLI fails the step, naming the binary to install. The lookup fails before a shell is
	// needed, so no leading Fake step is used.
	t.Setenv("PATH", t.TempDir())
	f = &fakeReports{}
	m := fakeMessage(installStep("CloudCommand", map[string]string{"cloudConnection": "az1", "command": "webapp list"}))
	m["connections"] = conns
	runInWork(t, f, t.TempDir(), m)
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "az is not on the agent's PATH") {
		t.Fatalf("missing-binary issues %v", f.record(1).Issues)
	}
}
