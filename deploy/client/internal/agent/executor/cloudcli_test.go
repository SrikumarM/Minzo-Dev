// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// cloudCliMsg is a job whose steps are CloudCli@1 against the given input maps, after a Fake step
// that prints the working directories. It reuses the stateful fake CLIs of cloudcommand_test.go.
func cloudCliMsg(conns map[string]protocol.Connection, steps ...map[string]string) map[string]any {
	ss := []map[string]any{workStep("true")}
	for _, in := range steps {
		ss = append(ss, installStep("CloudCli", in))
	}
	m := fakeMessage(ss...)
	m["connections"] = conns
	return m
}

// TestCloudCli covers CloudCli@1: it signs the CLI in like CloudCommand@1, then runs a script that
// uses the signed-in CLI; useGlobalConfig skips the sign-in; exposeCredentials decides whether the
// raw credentials reach the script; and the failure paths.
func TestCloudCli(t *testing.T) {
	newFakeTask(t)
	fakeTools(t, map[string]string{"aws": fakeAws, "az": fakeAz, "oci": fakeOci})
	conns := cloudConns()

	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCliMsg(conns,
		// A bash script that calls the signed-in aws CLI; the private credentials file makes it work.
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": "aws s3 ls"},
		// Azure: the script's az command works only because `az login` ran first.
		map[string]string{"cloudConnection": "az1", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": "az group list"},
		// exposeCredentials gives the script the raw key.
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "exposeCredentials": "true", "inlineScript": `echo "EXPOSED=$AWS_ACCESS_KEY_ID"`},
		// Without it the raw key is absent.
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": `echo "EXPOSED=$AWS_ACCESS_KEY_ID"`},
		// useGlobalConfig signs in nothing: no private credentials file is written.
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "useGlobalConfig": "true", "inlineScript": `echo "CREDFILE=$AWS_SHARED_CREDENTIALS_FILE"`},
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)

	if !hasLine(t, f, 2, "AWSKEY=yes") {
		t.Fatalf("aws sign-in not used by the script: %q", f.stepOutput(t, 2))
	}
	if !hasLine(t, f, 3, "##[command]") || !hasLine(t, f, 3, "az login --service-principal") {
		t.Fatalf("azure not signed in before the script: %q", f.stepOutput(t, 3))
	}
	if !hasLine(t, f, 4, "EXPOSED=AKIA123") {
		t.Fatalf("exposeCredentials did not set the key: %q", f.stepOutput(t, 4))
	}
	if hasLine(t, f, 5, "EXPOSED=AKIA123") {
		t.Fatalf("the key leaked into the script without exposeCredentials: %q", f.stepOutput(t, 5))
	}
	if !hasLine(t, f, 6, "CREDFILE=") || hasLine(t, f, 6, "CREDFILE=/") {
		t.Fatalf("useGlobalConfig still wrote a private credentials file: %q", f.stepOutput(t, 6))
	}
	for seq := 2; seq <= 6; seq++ {
		for _, secret := range []string{"aws-s3cret", "az-s3cret"} {
			if hasLine(t, f, seq, secret) {
				t.Fatalf("step %d leaked %q: %q", seq, secret, f.stepOutput(t, seq))
			}
		}
	}

	// exposeCredentials would give the script the base user's keys instead of the connection's role.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCliMsg(conns,
		map[string]string{"cloudConnection": "awsrole1", "scriptType": "bash", "scriptLocation": "inlineScript", "exposeCredentials": "true", "inlineScript": "true"}))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "assumes a role") {
		t.Fatalf("role issues %v", f.record(2).Issues)
	}

	// A script's non-zero exit and a stderr write with failOnStandardError each fail the step.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCliMsg(conns,
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": "exit 2"}))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "exited with code 2") {
		t.Fatalf("exit-code issues %v", f.record(2).Issues)
	}

	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCliMsg(conns,
		map[string]string{"cloudConnection": "aws1", "scriptType": "bash", "scriptLocation": "inlineScript", "failOnStandardError": "true", "inlineScript": "echo oops >&2"}))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if !issueWith(f, 2, "wrote to stderr") {
		t.Fatalf("stderr issues %v", f.record(2).Issues)
	}

	// A failed `az login` fails the step before the script runs.
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), cloudCliMsg(conns,
		map[string]string{"cloudConnection": "azbad", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": "echo should-not-run"}))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if hasLine(t, f, 2, "should-not-run") {
		t.Fatal("the script ran after a failed sign-in")
	}

	// A missing CLI fails the step, naming the binary.
	t.Setenv("PATH", t.TempDir())
	f = &fakeReports{}
	m := fakeMessage(installStep("CloudCli", map[string]string{"cloudConnection": "az1", "scriptType": "bash", "scriptLocation": "inlineScript", "inlineScript": "true"}))
	m["connections"] = conns
	runInWork(t, f, t.TempDir(), m)
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "az is not on the agent's PATH") {
		t.Fatalf("missing-binary issues %v", f.record(1).Issues)
	}
}
