// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// TestJobConnections covers R25 to R27 and AE7: a step reads the connection its input names, and
// its password and the base64 of username:password leave the agent masked; a job that did not
// receive the connection, as a fork run's, fails the step naming it.
func TestJobConnections(t *testing.T) {
	taskRunners["Conn@1"] = func(_ context.Context, s *stepRun) (string, error) {
		c, err := s.connection("containerRegistry", "registry")
		if err != nil {
			return "", err
		}
		s.onLine(c.URL+" "+c.Auth.Password+" "+base64.StdEncoding.EncodeToString([]byte(c.Auth.Username+":"+c.Auth.Password)), false)
		return protocol.Succeeded, nil
	}
	t.Cleanup(func() { delete(taskRunners, "Conn@1") })
	msg := func(conns map[string]protocol.Connection) map[string]any {
		s := fakeStep(map[string]string{"containerRegistry": "acr"})
		s["task"] = map[string]string{"name": "Conn", "version": "1.0.0"}
		m := fakeMessage(s)
		m["connections"] = conns
		return m
	}

	f := &fakeReports{}
	req := runJob(t, f, msg(map[string]protocol.Connection{"acr": {Kind: "registry", URL: "https://acr.example",
		Auth: protocol.ConnectionAuth{Username: "puller", Password: "registry-pass"}}}))
	if got := f.stepOutput(t, 1); req.Result != protocol.Succeeded || !slices.Equal(got, []string{"https://acr.example *** ***"}) {
		t.Fatalf("job %s, lines %q", req.Result, got)
	}

	f = &fakeReports{}
	req = runJob(t, f, msg(map[string]protocol.Connection{}))
	want := "error: input 'containerRegistry': this job did not receive registry connection 'acr' (a run from a fork receives no connections)"
	if got := issueTexts(f.record(1).Issues); req.Result != protocol.Failed || !slices.Equal(got, []string{want}) {
		t.Fatalf("job %s, issues %q", req.Result, got)
	}
}
