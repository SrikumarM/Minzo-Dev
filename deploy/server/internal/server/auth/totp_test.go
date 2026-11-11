// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"testing"
	"time"
)

func TestResyncTOTP(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	n := now.Unix() / 30
	at := func(d int64) string { return totpAt(secret, n+d) }
	// Drift found either way, up to the window's edge.
	for _, d := range []int64{-ResyncWindow, -7, 0, 3, ResyncWindow} {
		off, first, second, ok := ResyncTOTP(secret, at(d-1), at(d), now)
		if !ok || off != d || first != n+d-1 || second != n+d {
			t.Fatalf("drift %d: %d %d %d %v", d, off, first, second, ok)
		}
		// Normal checks then follow the device: its next code is in the window.
		if CheckTOTP(secret, at(d+1), now, off) != n+d+1 {
			t.Fatalf("drift %d: check with offset", d)
		}
	}
	refused := map[string][2]string{
		"outside the window": {at(ResyncWindow), at(ResyncWindow + 1)},
		"not consecutive":    {at(4), at(6)},
		"reversed":           {at(5), at(4)},
		"same code twice":    {at(4), at(4)},
		"wrong code":         {at(4), "000000"},
		"short":              {at(4)[:5], at(5)},
		"recovery code":      {"aaaa-bbbb-cccc-dddd", at(5)},
	}
	for name, p := range refused {
		if _, _, _, ok := ResyncTOTP(secret, p[0], p[1], now); ok {
			t.Errorf("%s accepted", name)
		}
	}
}
