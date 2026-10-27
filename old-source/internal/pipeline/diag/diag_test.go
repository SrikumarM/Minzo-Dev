// SPDX-License-Identifier: Apache-2.0

package diag

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestListDedupesAndCaps(t *testing.T) {
	var l List
	p := Pos{File: "pipeline.yml", Line: 3, Col: 5}
	l.Errorf(p, "unknown key '%s'", "dependOn")
	l.Errorf(p, "unknown key '%s'", "dependOn")
	l.Warnf(p, "uses is ignored")
	if got := len(l.Items()); got != 2 {
		t.Fatalf("got %d diagnostics, want 2 after dedupe", got)
	}
	for i := 0; i < 2*MaxReported; i++ {
		l.Errorf(Pos{File: "a.yml", Line: i + 1, Col: 1}, "bad")
	}
	if got := len(l.Items()); got != MaxReported || !l.Full() {
		t.Fatalf("got %d diagnostics (full=%v), want exactly %d", got, l.Full(), MaxReported)
	}
	if !l.HasErrors() {
		t.Fatal("HasErrors() = false")
	}
}

func TestWarningsAloneAreNotErrors(t *testing.T) {
	var l List
	for i := 0; i < MaxReported; i++ {
		l.Warnf(Pos{File: "pipeline.yml", Line: i + 1, Col: 1}, "uses is ignored")
	}
	if l.HasErrors() {
		t.Fatal("a warning must not count as an error")
	}
	l.Errorf(Pos{File: "pipeline.yml", Line: 1000, Col: 1}, "bad")
	if !l.HasErrors() || !l.Full() {
		t.Fatal("an error dropped by the cap must still fail the compile")
	}
}

func TestDiagnosticFormats(t *testing.T) {
	d := Diagnostic{Severity: Error, Pos: Pos{File: "stages/deploy-iis.yml@templates", Line: 14, Col: 7}, Message: "unknown key 'dependOn'"}
	if got, want := d.String(), "stages/deploy-iis.yml@templates:14:7: unknown key 'dependOn'"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"severity":"error","file":"stages/deploy-iis.yml@templates","line":14,"col":7,"message":"unknown key 'dependOn'"}`
	if string(b) != want {
		t.Fatalf("JSON = %s, want %s", b, want)
	}
	w := Diagnostic{Severity: Warning, Pos: Pos{File: "p.yml", Line: 1, Col: 2}, Message: "m"}
	if got := fmt.Sprint(w); got != "p.yml:1:2: warning: m" {
		t.Fatalf("warning String() = %q", got)
	}
}
