// SPDX-License-Identifier: Apache-2.0

package check

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestPath(t *testing.T) {
	tmp := t.TempDir()
	sep := string(os.PathSeparator)
	if err := Path("path", tmp+sep+"app.conf"); err != nil {
		t.Errorf("a plain path: %v", err)
	}
	bad := []string{"", "app.conf", `.`, `..`, `.\x`, tmp + sep + "a" + sep + ".." + sep + "b", tmp + sep + "." + sep + "b",
		tmp + sep + "CON", tmp + sep + "nul.txt", tmp + sep + "COM1", tmp + sep + "lpt9.log", tmp + sep + "a<b", tmp + sep + "a|b",
		tmp + sep + "a?", tmp + sep + "a*", tmp + sep + `a"b`, tmp + sep + "file.txt:stream", tmp + sep + strings.Repeat("x", 256),
		tmp + sep + "a\nb", `\\.\PhysicalDrive0`, `\\?\C:\Windows`, `//./COM1`}
	if runtime.GOOS == "windows" {
		bad = append(bad, `C:relative`, `\Windows`, `C:\Temp\..\Windows`, `\\server\share\..\x`, `C:\con\x`)
	}
	for _, p := range bad {
		if err := Path("path", p); err == nil || !strings.Contains(err.Error(), "the input path") {
			t.Errorf("Path(%q) = %v, want an error naming the input", p, err)
		}
	}
}

func TestLine(t *testing.T) {
	for _, v := range []string{"a\nb", "a\rb", "a\tb", "\x7f"} {
		if err := Line("name", v); err == nil || !strings.Contains(err.Error(), "the input name") {
			t.Errorf("Line(%q) = %v", v, err)
		}
	}
	if err := Line("name", "MSSQL$SQLEXPRESS x';$(y)`&|%COMSPEC%"); err != nil {
		t.Errorf("printable text: %v", err)
	}
}

func TestAccountCountsCharacters(t *testing.T) {
	if err := Account("name", strings.Repeat("é", 20), 20); err != nil {
		t.Errorf("20 characters (40 bytes) refused: %v", err)
	}
	if Account("name", strings.Repeat("é", 21), 20) == nil {
		t.Error("21 characters accepted")
	}
}
