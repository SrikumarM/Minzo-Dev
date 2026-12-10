// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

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

func TestArtifactNameError(t *testing.T) {
	for _, name := range []string{"drop", "drop.zip", "my artifact", "web_Release-1", "CONSOLE", "COMX", "nul-ish"} {
		if err := ArtifactNameError(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "a*", "a?", `a"b`, "a<b", "a>b", "a|b", "a\tb",
		".hidden", "trailing.", " lead", "trail ", "CON", "nul", "NUL.txt", "com1", "LPT9.log", "conin$",
		strings.Repeat("x", 256), "bad\xffutf8"} {
		if ArtifactNameError(name) == nil {
			t.Errorf("%q: accepted", name)
		}
	}
}

func TestParseHeadersAndSecrets(t *testing.T) {
	hs, err := ParseHeaders("X-Api-Key: k1\r\n\n  X-Tenant :  acme \n")
	if err != nil || len(hs) != 2 || hs[0] != [2]string{"X-Api-Key", "k1"} || hs[1] != [2]string{"X-Tenant", "acme"} {
		t.Fatalf("ParseHeaders = %q, %v", hs, err)
	}
	for _, bad := range []string{"no colon", ": v", "Bad Name: v", "X-A: a\x00b", "Ünicode: v"} {
		if _, err := ParseHeaders(bad); err == nil {
			t.Errorf("ParseHeaders(%q) = nil, want an error", bad)
		}
	}
	got := strings.Join(ConnectionAuth{Headers: "X-Api-Key: k1"}.Secrets(), ",")
	if !strings.Contains(got, "k1") {
		t.Fatalf("Secrets = %q, want the header value", got)
	}
}
