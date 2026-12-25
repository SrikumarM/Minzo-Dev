// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/diag"
)

// TestWinRMEndpointInputs: with winrmEndpoint, the WinRM tasks need no machine list and no
// account; without it they still do.
func TestWinRMEndpointInputs(t *testing.T) {
	c := load(t)
	for _, tt := range []struct {
		task string
		in   map[string]string
		want string // a problem the check reports, or "" for none
	}{
		{"RemotePowerShell", map[string]string{"winrmEndpoint": "app03"}, ""},
		{"RemotePowerShell", map[string]string{}, "needs input 'Machines' when winrmEndpoint is empty"},
		{"RemoteWindowsFileCopy", map[string]string{"winrmEndpoint": "app03", "SourcePath": "drop", "TargetPath": `D:\site`}, ""},
		{"RemoteWindowsFileCopy", map[string]string{"MachineNames": "web01", "SourcePath": "drop", "TargetPath": `D:\site`},
			"needs input 'AdminUserName' when winrmEndpoint is empty"},
	} {
		task := c.find(tt.task, 1)
		if task == nil {
			t.Fatalf("%s@1 is not in the catalogue", tt.task)
		}
		var in []InputValue
		for k, v := range tt.in {
			in = append(in, InputValue{Name: k, Value: v})
		}
		var l diag.List
		task.CheckInputs(in, diag.Pos{Line: 1, Col: 1}, nil, &l)
		var got string
		for _, d := range l.Items() {
			got += d.String() + "\n"
		}
		if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%s %v: problems %q, want %q", tt.task, tt.in, got, tt.want)
		}
	}
}
