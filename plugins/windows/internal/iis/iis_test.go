// SPDX-License-Identifier: Apache-2.0

package iis

import (
	"strings"
	"testing"
)

func TestPhysicalPath(t *testing.T) {
	good := map[string]string{`C:\inetpub\api`: `C:\inetpub\api`, `C:\inetpub\api\`: `C:\inetpub\api`, `C:\`: `C:\`, `c:/web/x`: `c:\web\x`,
		`\\srv\share`: `\\srv\share`, `\\srv\share\dir\`: `\\srv\share\dir`, `%SystemDrive%\inetpub\wwwroot`: `%SystemDrive%\inetpub\wwwroot`,
		`%ProgramFiles(x86)%\app`: `%ProgramFiles(x86)%\app`}
	for in, want := range good {
		if got, err := PhysicalPath("physicalPath", in); err != nil || got != want {
			t.Errorf("PhysicalPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "api", `\api`, `C:api`, `C:\a\..\b`, `C:\a\.\b`, `C:\a\CON`, `C:\nul.txt`, `C:\a<b`, `C:\a|b`, `C:\a?`, `C:\a*`,
		`C:\a:b`, `\\.\PhysicalDrive0`, `\\?\C:\x`, `\\srv`, `%x`, `%%\x`, "C:\\a\nb", `C:\` + strings.Repeat("x", 300), `..\x`} {
		if _, err := PhysicalPath("physicalPath", in); err == nil || !strings.Contains(err.Error(), "the input physicalPath") {
			t.Errorf("PhysicalPath(%q) = %v, want an error naming the input", in, err)
		}
	}
}

func TestVirtualPath(t *testing.T) {
	for in, want := range map[string]string{"api": "/api", "/api": "/api", "api/": "/api", "shop/api": "/shop/api", "My App": "/My App", "v1.2_x~y": "/v1.2_x~y"} {
		if got, err := VirtualPath("name", in); err != nil || got != want {
			t.Errorf("VirtualPath(%q) = %q, %v", in, got, err)
		}
	}
}

func TestSamePath(t *testing.T) {
	if !SamePath(`C:\A\b\`, `c:/a/B`) || SamePath("", "") || SamePath(`C:\a`, `C:\ab`) || !SamePath(`C:\`, `c:\`) {
		t.Fatal("SamePath")
	}
}
