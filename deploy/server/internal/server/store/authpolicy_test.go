// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestAuthDefaultsMatchMigration checks the Go defaults against the column defaults: the two are
// written in two places (ADR 0057), and a mismatch would make a fresh database enforce a policy
// the code does not expect.
func TestAuthDefaultsMatchMigration(t *testing.T) {
	pool := storetest.New(t)
	got, err := store.GetAuthSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if got != store.AuthDefaults {
		t.Errorf("a fresh row is %+v, want %+v", got, store.AuthDefaults)
	}
	if got.Idle() != 12*time.Hour || got.Lifetime() != 7*24*time.Hour {
		t.Errorf("idle %v, lifetime %v: want the values before ADR 0057", got.Idle(), got.Lifetime())
	}
}

// TestCheckAuthSettings covers the floors. They are the point of the feature: each number replaced
// a constant nobody could weaken, so none may be switched off or widened without limit.
func TestCheckAuthSettings(t *testing.T) {
	if err := store.CheckAuthSettings(store.AuthDefaults); err != nil {
		t.Fatalf("the defaults are refused: %v", err)
	}
	if err := store.CheckAuthSettings(store.AuthSettings{}); err == nil {
		t.Error("the zero value is accepted")
	}
	for _, r := range store.AuthRanges {
		for _, bad := range []int{r.Min - 1, r.Max + 1, 0, -1} {
			st := store.AuthDefaults
			*r.Field(&st) = bad
			err := store.CheckAuthSettings(st)
			if err == nil {
				t.Errorf("%s = %d is accepted", r.Key, bad)
				continue
			}
			if !strings.Contains(err.Error(), r.Key) {
				t.Errorf("%s = %d: %v does not name the key", r.Key, bad, err)
			}
		}
		for _, ok := range []int{r.Min, r.Max} {
			st := store.AuthDefaults
			*r.Field(&st) = ok
			// tokenMaxDays below the default makes the pair invalid, which is its own rule.
			if r.Key == "tokenMaxDays" && ok < st.TokenDefaultDays {
				st.TokenDefaultDays = ok
			}
			if err := store.CheckAuthSettings(st); err != nil {
				t.Errorf("%s = %d is refused: %v", r.Key, ok, err)
			}
		}
	}
	// A default longer than the maximum would make every token creation fail.
	st := store.AuthDefaults
	st.TokenDefaultDays, st.TokenMaxDays = 90, 30
	if err := store.CheckAuthSettings(st); err == nil {
		t.Error("tokenDefaultDays above tokenMaxDays is accepted")
	}
}

// TestAuthSettingsCheckConstraints proves the table refuses the same values, so a writer that
// skips CheckAuthSettings still cannot store a weakened policy.
func TestAuthSettingsCheckConstraints(t *testing.T) {
	pool := storetest.New(t)
	for _, c := range []struct {
		what string
		st   store.AuthSettings
	}{
		{"a password minimum below the floor", func() store.AuthSettings {
			st := store.AuthDefaults
			st.PasswordMinLength = 8
			return st
		}()},
		{"no idle timeout", func() store.AuthSettings {
			st := store.AuthDefaults
			st.SessionIdleMinutes = 0
			return st
		}()},
		{"no absolute session expiry", func() store.AuthSettings {
			st := store.AuthDefaults
			st.SessionAbsoluteHours = 0
			return st
		}()},
		{"a login limit a brute force would not notice", func() store.AuthSettings {
			st := store.AuthDefaults
			st.LoginLimitAddress = 100000
			return st
		}()},
	} {
		if err := store.SetAuthSettings(ctx, pool, c.st); err == nil {
			t.Errorf("%s: stored", c.what)
		}
	}
	got, err := store.GetAuthSettings(ctx, pool)
	if err != nil || got != store.AuthDefaults {
		t.Fatalf("the row changed: %+v, %v", got, err)
	}
}

// TestSetAuthSettingsRoundTrip also covers AuthChanges, whose keys the audit row carries.
func TestSetAuthSettingsRoundTrip(t *testing.T) {
	pool := storetest.New(t)
	want := store.AuthDefaults
	want.RequireMFA, want.PasswordMinLength, want.SessionIdleMinutes, want.TokenMaxDays = true, 20, 30, 60
	want.TokenDefaultDays = 30
	if err := store.SetAuthSettings(ctx, pool, want); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetAuthSettings(ctx, pool)
	if err != nil || got != want {
		t.Fatalf("got %+v, %v, want %+v", got, err, want)
	}
	changed := store.AuthChanges(store.AuthDefaults, got)
	wantKeys := []string{"requireMfa", "passwordMinLength", "sessionIdleMinutes", "tokenDefaultDays", "tokenMaxDays"}
	if strings.Join(changed, ",") != strings.Join(wantKeys, ",") {
		t.Errorf("changed = %v, want %v", changed, wantKeys)
	}
	if len(store.AuthChanges(got, got)) != 0 {
		t.Error("an unchanged policy reports changes")
	}
}

// TestSeedSessionIdle covers the one-time write of MZ_SESSION_TTL into the row. A value the column
// would refuse is clamped to the nearest end of the range, never dropped: a server set to a
// stricter timeout than the default must not come back from the upgrade with a looser one.
func TestSeedSessionIdle(t *testing.T) {
	pool := storetest.New(t)
	for _, c := range []struct {
		idle time.Duration
		want int
	}{
		{30 * time.Minute, 30},
		{2 * time.Minute, 5},          // stricter than the floor: the floor, not the 720 default
		{0, 5},                        // unset
		{400 * 24 * time.Hour, 10080}, // looser than the ceiling: the ceiling
		{7 * 24 * time.Hour, 10080},   // exactly the ceiling
	} {
		got, err := store.SeedSessionIdle(ctx, pool, c.idle)
		if err != nil {
			t.Fatal(err)
		}
		st, err := store.GetAuthSettings(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want || st.SessionIdleMinutes != c.want {
			t.Errorf("%v: seeded %d and stored %d, want %d", c.idle, got, st.SessionIdleMinutes, c.want)
		}
	}
}

// TestSessionLifetimeFromPolicy: a new session is stamped with the policy's absolute lifetime,
// read in the INSERT, so no replica can stamp a stale one.
func TestSessionLifetimeFromPolicy(t *testing.T) {
	pool := storetest.New(t)
	st := store.AuthDefaults
	st.SessionAbsoluteHours = 24
	if err := store.SetAuthSettings(ctx, pool, st); err != nil {
		t.Fatal(err)
	}
	u := mustUser(t, pool, "policy.user")
	if err := store.CreateSession(ctx, pool, u.ID, []byte("p")); err != nil {
		t.Fatal(err)
	}
	var hours float64
	if err := pool.QueryRow(ctx, `SELECT extract(epoch FROM expires_at - now()) / 3600
		FROM sessions WHERE id_hash = 'p'`).Scan(&hours); err != nil {
		t.Fatal(err)
	}
	if hours < 23.9 || hours > 24.1 {
		t.Errorf("expires in %.2f hours, want 24", hours)
	}
}
