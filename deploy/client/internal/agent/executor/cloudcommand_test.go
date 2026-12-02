// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// cloudMessage builds a job message whose steps are the given CloudCommand input maps, each against
// the cloud connection its "cloudConnection" input names, plus a leading Fake step that makes a
// "sub" folder and prints the working directories.
func cloudMessage(conns map[string]protocol.Connection, steps ...map[string]string) map[string]any {
	ss := []map[string]any{workStep("mkdir -p sub")}
	for _, in := range steps {
		ss = append(ss, installStep("CloudCommand", in))
	}
	m := fakeMessage(ss...)
	m["connections"] = conns
	return m
}

// TestCloudCommand covers CloudCommand@1: each provider's CLI and credential environment, the
// quote-aware argv with no shell, the working directory, that every secret is masked, that the OCI
// key file lives under the temp folder and is gone when the step ends, and the failure paths.
func TestCloudCommand(t *testing.T) {
	newFakeTask(t)
	// Each fake CLI prints the variables its provider reads, so the step's own output proves which
	// binary ran. "fail" in the arguments exits non-zero; "warn" writes to standard error.
	tail := "\ncase \"$*\" in *fail*) exit 1;; esac\ncase \"$*\" in *warn*) echo to-stderr >&2;; esac\n"
	fakeTools(t, map[string]string{
		"aws": `echo "R=$AWS_REGION"; echo "DR=$AWS_DEFAULT_REGION"; echo "KEY=$AWS_ACCESS_KEY_ID"; echo "SECRET=$AWS_SECRET_ACCESS_KEY"` + tail,
		"az":  `echo "TEN=$AZURE_TENANT_ID"; echo "CS=$AZURE_CLIENT_SECRET"` + tail,
		"oci": `echo "R=$OCI_CLI_REGION"; echo "KF=$OCI_CLI_KEY_FILE"; test -f "$OCI_CLI_KEY_FILE" && echo KFEXISTS=yes; cat "$OCI_CLI_KEY_FILE"` + tail,
	})
	conns := map[string]protocol.Connection{
		"aws1": {Kind: "cloud", Provider: "aws", Region: "home-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{AccessKeyID: "AKIA123", SecretAccessKey: "aws-s3cret"}}},
		"az1": {Kind: "cloud", Provider: "azure",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{TenantID: "tenant-1", ClientID: "client-1", ClientSecret: "az-s3cret"}}},
		"oci1": {Kind: "cloud", Provider: "oci", Region: "ap-1",
			Auth: protocol.ConnectionAuth{Cloud: &protocol.CloudAuth{UserOCID: "ocid1.user", TenancyOCID: "ocid1.tenancy",
				Fingerprint: "aa:bb", PrivateKey: "-----BEGIN KEY-----\noci-s3cret\n-----END KEY-----"}}},
	}

	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudMessage(conns,
		map[string]string{"cloudConnection": "aws1", "region": "ap-southeast-1", "command": "s3 sync", "arguments": "./dist s3://b --delete", "workingDirectory": "sub"},
		map[string]string{"cloudConnection": "aws1", "command": "sts get-caller-identity"},
		map[string]string{"cloudConnection": "az1", "command": "webapp deploy", "arguments": `--name 'a b' ;danger $(whoami)`},
		map[string]string{"cloudConnection": "oci1", "command": "os object bulk-upload", "arguments": "--bucket-name b"},
		map[string]string{"cloudConnection": "aws1", "command": "s3 ls", "arguments": "warn"},
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded,
		protocol.Succeeded, protocol.Succeeded)

	wd, src := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY"), envLine(t, f, 1, "BUILD_SOURCESDIRECTORY")

	// AWS: the aws CLI, the region input overriding the connection's, the argv split with no shell,
	// and the working directory. The secret is masked.
	wantCall(t, toolCalls(t, f, 2)[0], filepath.Join(wd, "sub"), "s3", "sync", "./dist", "s3://b", "--delete")
	if envLine(t, f, 2, "R") != "ap-southeast-1" || envLine(t, f, 2, "KEY") != "AKIA123" || envLine(t, f, 2, "SECRET") != "***" {
		t.Fatalf("aws env %q", f.stepOutput(t, 2))
	}
	if !hasLine(t, f, 2, "##[command]") || !hasLine(t, f, 2, "aws s3 sync ./dist s3://b --delete") {
		t.Fatalf("no command line: %q", f.stepOutput(t, 2))
	}

	// No region input falls back to the connection's default region, in the source directory.
	wantCall(t, toolCalls(t, f, 3)[0], src, "sts", "get-caller-identity")
	if envLine(t, f, 3, "R") != "home-1" {
		t.Fatalf("aws fallback region %q", f.stepOutput(t, 3))
	}

	// Azure: the az CLI; the quoted "a b" is one argument and ';danger' and '$(whoami)' pass through
	// as literal arguments, proving there is no shell. The secret is masked.
	wantCall(t, toolCalls(t, f, 4)[0], src, "webapp", "deploy", "--name", "a b", ";danger", "$(whoami)")
	if envLine(t, f, 4, "CS") != "***" || envLine(t, f, 4, "TEN") != "tenant-1" {
		t.Fatalf("azure env %q", f.stepOutput(t, 4))
	}

	// OCI: the oci CLI; the private key is written to a 0600 file under the temp folder, exists while
	// the step runs, and the key content is masked.
	wantCall(t, toolCalls(t, f, 5)[0], src, "os", "object", "bulk-upload", "--bucket-name", "b")
	keyFile := envLine(t, f, 5, "KF")
	if !strings.Contains(keyFile, "_temp") || !hasLine(t, f, 5, "KFEXISTS=yes") {
		t.Fatalf("oci key file %q in %q", keyFile, f.stepOutput(t, 5))
	}
	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("the OCI key file %q was not removed: %v", keyFile, err)
	}

	// No credential reached the log, in any step.
	for seq := 2; seq <= 6; seq++ {
		for _, secret := range []string{"aws-s3cret", "az-s3cret", "oci-s3cret"} {
			if hasLine(t, f, seq, secret) {
				t.Fatalf("step %d leaked %q: %q", seq, secret, f.stepOutput(t, seq))
			}
		}
	}

	// The failure paths, each in its own job so a failed step does not skip the next (once.go).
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
		runInWork(t, f, t.TempDir(), cloudMessage(conns, c.in))
		wantResults(t, f, protocol.Succeeded, protocol.Failed)
		if !issueWith(f, 2, c.want) {
			t.Fatalf("%v: issues %v", c.in, f.record(2).Issues)
		}
	}

	// A missing CLI fails the step, naming the binary to install. The lookup fails before the step
	// needs a shell, so the emptied PATH is fine and no leading Fake step is used.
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
