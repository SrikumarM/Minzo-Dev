// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"strings"
	"testing"
)

// TestParseAgentFileName covers the five accepted names and the inputs that must never become an
// object key or a row: a dot segment, a percent escape, a path separator, and the name that
// parses two ways under a version grammar that allows a dot in the suffix (ADR 0058).
func TestParseAgentFileName(t *testing.T) {
	for _, c := range []struct{ name, version, kind, os, arch string }{
		{"minzo-client-linux-amd64-1.4.0", "1.4.0", "binary", "linux", "amd64"},
		{"minzo-client-linux-amd64-2", "2", "binary", "linux", "amd64"},
		{"minzo-client-linux-amd64-1.2.3.4", "1.2.3.4", "binary", "linux", "amd64"},
		{"minzo-client-linux-amd64-1.4.0-rc1", "1.4.0-rc1", "binary", "linux", "amd64"},
		{"minzo-client-windows-amd64-1.4.0.exe", "1.4.0", "binary", "windows", "amd64"},
		{"minzo-client-linux-amd64-1.4.0.tar.gz", "1.4.0", "package", "linux", "amd64"},
		{"install-agent-1.4.0.sh", "1.4.0", "script", "linux", ""},
		{"install-agent-1.4.0.ps1", "1.4.0", "script", "windows", ""},
	} {
		f, v, err := parseAgentFileName(c.name)
		if err != nil {
			t.Errorf("parseAgentFileName(%q) = %v", c.name, err)
			continue
		}
		if v != c.version || f.kind != c.kind || f.os != c.os || f.arch != c.arch {
			t.Errorf("parseAgentFileName(%q) = %q %s %s/%s; want %q %s %s/%s",
				c.name, v, f.kind, f.os, f.arch, c.version, c.kind, c.os, c.arch)
		}
	}
	for _, name := range []string{
		"",
		"..",
		"minzo-client-linux-amd64-..",
		"minzo-client-linux-amd64-1.4.0/..",
		"minzo-client-linux-amd64-%2e%2e",
		"minzo-client-linux-amd64-1%2e4%2e0",
		"minzo-client-linux-amd64-1.4.0%00",
		"minzo-client-linux-amd64-1.4.0/evil",
		"../minzo-client-linux-amd64-1.4.0",
		`minzo-client-linux-amd64-1.4.0\evil`,
		// Two readings with a dot allowed in the suffix: version 1.4.0-rc.1 of the package, or
		// version 1.4.0-rc.1.tar.gz of the bare binary. Neither is accepted.
		"minzo-client-linux-amd64-1.4.0-rc.1.tar.gz",
		"minzo-client-linux-amd64-1.4.0-rc.1",
		"minzo-client-linux-amd64",             // the unversioned name is not an upload
		"minzo-client-linux-amd64-",            // no version
		"minzo-client-linux-amd64-v1.4.0",      // the grammar has no v prefix
		"minzo-client-linux-amd64-1.4.0.deb",   // not one of the five
		"minzo-client-darwin-arm64-1.4.0",      // no centrally published build
		"minzo-client-linux-amd64-1.4.0.exe",   // the Linux binary is not an exe
		"minzo-client-windows-amd64-1.4.0",     // the Windows binary needs its .exe
		"install-agent-1.4.0.sh.sh",            //
		"install-agent-1.4.0.bat",              //
		"minzo-client-linux-amd64-1.2.3.4.5",   // five numbers
		"minzo-client-linux-amd64-1.4.0-rc1-2", // two suffixes
		"minzo-client-linux-amd64-" + strings.Repeat("1", versionMax+1),
	} {
		if f, v, err := parseAgentFileName(name); err == nil {
			t.Errorf("parseAgentFileName(%q) was accepted as %s version %q", name, f.kind, v)
		}
	}
}

// TestCheckAgentFileBytes covers the magic bytes: the name says what the file must be, and a file
// of the wrong kind under a right name is refused.
func TestCheckAgentFileBytes(t *testing.T) {
	file := func(name string) versionedFile {
		f, _, err := parseAgentFileName(name)
		if err != nil {
			t.Fatalf("parseAgentFileName(%q) = %v", name, err)
		}
		return f
	}
	for _, c := range []struct {
		name, body string
		ok         bool
	}{
		{"minzo-client-linux-amd64-1.4.0", "\x7fELF\x02\x01", true},
		{"minzo-client-linux-amd64-1.4.0", "MZ\x90\x00", false}, // a Windows exe under the Linux name
		{"minzo-client-linux-amd64-1.4.0", "#!/bin/sh\n", false},
		{"minzo-client-linux-amd64-1.4.0", "", false},
		{"minzo-client-windows-amd64-1.4.0.exe", "MZ\x90\x00", true},
		{"minzo-client-windows-amd64-1.4.0.exe", "\x7fELF", false}, // an ELF binary under the exe name
		{"minzo-client-linux-amd64-1.4.0.tar.gz", "\x1f\x8b\x08\x00", true},
		{"minzo-client-linux-amd64-1.4.0.tar.gz", "\x7fELF", false}, // the bare binary under the package name
		{"install-agent-1.4.0.sh", "#!/bin/sh\necho hello\n", true},
		{"install-agent-1.4.0.sh", "\xff\xfe not utf-8", false},
		{"install-agent-1.4.0.ps1", "Write-Host 'hi'\n", true},
		{"install-agent-1.4.0.ps1", strings.Repeat("a", scriptMax+1), false}, // too big to check whole
	} {
		br := bufio.NewReaderSize(strings.NewReader(c.body), scriptMax+1)
		err := checkAgentFileBytes(file(c.name), br)
		if (err == nil) != c.ok {
			t.Errorf("checkAgentFileBytes(%s, %q) = %v, want ok=%v", c.name, head(c.body), err, c.ok)
		}
	}
}

func head(s string) string {
	if len(s) > 12 {
		return s[:12] + "..."
	}
	return s
}
