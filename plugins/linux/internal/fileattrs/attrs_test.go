// SPDX-License-Identifier: Apache-2.0

package fileattrs

import "testing"

func TestParseMode(t *testing.T) {
	for _, c := range []struct {
		in       string
		cur, out uint32
		dir      bool
	}{
		{"0644", 0o777, 0o644, false}, {"4755", 0, 0o4755, false}, {"u+x", 0o644, 0o744, false},
		{"u=rw,g=r,o=", 0o777, 0o640, false}, {"a+X", 0o644, 0o644, false}, {"a+X", 0o644, 0o755, true},
		{"a+X", 0o744, 0o755, false}, {"g=u", 0o640, 0o660, false}, {"u+s,g+s", 0o755, 0o6755, false},
		{"+t", 0o777, 0o1777, true}, {"go-rwx", 0o755, 0o700, false}, {"u+rw-x", 0o700, 0o600, false},
		{"=r", 0o4777, 0o444, false}, {"o+t", 0o755, 0o1755, true},
	} {
		m, err := ParseMode("mode", c.in, false)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if got := Octal(m.Apply(ToMode(c.cur), c.dir, 0)); got != c.out {
			t.Errorf("%s on %04o: %04o, want %04o", c.in, c.cur, got, c.out)
		}
	}
	for _, bad := range []string{"8", "0999", "77777", "u", "u+q", "z+x", "u+x,", ",", "u+x;g", "preserve", "-1", "u+rwxo"} {
		if _, err := ParseMode("mode", bad, false); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseFlags(t *testing.T) {
	for _, c := range []struct {
		in       string
		cur, out uint32
	}{
		{"+i", 0x80000, 0x80010}, {"-i", 0x80010, 0x80000}, {"=A", 0x80030, 0x80080}, {"ad", 0, 0x60},
	} {
		f, err := parseFlags(c.in)
		if err != nil || f.apply(c.cur) != c.out {
			t.Errorf("%s on %x: %v %v", c.in, c.cur, f, err)
		}
	}
	for _, bad := range []string{"+", "-", "+q", "i-a", "+ i"} {
		if _, err := parseFlags(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
