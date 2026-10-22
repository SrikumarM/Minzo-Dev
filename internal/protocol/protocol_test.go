// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestIssueJSON: an issue without a source marshals as before M8; one with a source carries it.
func TestIssueJSON(t *testing.T) {
	for _, c := range []struct {
		is   Issue
		want string
	}{
		{Issue{Type: "error", Message: "boom"}, `{"type":"error","message":"boom"}`},
		{Issue{Type: "warning", Code: "X", Message: "m"}, `{"type":"warning","code":"X","message":"m"}`},
		{Issue{Type: "error", Message: "m", SourcePath: "a.ps1", LineNumber: 11},
			`{"type":"error","message":"m","sourcePath":"a.ps1","lineNumber":11}`},
	} {
		if b, err := json.Marshal(c.is); err != nil || string(b) != c.want {
			t.Errorf("%+v: %s, %v; want %s", c.is, b, err, c.want)
		}
	}
}

// TestServerIssueCodes covers KTD17: the agent may set OutputsDropped itself.
func TestServerIssueCodes(t *testing.T) {
	if slices.Contains(ServerIssueCodes, IssueOutputsDropped) || !slices.Contains(ServerIssueCodes, IssueAgentDisabled) {
		t.Fatalf("server issue codes %v", ServerIssueCodes)
	}
}
