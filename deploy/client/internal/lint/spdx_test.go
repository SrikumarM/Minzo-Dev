// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"path"
	"strings"
	"testing"
)

const spdxApache = "SPDX-License-Identifier: Apache-2.0"

// needsSPDX reports whether a file at rel must carry the SPDX header. Test fixtures under
// testdata/ are exempt so they can hold any input.
func needsSPDX(rel string) bool {
	if strings.Contains("/"+rel, "/testdata/") {
		return false
	}
	base := path.Base(rel)
	switch path.Ext(base) {
	case ".go", ".sh", ".ps1", ".yml", ".yaml", ".Dockerfile", ".js", ".jsx", ".mjs", ".css", ".html":
		return true
	}
	return base == "Makefile" || base == "Dockerfile"
}

// hasSPDX accepts the header on line 1, or on line 2 after a first line that must come first:
// a shebang, #cloud-config or <powershell>.
func hasSPDX(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := strings.SplitN(string(data), "\n", 3)
	if strings.Contains(lines[0], spdxApache) {
		return true
	}
	first := strings.TrimSpace(lines[0])
	mustBeFirst := strings.HasPrefix(first, "#!") || first == "#cloud-config" || first == "<powershell>"
	return mustBeFirst && len(lines) > 1 && strings.Contains(lines[1], spdxApache)
}

func TestSPDXHeaders(t *testing.T) {
	walkText(t, repoRoot(t), func(rel string, data []byte) {
		if needsSPDX(rel) && !hasSPDX(data) {
			t.Errorf("%s: missing %q on line 1 (or line 2 after a shebang)", rel, spdxApache)
		}
	})
}

func TestHasSPDX(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{"go header", "// " + spdxApache + "\n\npackage x\n", true},
		{"no header", "package x\n", false},
		{"after shebang", "#!/usr/bin/env bash\n# " + spdxApache + "\n", true},
		{"after cloud-config", "#cloud-config\r\n# " + spdxApache + "\r\n", true},
		{"after powershell tag", "<powershell>\n# " + spdxApache + "\n", true},
		{"line 2 after ordinary line", "# title\n# " + spdxApache + "\n", false},
		{"other license", "// SPDX-License-Identifier: GPL-3.0\n", false},
		{"after BOM", "\xef\xbb\xbf# " + spdxApache + "\n", true},
		{"empty file", "", false},
	}
	for _, tt := range tests {
		if got := hasSPDX([]byte(tt.src)); got != tt.want {
			t.Errorf("%s: hasSPDX = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNeedsSPDX(t *testing.T) {
	for rel, want := range map[string]bool{
		"cmd/minzo-client/main.go":                true,
		"scripts/dev.sh":                          true,
		"deploy/user-data.ps1":                    true,
		"examples/hello-world/pipeline.yml":       true,
		"deploy/cloud-init.yaml":                  true,
		"Makefile":                                true,
		"deploy/server.Dockerfile":                true,
		"internal/server/compiler/testdata/a.yml": false,
		"docs/README.md":                          false,
		"go.mod":                                  false,
		"web/src/app.jsx":                         true,
		"web/style.css":                           true,
		"web/index.html":                          true,
		"web/build.mjs":                           true,
		"web/package.json":                        false,
	} {
		if got := needsSPDX(rel); got != want {
			t.Errorf("needsSPDX(%q) = %v, want %v", rel, got, want)
		}
	}
}
