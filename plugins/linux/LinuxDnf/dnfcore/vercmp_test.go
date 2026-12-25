// SPDX-License-Identifier: Apache-2.0

package dnfcore

import "testing"

func TestVercmp(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0}, {"1.0", "1.1", -1}, {"1.10", "1.9", 1}, {"1.010", "1.10", 0}, {"2", "10", -1},
		{"1.0a", "1.0", 1}, {"1.0", "1.0a", -1}, {"1.0a", "1.0b", -1}, {"a", "1", -1}, {"1", "a", 1},
		{"1.0~rc1", "1.0", -1}, {"1.0~rc1", "1.0~rc2", -1}, {"1.0~~", "1.0~", -1}, {"1.0", "1.0~rc1", 1},
		{"1.0^git1", "1.0", 1}, {"1.0^git1", "1.0.1", -1}, {"1.0^", "1.0^", 0}, {"1.0", "1.0^x", -1},
		{"1.0-", "1.0", 0}, {"1_0", "1.0", 0}, {"8.6.0", "8.10.0", -1}, {"fc41", "fc40", 1}, {"1.fc41", "1.el9", 1},
		{"1é", "1", 0},
	} {
		if got := vercmp(tt.a, tt.b); got != tt.want {
			t.Errorf("vercmp(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
		if got := vercmp(tt.b, tt.a); got != -tt.want {
			t.Errorf("vercmp(%q, %q) = %d, want %d", tt.b, tt.a, got, -tt.want)
		}
	}
}

func TestCompareEVR(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1:1.0-1", "2.0-1", 1}, {"0:1.0-1", "1.0-1", 0}, {"1.0-1", "1.0-2", -1}, {"1.0", "1.0-9", 0}, {"8.6.0-1.fc41", "8.2.0", 1},
	} {
		a, ok1 := parseEVR(tt.a)
		b, ok2 := parseEVR(tt.b)
		if !ok1 || !ok2 {
			t.Fatalf("parseEVR(%q, %q) failed", tt.a, tt.b)
		}
		if got := compareEVR(a, b); got != tt.want {
			t.Errorf("compareEVR(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
	for _, bad := range []string{"", "x:1.0", "-1:1.0", "1:"} {
		if _, ok := parseEVR(bad); ok {
			t.Errorf("parseEVR(%q) passed", bad)
		}
	}
}

func TestSplits(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"curl-8.6.0", "curl=8.6.0"},
		{"curl-8.6.0-1.fc41.x86_64", "curl-8.6.0=1.fc41 curl=8.6.0-1.fc41"},
		{"python3-libs", ""},
		{"python3-libs-3.12.1-1", "python3-libs-3.12.1=1 python3-libs=3.12.1-1"},
		{"foo-2:1.0-1", "foo-2:1.0=1 foo=2:1.0-1"},
		{"curl", ""},
	} {
		got := ""
		for _, s := range splits(tt.in) {
			if got != "" {
				got += " "
			}
			got += s[0] + "=" + s[1]
		}
		if got != tt.want {
			t.Errorf("splits(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func FuzzVercmp(f *testing.F) {
	f.Add("1.0~rc1", "1.0^git")
	f.Add("1.010a", "1.10")
	f.Fuzz(func(t *testing.T, a, b string) {
		x, y := vercmp(a, b), vercmp(b, a)
		if x != -y || vercmp(a, a) != 0 {
			t.Fatalf("vercmp(%q, %q) = %d but vercmp(%q, %q) = %d", a, b, x, b, a, y)
		}
	})
}
