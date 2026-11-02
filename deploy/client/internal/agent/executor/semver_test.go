// SPDX-License-Identifier: Apache-2.0

package executor

import "testing"

func TestNewestMatch(t *testing.T) {
	vs := []string{"3.10.14", "3.11.9", "3.12.4", "3.12.6", "3.13.0-rc.2", "v22.11.0", "22.12.0", "20.18.1", "6.12.1", "6.13.0-preview.1"}
	for _, c := range []struct {
		spec string
		pre  bool
		want string
	}{
		{"3.12", false, "3.12.6"},
		{"3.12.x", false, "3.12.6"},
		{"3.12.4", false, "3.12.4"},
		{">=3.10 <3.12", false, "3.11.9"},
		{"3.x", false, "3.12.6"},
		{"3.x", true, "3.13.0-rc.2"},
		{"3.13", false, ""},
		{"3.13.0-rc.2", false, "3.13.0-rc.2"},
		{">=3.13.0-0 <3.14", false, "3.13.0-rc.2"},
		{"22.x", false, "22.12.0"},
		{"^22.11.0", false, "22.12.0"},
		{"~22.11", false, "v22.11.0"},
		{"20.x || 6.12.x", false, "20.18.1"},
		{"6", false, "6.12.1"},
		{"", false, "22.12.0"},
		{"*", false, "22.12.0"},
		{">22.12", false, ""},
		{"<=3.11", false, "3.11.9"},
		{"lts/*", false, ""},
	} {
		if got := newestMatch(c.spec, vs, c.pre); got != c.want {
			t.Errorf("newestMatch(%q, pre=%v) = %q, want %q", c.spec, c.pre, got, c.want)
		}
	}
}

func TestSemverCompare(t *testing.T) {
	order := []string{"1.0.0-0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.10.0"}
	for i := 1; i < len(order); i++ {
		a, _, _ := parseSemver(order[i-1])
		b, _, _ := parseSemver(order[i])
		if a.compare(b) >= 0 || b.compare(a) <= 0 {
			t.Errorf("%s is not before %s", order[i-1], order[i])
		}
	}
}

func TestRollForward(t *testing.T) {
	want, _, _ := parseSemver("8.0.300")
	vs := map[string]bool{"8.0.300": true, "8.0.307": true, "8.0.404": true, "8.1.100": true, "9.0.100": true}
	for _, c := range []struct {
		policy string
		ok     []string
	}{
		{"disable", []string{"8.0.300"}},
		{"", []string{"8.0.300", "8.0.307"}},
		{"latestFeature", []string{"8.0.300", "8.0.307", "8.0.404"}},
		{"minor", []string{"8.0.300", "8.0.307", "8.0.404", "8.1.100"}},
		{"latestMajor", []string{"8.0.300", "8.0.307", "8.0.404", "8.1.100", "9.0.100"}},
	} {
		same, _, err := rollForward(c.policy, want)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for v := range vs {
			sv, _, _ := parseSemver(v)
			if same(sv) {
				n++
			}
		}
		if n != len(c.ok) {
			t.Errorf("%q allows %d, want %v", c.policy, n, c.ok)
		}
	}
	if _, _, err := rollForward("sideways", want); err == nil {
		t.Error("an unknown policy was accepted")
	}
}
