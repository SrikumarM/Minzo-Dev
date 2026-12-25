// SPDX-License-Identifier: Apache-2.0

package cmdline

import (
	"testing"
	"time"
)

func TestCodePage(t *testing.T) {
	for in, want := range map[string]uint32{"utf-8": 65001, "UTF8": 65001, "utf-16": 1200, "Unicode": 1200, "utf-16be": 1201,
		"windows-1252": 1252, "cp437": 437, "IBM850": 850, "936": 936, "shift_jis": 932, "latin1": 28591, "65001": 65001} {
		if got, err := codePage(in); err != nil || got != want {
			t.Errorf("codePage(%q) = %d, %v, want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"0", "65536", "-1", "+5", "cp", "windows-", "utf-9", "1252;x", "cp 437", "ebcdic"} {
		if got, err := codePage(bad); err == nil {
			t.Errorf("codePage(%q) = %d, want an error", bad, got)
		}
	}
}

func TestDecodeUTF16(t *testing.T) {
	for _, tc := range []struct {
		cp       uint32
		in, want string
	}{
		{cpUTF16LE, "", ""},
		{cpUTF16LE, "a\x00b", "a\uFFFD"},                   // cut in the middle of a unit
		{cpUTF16LE, "=\xd8\x00\xde", "\U0001F600"},         // a surrogate pair
		{cpUTF16BE, "\xfe\xff\xd8=\xde\x00", "\U0001F600"}, // with its byte order mark
	} {
		if got, err := decode(nil, tc.cp, []byte(tc.in)); err != nil || got != tc.want {
			t.Errorf("decode(%d, %q) = %q, %v, want %q", tc.cp, tc.in, got, err, tc.want)
		}
	}
}

func TestWindowsAbs(t *testing.T) {
	for p, want := range map[string]bool{`C:\`: true, `c:/x`: true, `\\server\share`: true, `//server/share`: true,
		`C:`: false, `C:x`: false, `\x`: false, `x\y`: false, `/tmp`: false, `\\`: false, `1:\x`: false, ``: false} {
		if got := WindowsAbs(p); got != want {
			t.Errorf("windowsAbs(%q) = %v", p, got)
		}
	}
}

func TestDelta(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0:00:00.000000", 1500 * time.Millisecond: "0:00:01.500000",
		3*time.Hour + 4*time.Minute + 5*time.Second + 6*time.Microsecond: "3:04:05.000006", -time.Second: "0:00:00.000000"} {
		if got := delta(d); got != want {
			t.Errorf("delta(%v) = %q, want %q", d, got, want)
		}
	}
}
