// SPDX-License-Identifier: Apache-2.0

package dism

import (
	"strings"
	"testing"
)

func TestDismHelpers(t *testing.T) {
	rows := Table("---- | ----\nName | State\n---- | ----\na  | Enabled\nb | Disabled with Payload Removed\nno bar here\n")
	if len(rows) != 2 || rows[0][0] != "a" || rows[1][1] != "Disabled with Payload Removed" {
		t.Errorf("table = %q", rows)
	}
	if got := dismError("garbage"); !strings.Contains(got, "dism.log") {
		t.Errorf("dismError without an Error line = %q", got)
	}
	if got := Fields("Package Identity : P~1\r\nState : Installed\r\nNo colon\r\n"); got["package identity"] != "P~1" || got["state"] != "Installed" || len(got) != 2 {
		t.Errorf("fields = %q", got)
	}
	for rc, want := range map[int]string{87: "error 87:", 0x800f0954: "error 0x800f0954:", -1: "error 0xffffffff:"} {
		_, _, err := Run(rcSystem(rc), "/Get-Features")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rc %d: err %v, want %q", rc, err, want)
		}
	}
	for _, rc := range []int{3010, 1641} {
		if _, reboot, err := Run(rcSystem(rc), "/Get-Features"); err != nil || !reboot {
			t.Errorf("rc %d: reboot %v err %v", rc, reboot, err)
		}
	}
}

type rcSystem int

func (rcSystem) Elevated() bool                        { return true }
func (s rcSystem) Dism(...string) (string, int, error) { return "Error: 1\n\nboom\n", int(s), nil }
