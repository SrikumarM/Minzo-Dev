// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/server/store"
)

// leaseMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func leaseMatrixRows() []matrixRow {
	completed := func(f *fixtures) int64 {
		id := f.run(nil, false)
		if _, err := f.e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", id); err != nil {
			f.e.t.Fatal(err)
		}
		return id
	}
	return []matrixRow{
		{"GET", "/api/runs/{id}/leases", "yyyynhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(f.run(nil, false)) + "/leases", nil
		}},
		{"POST", "/api/runs/{id}/leases", "yyynnhyh", func(f *fixtures, _ store.User) (string, any) {
			return "/api/runs/" + itoa(completed(f)) + "/leases", nil
		}},
		{"DELETE", "/api/runs/{id}/leases/{leaseId}", "yyynnhyh", func(f *fixtures, u store.User) (string, any) {
			id, creator := completed(f), u.ID
			if creator == 0 { // the anonymous call
				creator = f.target.ID
			}
			pin, _, err := store.PinRun(ctx, f.e.pool, id, creator, "")
			if err != nil {
				f.e.t.Fatal(err)
			}
			return "/api/runs/" + itoa(id) + "/leases/" + itoa(*pin.ID), nil
		}},
	}
}

type leaseItem struct {
	ID          *int64
	Kind        string
	Holder      string
	HolderRunID *int64
	Label       string
	Note        string
	CreatedBy   *string
	Releasable  bool
}

type leaseList struct {
	Items         []leaseItem
	Retained      bool
	Keep          int
	RetentionDays int
}

// TestLeaseRoutes covers ADR 0026: the lease list with its labels and settings, retain once per
// user (a repeat is 200 with the same pin), the note limit, completed runs only, the cap of 100 pins
// per pipeline, release by its creator or by a holder of runs.retain for all runs, Own scope on
// both, 404 for what the caller does not see, and the audit rows.
func TestLeaseRoutes(t *testing.T) {
	e, _, _ := queueEnv(t)
	if err := store.SetArtifactRetention(ctx, e.pool, 30, 2, 0); err != nil {
		t.Fatal(err)
	}
	e.scopedRole("retain-all", "runs.view all", "runs.retain all")
	e.scopedRole("retain-own", "runs.view own", "runs.retain own")
	e.scopedRole("view-only", "runs.view all")
	ann := e.user("ann", store.Assignment{Role: "retain-all", Project: "platform"})
	bob := e.user("bob", store.Assignment{Role: "retain-own", Project: "platform"})
	annTok, bobTok := e.token(ann), e.token(bob)
	viewer := e.token(e.user("view", store.Assignment{Role: "view-only", Project: "platform"}))
	outsider := e.token(e.user("outsider", store.Assignment{Role: "admin", Project: "other"}))
	finish := func(id int64) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id = $1", id); err != nil {
			t.Fatal(err)
		}
	}
	r := runOf(e, nil, false)
	finish(r.ID)
	path := "/api/runs/" + itoa(r.ID) + "/leases"
	do := func(method, path, token string, body any) resp {
		return e.do(req{method: method, path: path, bearer: token, body: body})
	}
	list := func(token string) leaseList {
		t.Helper()
		var l leaseList
		decodeBody(t, do("GET", path, token, nil).want(http.StatusOK), &l)
		return l
	}

	l := list(viewer)
	if len(l.Items) != 1 || l.Items[0].Kind != "recent" || l.Items[0].ID != nil || l.Items[0].Holder != "app" ||
		l.Items[0].Label != "One of the 2 newest successful runs of app" || !l.Retained || l.Keep != 2 || l.RetentionDays != 30 {
		t.Fatalf("leases of a kept run %+v", l)
	}

	// Retain: a viewer may not; ann may, once.
	do("POST", path, viewer, nil).want(http.StatusForbidden)
	var pin leaseItem
	decodeBody(t, do("POST", path, annTok, map[string]string{"note": "release 1"}).want(http.StatusCreated), &pin)
	if pin.ID == nil || pin.Kind != "pin" || pin.Label != "Retained by ann" || pin.Note != "release 1" || !pin.Releasable || *pin.CreatedBy != "ann" {
		t.Fatalf("pin %+v", pin)
	}
	var again leaseItem
	decodeBody(t, do("POST", path, annTok, map[string]string{"note": "other"}).want(http.StatusOK), &again)
	if again.ID == nil || *again.ID != *pin.ID || again.Note != "release 1" {
		t.Fatalf("repeat %+v", again)
	}
	if a := e.audits("run.retain"); len(a) != 1 || a[0].TargetID != itoa(r.ID) || a[0].Data["leaseId"] != float64(*pin.ID) ||
		a[0].Data["note"] != "release 1" || a[0].Data["pipeline"] != "app" {
		t.Fatalf("audit %+v", a)
	}
	if l = list(viewer); len(l.Items) != 2 || l.Items[0].Kind != "pin" || l.Items[1].Kind != "recent" || l.Items[0].Releasable {
		t.Fatalf("leases with a pin, for a viewer %+v", l)
	}
	if l = list(annTok); !l.Items[0].Releasable {
		t.Fatalf("the pin is releasable by ann %+v", l)
	}

	// Limits: a long note, an unfinished run, no such run.
	do("POST", path, bobTok, map[string]string{"note": strings.Repeat("n", 201)}).want(http.StatusBadRequest)
	open := runOf(e, nil, true)
	do("POST", "/api/runs/"+itoa(open.ID)+"/leases", annTok, nil).want(http.StatusConflict)
	do("POST", "/api/runs/999999/leases", annTok, nil).want(http.StatusNotFound)
	do("GET", "/api/runs/999999/leases", annTok, nil).want(http.StatusNotFound)
	do("GET", path, outsider, nil).want(http.StatusNotFound)
	do("POST", path, outsider, nil).want(http.StatusNotFound)

	// Own scope: bob sees no run he did not request; on his own he retains and releases only his pin.
	do("GET", path, bobTok, nil).want(http.StatusNotFound)
	do("POST", path, bobTok, nil).want(http.StatusNotFound)
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", r.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	var bobPin leaseItem
	decodeBody(t, do("POST", path, bobTok, nil).want(http.StatusCreated), &bobPin)
	if l = list(bobTok); len(l.Items) != 3 || l.Items[0].Releasable || !l.Items[1].Releasable {
		t.Fatalf("bob's view of the pins %+v", l)
	}
	own := path + "/" + itoa(*pin.ID)
	if got := do("DELETE", own, bobTok, nil); got.Code != http.StatusForbidden || got.code() != "own_scope" {
		t.Fatalf("bob releases ann's pin: %d %s", got.Code, got.Body.String())
	}
	do("DELETE", own, viewer, nil).want(http.StatusForbidden)
	do("DELETE", own, outsider, nil).want(http.StatusNotFound)
	do("DELETE", path+"/999999", annTok, nil).want(http.StatusNotFound)
	do("DELETE", path+"/x", annTok, nil).want(http.StatusNotFound)
	do("DELETE", path+"/"+itoa(*bobPin.ID), annTok, nil).want(http.StatusNoContent) // All releases another's pin
	do("DELETE", own, annTok, nil).want(http.StatusNoContent)
	do("DELETE", own, annTok, nil).want(http.StatusNotFound)
	if a := e.audits("run.release"); len(a) != 2 || a[0].TargetID != itoa(r.ID) || a[0].Data["kind"] != "pin" || a[0].Data["leaseId"] != float64(*bobPin.ID) {
		t.Fatalf("release audit %+v", a)
	}
	if l = list(annTok); len(l.Items) != 1 || l.Items[0].Kind != "recent" {
		t.Fatalf("after the releases %+v", l)
	}

	// A pin of another run's id in this run's path is not found.
	other := runOf(e, nil, false)
	finish(other.ID)
	decodeBody(t, do("POST", "/api/runs/"+itoa(other.ID)+"/leases", annTok, nil).want(http.StatusCreated), &pin)
	do("DELETE", path+"/"+itoa(*pin.ID), annTok, nil).want(http.StatusNotFound)

	// At most 100 pins per pipeline.
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash) SELECT 'u' || n, 'h' FROM generate_series(1, 99) n`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO run_leases (run_id, kind, created_by_user_id) SELECT $1, 'pin', id FROM users WHERE username LIKE 'u%'`, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := do("POST", path, annTok, nil); got.Code != http.StatusConflict || got.code() != "too_many_pins" {
		t.Fatalf("101st pin: %d %s", got.Code, got.Body.String())
	}
	if got := do("POST", "/api/runs/"+itoa(other.ID)+"/leases", annTok, nil); got.Code != http.StatusOK {
		t.Fatalf("a repeat at the cap: %d %s", got.Code, got.Body.String())
	}
}

// TestLeaseHolderRunVisibility: a redeploy_source lease names the redeploy run only to a caller who may
// view it (at Own scope that is a run they requested), and a pin carries its creator's user id.
func TestLeaseHolderRunVisibility(t *testing.T) {
	e, _, _ := queueEnv(t)
	e.scopedRole("retain-all", "runs.view all", "runs.retain all")
	e.scopedRole("view-own", "runs.view own")
	ann := e.user("ann", store.Assignment{Role: "retain-all", Project: "platform"})
	bob := e.user("bob", store.Assignment{Role: "view-own", Project: "platform"})
	source, redeploy := runOf(e, nil, false), runOf(e, nil, false)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() WHERE id IN ($1, $2)", []any{source.ID, redeploy.ID}},
		{"UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", []any{source.ID, bob.ID}},
		{"UPDATE runs SET reason = 'Redeploy', redeploy_of_run_id = $1, requested_by_user_id = $3 WHERE id = $2", []any{source.ID, redeploy.ID, ann.ID}},
	} {
		if _, err := e.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/runs/" + itoa(source.ID) + "/leases"
	find := func(token string) leaseItem {
		t.Helper()
		var l leaseList
		decodeBody(t, e.do(req{method: "GET", path: path, bearer: token}).want(http.StatusOK), &l)
		for _, it := range l.Items {
			if it.Kind == "redeploy_source" {
				return it
			}
		}
		t.Fatalf("no redeploy_source lease in %+v", l)
		return leaseItem{}
	}
	if got := find(e.token(ann)); got.HolderRunID == nil || *got.HolderRunID != redeploy.ID || !strings.HasPrefix(got.Label, "Source of redeploy #") {
		t.Fatalf("an All reader sees the holder run: %+v", got)
	}
	if got := find(e.token(bob)); got.HolderRunID != nil || got.Holder != "" || got.Label != "Source of a redeploy" {
		t.Fatalf("an Own reader must not learn of the run: %+v", got)
	}
	var pin struct{ CreatedByUserID *int64 }
	decodeBody(t, e.do(req{method: "POST", path: path, bearer: e.token(ann)}).want(http.StatusCreated), &pin)
	if pin.CreatedByUserID == nil || *pin.CreatedByUserID != ann.ID {
		t.Fatalf("pin %+v", pin)
	}
}
