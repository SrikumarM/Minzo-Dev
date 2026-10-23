// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// npmLicenses are the licence ids the project accepts (docs/architecture.md).
var npmLicenses = map[string]bool{"MIT": true, "ISC": true, "Apache-2.0": true, "BSD-2-Clause": true, "BSD-3-Clause": true}

// npmBuildOnly names the build-only packages that may carry one other licence, and that licence
// (ADR 0024): they run only inside the build image and leave nothing in web/dist.
func npmBuildOnly(name string) string {
	switch {
	case name == "lightningcss" || strings.HasPrefix(name, "lightningcss-"):
		return "MPL-2.0"
	case name == "tslib":
		return "0BSD"
	}
	return ""
}

// npmLicenseProblems checks root/web/package-lock.json against root/NOTICE: every package's
// licence must be an accepted one (an OR expression passes when one side is), OFL-1.1 for a font
// under @fontsource-variable/, or the licence npmBuildOnly grants a build-only package; and every
// package bundled into the SPA (one without "dev": true) must be named in NOTICE.
func npmLicenseProblems(root string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "web", "package-lock.json"))
	if err != nil {
		return nil, err
	}
	notice, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]struct {
			License string `json:"license"`
			Dev     bool   `json:"dev"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("web/package-lock.json: %w", err)
	}
	var problems []string
	for key, p := range lock.Packages {
		if key == "" { // the SPA itself
			continue
		}
		name := key[strings.LastIndex(key, "node_modules/")+len("node_modules/"):]
		ok := false
		for _, id := range strings.Split(strings.Trim(p.License, "()"), " OR ") {
			id = strings.TrimSpace(id)
			ok = ok || npmLicenses[id] ||
				(id == "OFL-1.1" && strings.HasPrefix(name, "@fontsource-variable/")) ||
				(p.Dev && id != "" && id == npmBuildOnly(name))
		}
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: licence %q is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0", name, p.License))
		}
		if !p.Dev && !bytes.Contains(notice, []byte("- "+name+" ")) {
			problems = append(problems, name+": bundled into the SPA but not listed in NOTICE")
		}
	}
	sort.Strings(problems)
	return problems, nil
}

func TestNPMLicenses(t *testing.T) {
	problems, err := npmLicenseProblems(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// writeNPMFixture writes a NOTICE and, unless lock is empty, a web/package-lock.json under a
// new directory, and returns it.
func writeNPMFixture(t *testing.T, lock, notice string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "NOTICE"), []byte(notice), 0o644); err != nil {
		t.Fatal(err)
	}
	if lock != "" {
		if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "web", "package-lock.json"), []byte(lock), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestNPMLicenseProblems(t *testing.T) {
	const notice = "- react (MIT)\n- left (MIT OR GPL-3.0)\n- gpl (GPL-3.0)\n" +
		"- @fontsource-variable/archivo (OFL-1.1)\n- somefont (OFL-1.1)\n- @fontsource-variable/x (MPL-2.0)\n" +
		"- lightningcss (MPL-2.0)\n- tslib (0BSD)\n"
	tests := []struct {
		name, packages string
		want           []string
	}{
		{"allowed and listed", `"": {"license": "Apache-2.0"}, "node_modules/react": {"license": "MIT"}`, nil},
		{"GPL", `"node_modules/gpl": {"license": "GPL-3.0"}`,
			[]string{`gpl: licence "GPL-3.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"OR with one allowed side", `"node_modules/left": {"license": "(MIT OR GPL-3.0)"}`, nil},
		{"bundled, not in NOTICE", `"node_modules/react-dom": {"license": "MIT"}`,
			[]string{"react-dom: bundled into the SPA but not listed in NOTICE"}},
		{"dev-only, not in NOTICE", `"node_modules/esbuild": {"license": "MIT", "dev": true}`, nil},
		{"nested package", `"node_modules/a/node_modules/react": {"license": "MIT"}`, nil},
		{"build-only lightningcss", `"node_modules/lightningcss": {"license": "MPL-2.0", "dev": true}`, nil},
		{"build-only lightningcss platform package", `"node_modules/lightningcss-linux-x64-gnu": {"license": "MPL-2.0", "dev": true}`, nil},
		{"shipped lightningcss", `"node_modules/lightningcss": {"license": "MPL-2.0"}`,
			[]string{`lightningcss: licence "MPL-2.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"MPL-2.0 under another name", `"node_modules/other": {"license": "MPL-2.0", "dev": true}`,
			[]string{`other: licence "MPL-2.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"OFL-1.1 font package", `"node_modules/@fontsource-variable/archivo": {"license": "OFL-1.1"}`, nil},
		{"OFL-1.1 outside the font scope", `"node_modules/somefont": {"license": "OFL-1.1"}`,
			[]string{`somefont: licence "OFL-1.1" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"another licence inside the font scope", `"node_modules/@fontsource-variable/x": {"license": "MPL-2.0"}`,
			[]string{`@fontsource-variable/x: licence "MPL-2.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"build-only nested tslib", `"node_modules/a/node_modules/tslib": {"license": "0BSD", "dev": true}`, nil},
		{"build-only lightningcss with the wrong licence", `"node_modules/lightningcss": {"license": "GPL-3.0", "dev": true}`,
			[]string{`lightningcss: licence "GPL-3.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"build-only tslib with the wrong licence", `"node_modules/tslib": {"license": "MPL-2.0", "dev": true}`,
			[]string{`tslib: licence "MPL-2.0" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
		{"shipped tslib", `"node_modules/tslib": {"license": "0BSD"}`,
			[]string{`tslib: licence "0BSD" is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0`}},
	}
	for _, tt := range tests {
		root := writeNPMFixture(t, `{"packages": {`+tt.packages+`}}`, notice)
		got, err := npmLicenseProblems(root)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
			t.Errorf("%s: problems = %q, want %q", tt.name, got, tt.want)
		}
	}
	if _, err := npmLicenseProblems(writeNPMFixture(t, "", notice)); err == nil {
		t.Error("a missing web/package-lock.json must fail the lint")
	}
}
