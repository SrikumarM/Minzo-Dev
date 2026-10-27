// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestRenewRegToken covers R8-R10, AE5 and AE6.
func TestRenewRegToken(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user("admin", global("admin")))
	store.CreatePool(ctx, e.pool, "p", "", false)
	renew := func(id int64, days int) resp {
		return e.do(req{method: "POST", path: "/api/regtokens/" + itoa(id) + "/renew", bearer: tok, body: map[string]int{"days": days}})
	}
	mk := func(expires time.Time, maxUses *int) (store.RegToken, string) {
		v, h := auth.NewRegToken()
		rt, err := store.CreateRegToken(ctx, e.pool, store.RegToken{Name: "fleet", AllowedPools: []string{"p"}, AllowedEnvironments: []string{},
			ExpiresAt: expires, MaxUses: maxUses}, h)
		if err != nil {
			t.Fatal(err)
		}
		return rt, v
	}
	near := func(got string, want time.Time) {
		t.Helper()
		g, err := time.Parse(time.RFC3339, got)
		if err != nil || g.Sub(want).Abs() > time.Minute {
			t.Errorf("expiresAt %q, want about %s", got, want)
		}
	}

	// AE5: an expired token and an active one are renewed under the same value; uses stays.
	active, activeValue := mk(time.Now().Add(time.Hour), nil)
	e.register(activeValue, "web-01", "p").want(http.StatusOK)
	if _, err := e.pool.Exec(ctx, "UPDATE registration_tokens SET expires_at = now() - interval '1 day' WHERE id = $1", active.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.register(activeValue, "web-02", "p"); got.Code != http.StatusUnauthorized {
		t.Fatalf("expired token: %d %s", got.Code, got.Body)
	}
	r := renew(active.ID, 30).want(http.StatusOK)
	if strings.Contains(r.Body.String(), `"token"`) || strings.Contains(r.Body.String(), activeValue) {
		t.Fatalf("the answer shows a token value: %s", r.Body)
	}
	var got regTokenJSON
	json.Unmarshal(r.Body.Bytes(), &got)
	near(got.ExpiresAt, time.Now().AddDate(0, 0, 30))
	if got.Uses != 1 || got.ID != active.ID || got.Name != "fleet" || got.RevokedAt != nil {
		t.Fatalf("renewed %+v", got)
	}
	e.register(activeValue, "web-02", "p").want(http.StatusOK)
	soon, _ := mk(time.Now().Add(time.Hour), nil)
	near(renewExpiry(t, renew(soon.ID, 7)), time.Now().AddDate(0, 0, 7))

	// The audit row carries the old and new expiry and the days, never the value.
	if a := e.audits("regtoken.renew"); len(a) != 2 || a[0].Data["days"] != float64(30) || a[0].Data["name"] != "fleet" ||
		a[0].Data["expiresAt"] != got.ExpiresAt || a[0].Data["oldExpiresAt"] == "" || a[0].TargetID != itoa(active.ID) {
		t.Fatalf("regtoken.renew %+v", a)
	}

	// A used-up token is renewed in date only.
	one := 1
	used, usedValue := mk(time.Now().Add(time.Hour), &one)
	e.register(usedValue, "web-03", "p").want(http.StatusOK)
	var usedOut regTokenJSON
	json.Unmarshal(renew(used.ID, 30).want(http.StatusOK).Body.Bytes(), &usedOut)
	if usedOut.Uses != 1 || *usedOut.MaxUses != 1 {
		t.Fatalf("used-up %+v", usedOut)
	}
	if got := e.register(usedValue, "web-04", "p"); got.Code == http.StatusOK {
		t.Fatal("a renewed used-up token registered another agent")
	}

	// Refusals: days out of range, a renewal that would not extend, a revoked token, a robot, an unknown id.
	for _, days := range []int{0, 366, -1} {
		renew(active.ID, days).want(http.StatusBadRequest)
	}
	e.do(req{method: "POST", path: "/api/regtokens/" + itoa(active.ID) + "/renew", bearer: tok, body: map[string]any{}}).want(http.StatusBadRequest)
	if r := renew(active.ID, 7).want(http.StatusBadRequest); !strings.Contains(r.Body.String(), "renewal must extend the token") {
		t.Errorf("non-extending: %s", r.Body)
	}
	revoked, _ := mk(time.Now().Add(time.Hour), nil)
	e.do(req{method: "POST", path: "/api/regtokens/" + itoa(revoked.ID) + "/revoke", bearer: tok}).want(http.StatusNoContent)
	if r := renew(revoked.ID, 30).want(http.StatusConflict); !strings.Contains(r.Body.String(), "revoked") {
		t.Errorf("revoked: %s", r.Body)
	}
	_, rh := auth.NewRegToken()
	robot, err := store.CreateRegToken(ctx, e.pool, store.RegToken{Kind: store.KindRobot, Name: "bot", AllowedPools: []string{"p"}, AllowedEnvironments: []string{}}, rh)
	if err != nil {
		t.Fatal(err)
	}
	renew(robot.ID, 30).want(http.StatusNotFound)
	renew(999999, 30).want(http.StatusNotFound)

	// A revoke that commits between the handler's read and its update wins: the guarded update
	// reports it and writes nothing.
	if _, err := store.RenewRegToken(ctx, e.pool, revoked.ID, time.Now().AddDate(0, 0, 30)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("renewing a revoked token: %v", err)
	}
	if after, _ := store.RegTokenByID(ctx, e.pool, revoked.ID, store.KindToken); after.ExpiresAt.After(time.Now().Add(2 * time.Hour)) {
		t.Fatalf("a revoked token was renewed: %v", after.ExpiresAt)
	}
	if n := len(e.audits("regtoken.renew")); n != 3 {
		t.Fatalf("%d regtoken.renew rows, want 3: refusals write none", n)
	}
}

// TestRenewNeverShrinks covers the race the handler's read cannot close: two renewals, a long
// one and a short one, whose updates meet in either order always leave the long expiry. The first
// update stays uncommitted while the second one waits on its row.
func TestRenewNeverShrinks(t *testing.T) {
	e := newEnv(t)
	store.CreatePool(ctx, e.pool, "p", "", false)
	long, short := time.Now().AddDate(0, 0, 365), time.Now().AddDate(0, 0, 7)
	for _, c := range []struct {
		name          string
		first, second time.Time
		secondErr     error
	}{{"long then short", long, short, store.ErrNotExtended}, {"short then long", short, long, nil}} {
		t.Run(c.name, func(t *testing.T) {
			_, h := auth.NewRegToken()
			rt, err := store.CreateRegToken(ctx, e.pool, store.RegToken{Name: "fleet", AllowedPools: []string{"p"}, AllowedEnvironments: []string{},
				ExpiresAt: time.Now().Add(time.Hour)}, h)
			if err != nil {
				t.Fatal(err)
			}
			tx1, err := e.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx1.Rollback(ctx)
			if _, err := store.RenewRegToken(ctx, tx1, rt.ID, c.first); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				tx2, err := e.pool.Begin(ctx)
				if err != nil {
					done <- err
					return
				}
				defer tx2.Rollback(ctx)
				_, err = store.RenewRegToken(ctx, tx2, rt.ID, c.second) // waits for tx1's row lock
				if err == nil || errors.Is(err, store.ErrNotExtended) {
					if cerr := tx2.Commit(ctx); cerr != nil {
						err = cerr
					}
				}
				done <- err
			}()
			time.Sleep(300 * time.Millisecond)
			if err := tx1.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, c.secondErr) {
				t.Fatalf("second renewal: %v, want %v", err, c.secondErr)
			}
			if got, _ := store.RegTokenByID(ctx, e.pool, rt.ID, store.KindToken); got.ExpiresAt.Sub(long).Abs() > time.Minute {
				t.Fatalf("expiry %v, want the 365 day one %v", got.ExpiresAt, long)
			}
		})
	}
}

func renewExpiry(t *testing.T, r resp) string {
	t.Helper()
	var out regTokenJSON
	json.Unmarshal(r.want(http.StatusOK).Body.Bytes(), &out)
	return out.ExpiresAt
}

// TestRenewOwnScope covers AE6: at Own a caller renews the tokens they created and sees no other.
func TestRenewOwnScope(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('fleet', 'Fleet');
		INSERT INTO role_grants VALUES ('fleet', 'regtokens.view', 'own'), ('fleet', 'regtokens.renew', 'own');
		INSERT INTO roles (id, name) VALUES ('looker', 'Looker');
		INSERT INTO role_grants VALUES ('looker', 'regtokens.view', 'all');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	ops, other, looker := e.user("ops.wong", global("fleet")), e.user("rm.lee"), e.user("looker", global("looker"))
	store.CreatePool(ctx, e.pool, "p", "", false)
	ids := map[string]int64{}
	for name, by := range map[string]int64{"mine": ops.ID, "theirs": other.ID} {
		_, h := auth.NewRegToken()
		rt, err := store.CreateRegToken(ctx, e.pool, store.RegToken{Name: name, AllowedPools: []string{"p"}, AllowedEnvironments: []string{},
			ExpiresAt: time.Now().Add(time.Hour), CreatedBy: &by}, h)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = rt.ID
	}
	renew := func(token string, id int64) resp {
		return e.do(req{method: "POST", path: "/api/regtokens/" + itoa(id) + "/renew", bearer: token, body: map[string]int{"days": 30}})
	}
	tok := e.token(ops)
	renew(tok, ids["theirs"]).want(http.StatusNotFound)
	renew(tok, ids["mine"]).want(http.StatusOK)
	// A caller who sees the token but lacks regtokens.renew is refused.
	renew(e.token(looker), ids["mine"]).want(http.StatusForbidden)
}
