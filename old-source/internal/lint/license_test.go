// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// licenseFiles are the names a module's licence text is looked up under, in order.
var licenseFiles = []string{"LICENSE", "LICENSE.txt", "LICENSE.md", "COPYING"}

// classifyLicense names the licence in text, or returns "" when it is not one the project
// accepts: MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0 (docs/architecture.md).
func classifyLicense(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	switch {
	case strings.Contains(t, "Apache License") && strings.Contains(t, "Version 2.0"):
		return "Apache-2.0"
	case strings.Contains(t, "Permission is hereby granted, free of charge"):
		return "MIT"
	case strings.Contains(t, "Permission to use, copy, modify, and/or distribute"):
		return "ISC"
	case strings.Contains(t, "Redistribution and use in source and binary forms") &&
		strings.Contains(t, "Neither the name"):
		return "BSD-3-Clause"
	case strings.Contains(t, "Redistribution and use in source and binary forms"):
		return "BSD-2-Clause"
	}
	return ""
}

// TestDependencyLicenses checks every module the packages link (test-only imports excluded):
// its licence must be an accepted one, and NOTICE must name it.
func TestDependencyLicenses(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH; run the tests through scripts/dev.sh")
	}
	root := repoRoot(t)
	cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}", "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	notice, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, dir, ok := strings.Cut(line, " ")
		if !ok || seen[path] {
			continue
		}
		seen[path] = true
		if !bytes.Contains(notice, []byte(path+" ")) {
			t.Errorf("%s: not listed in NOTICE", path)
		}
		var text []byte
		for _, name := range licenseFiles {
			if text, err = os.ReadFile(filepath.Join(dir, name)); err == nil {
				break
			}
		}
		if text == nil {
			t.Errorf("%s: no licence file in %s", path, dir)
			continue
		}
		if classifyLicense(string(text)) == "" {
			t.Errorf("%s: licence is not MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0", path)
		}
	}
}

func TestClassifyLicense(t *testing.T) {
	for text, want := range map[string]string{
		"Apache License\n Version 2.0, January 2004":                                      "Apache-2.0",
		"Permission is hereby granted, free of charge, to any person":                     "MIT",
		"Permission to use, copy, modify, and/or distribute this software":                "ISC",
		"Redistribution and use in source and binary forms ... Neither the name of":       "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without modification": "BSD-2-Clause",
		"GNU GENERAL PUBLIC LICENSE Version 3":                                            "",
	} {
		if got := classifyLicense(text); got != want {
			t.Errorf("classifyLicense(%q) = %q, want %q", text, got, want)
		}
	}
}
