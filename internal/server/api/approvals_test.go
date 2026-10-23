// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pendingApproval creates a started run of pipeline with one stage and a pending approval of kind
// (environment: for environment env; manual: for a server job of the stage) with snapshot config,
// due at expires, and returns the approval and run ids.
func pendingApproval(t *testing.T, pool *pgxpool.Pool, pipeline, env int64, kind, config string, expires time.Time) (approval, run int64) {
	t.Helper()
	run = createRun(t, pool, pipeline, nil, true).ID
	if err := store.CreateStages(ctx, pool, run, []string{"Deploy_production"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, pool, run)
	if err != nil {
		t.Fatal(err)
	}
	a := store.NewApproval{RunID: run, StageID: st[0].ID, Kind: kind, EnvironmentID: env, Config: json.RawMessage(config), ExpiresAt: expires}
	if kind == "manual" {
		if err := pool.QueryRow(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind)
			VALUES ($1, $2, 'Confirm', 1, 1, 'server') RETURNING id`, run, st[0].ID).Scan(&a.JobID); err != nil {
			t.Fatal(err)
		}
	}
	if approval, err = store.CreateApproval(ctx, pool, a); err != nil {
		t.Fatal(err)
	}
	return approval, run
}

// TestApprovals covers R20 to R25, R28, R29, AE1, AE2, AE5, AE6, AE10 and AE17.
func TestApprovals(t *testing.T) {
	e, _, _ := queueEnv(t)
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	var pipeline int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&pipeline)
	tok := map[string]string{}
	for name, role := range map[string]store.Assignment{"dev.tan": global("developer"), "dba.lim": global("developer"),
		"rm.lee": global("release_manager"), "rm.ong": global("release_manager"), "rm.kim": global("release_manager"),
		"admin.x": global("admin"), "payments.dev": {Role: "developer", Project: "payments"},
		"platform.dev": {Role: "developer", Project: "platform"}} {
		tok[name] = e.token(e.user(name, role))
	}
	as := func(name, action string, id int64, comment string) resp {
		return e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/" + action, body: map[string]string{"comment": comment}, bearer: tok[name]})
	}
	later := time.Now().Add(time.Hour)
	approval := func(config string) (int64, int64) {
		return pendingApproval(t, e.pool, pipeline, env.ID, "environment", config, later)
	}
	requestedBy := func(run int64, name string) {
		e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, e.userID(name))
	}
	status := func(id int64) string {
		a, err := store.ApprovalByID(ctx, e.pool, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Status
	}
	production := `{"approverRoles": ["release_manager", "admin"]}`

	// AE1, AE2, AE3: a Developer is refused and audited, the requester is refused, another
	// Release Manager approves.
	id, run := approval(production)
	requestedBy(run, "rm.lee")
	as("dev.tan", "approve", id, "").want(http.StatusForbidden)
	if d := e.audits("access.denied"); len(d) != 1 || d[0].TargetID != "POST /api/approvals/{id}/approve" || d[0].Data["reason"] != "permission" {
		t.Fatalf("access.denied %+v", d)
	}
	if got := as("rm.lee", "approve", id, "").want(http.StatusConflict).json(); got["error"].(map[string]any)["message"] != "self-approval is not allowed for this environment" {
		t.Fatalf("self-approval %v", got)
	}
	got := as("rm.ong", "approve", id, "CAB-2291").want(http.StatusOK).json()
	ds := got["decisions"].([]any)
	if got["status"] != "approved" || got["kind"] != "environment" || got["environment"] != "production" || got["requestedBy"] != "rm.lee" ||
		len(ds) != 1 || ds[0].(map[string]any)["user"] != "rm.ong" || ds[0].(map[string]any)["comment"] != "CAB-2291" {
		t.Fatalf("approved %v", got)
	}
	if a := e.audits("approval.approve"); len(a) != 1 || a[0].TargetID != itoa(id) || a[0].Data["environment"] != "production" ||
		a[0].Data["stage"] != "Deploy_production" || a[0].Data["runId"] != float64(run) || a[0].Data["comment"] != "CAB-2291" {
		t.Fatalf("audit %+v", a)
	}
	as("rm.kim", "approve", id, "").want(http.StatusConflict) // no longer pending

	// AE5: an Admin who is not listed is refused; listed by username in other capitals, allowed.
	id, _ = approval(`{"approverRoles": ["release_manager"]}`)
	as("admin.x", "approve", id, "").want(http.StatusForbidden)
	id, _ = approval(`{"approverRoles": ["release_manager"], "approverUsers": ["Admin.X"]}`)
	as("admin.x", "approve", id, "").want(http.StatusOK)

	// AE6: with minApprovals 2, one approve leaves it pending, a second decision by the same user
	// is refused, and a reject needs a comment and then rejects.
	id, _ = approval(`{"approverRoles": ["release_manager"], "minApprovals": 2}`)
	if got := as("rm.ong", "approve", id, "").want(http.StatusOK).json(); got["status"] != "pending" || got["approvals"] != float64(1) {
		t.Fatalf("one of two %v", got)
	}
	as("rm.ong", "approve", id, "").want(http.StatusConflict)
	as("rm.kim", "reject", id, " ").want(http.StatusBadRequest)
	as("rm.kim", "reject", id, "not yet").want(http.StatusOK)
	if s := status(id); s != "rejected" {
		t.Fatalf("status %s", s)
	}
	if a := e.audits("approval.reject"); len(a) != 1 || a[0].Data["decision"] != "reject" {
		t.Fatalf("audit %+v", a)
	}

	// AE10: a run asked to cancel; an expired approval; a caller who cannot read the project.
	id, run = approval(production)
	if _, err := store.RequestRunCancel(ctx, e.pool, run, nil); err != nil {
		t.Fatal(err)
	}
	as("rm.ong", "approve", id, "").want(http.StatusConflict)
	id, _ = pendingApproval(t, e.pool, pipeline, env.ID, "environment", production, time.Now().Add(-time.Minute))
	as("rm.ong", "approve", id, "").want(http.StatusConflict)
	as("payments.dev", "approve", id, "").want(http.StatusNotFound)
	as("rm.ong", "approve", id+1000, "").want(http.StatusNotFound)

	// allowRequester lets the requester approve; AE17: the user who asked for a redeploy cannot.
	id, run = approval(`{"approverRoles": ["release_manager"], "allowRequester": true}`)
	requestedBy(run, "rm.lee")
	as("rm.lee", "approve", id, "").want(http.StatusOK)
	id, run = approval(production)
	src := createRun(t, e.pool, pipeline, nil, false).ID
	e.pool.Exec(ctx, "UPDATE runs SET reason = 'Redeploy', redeploy_of_run_id = $2 WHERE id = $1", run, src)
	requestedBy(run, "rm.lee")
	as("rm.lee", "approve", id, "").want(http.StatusConflict)

	// R28, R29: a listed user without releases.approve may respond to a manual approval; an unlisted
	// Developer may not; the requester may not when the step forbids it, a releases.approve
	// holder included.
	manual := `{"approvers": ["DBA.Lim"], "allowApproversToApproveTheirOwnRuns": false, "onTimeout": "reject", "instructions": "Confirm", "notifyUsers": "dba-team"}`
	id, _ = pendingApproval(t, e.pool, pipeline, 0, "manual", manual, later)
	as("dev.tan", "approve", id, "").want(http.StatusForbidden)
	if got := as("dba.lim", "approve", id, "").want(http.StatusOK).json(); got["status"] != "approved" || got["job"] != "Confirm" || got["notifyUsers"] != "dba-team" {
		t.Fatalf("manual %v", got)
	}
	id, run = pendingApproval(t, e.pool, pipeline, 0, "manual", manual, later)
	requestedBy(run, "rm.lee")
	as("rm.lee", "approve", id, "").want(http.StatusConflict)
	as("rm.ong", "reject", id, "window closed").want(http.StatusOK)

	// R20: the inbox, newest first, by status, only of readable projects, paged.
	var list struct {
		Items      []map[string]any
		NextCursor *string
	}
	inbox := func(name, query string) {
		list.Items, list.NextCursor = nil, nil
		json.Unmarshal(e.do(req{method: "GET", path: "/api/approvals" + query, bearer: tok[name]}).want(http.StatusOK).Body.Bytes(), &list)
	}
	inbox("platform.dev", "?status=pending")
	if len(list.Items) != 4 || list.Items[0]["id"].(float64) < list.Items[1]["id"].(float64) || list.Items[0]["project"] != "platform" {
		t.Fatalf("pending %v", list.Items)
	}
	inbox("dev.tan", "?status=rejected&limit=1")
	if len(list.Items) != 1 || list.Items[0]["kind"] != "manual" || list.NextCursor == nil {
		t.Fatalf("rejected page 1 %v", list)
	}
	inbox("dev.tan", "?status=rejected&limit=1&cursor="+*list.NextCursor)
	if len(list.Items) != 1 || list.Items[0]["kind"] != "environment" {
		t.Fatalf("rejected page 2 %v", list.Items)
	}
	inbox("payments.dev", "")
	if len(list.Items) != 0 {
		t.Fatalf("another project's approvals %v", list.Items)
	}
	e.do(req{method: "GET", path: "/api/approvals?status=waiting", bearer: tok["dev.tan"]}).want(http.StatusBadRequest)
}

// TestApprovalEligibility covers R38, R42 and AE1: for each reason the inbox gives, the approve call
// answers the matching refusal; an eligible caller is told so and the call succeeds.
func TestApprovalEligibility(t *testing.T) {
	e, _, _ := queueEnv(t)
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	var pipeline int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&pipeline)
	tok := map[string]string{}
	for name, role := range map[string]string{"dev.a": "release_manager", "rm.ong": "release_manager", "rm.kim": "release_manager",
		"dev.tan": "developer", "dba.lim": "developer", "admin.x": "admin"} {
		tok[name] = e.token(e.user(name, global(role)))
	}
	later := time.Now().Add(time.Hour)
	approval := func(config string) (int64, int64) {
		return pendingApproval(t, e.pool, pipeline, env.ID, "environment", config, later)
	}
	approve := func(name string, id int64) resp {
		return e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/approve", body: map[string]string{}, bearer: tok[name]})
	}
	// check asserts what name's inbox says about approval id, then that the approve call agrees: a
	// refusal with status and message, or (reason "") a success.
	check := func(name string, id int64, reason string, status int, message string) map[string]any {
		t.Helper()
		var list struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/approvals", bearer: tok[name]}).want(http.StatusOK).Body.Bytes(), &list)
		var item map[string]any
		for _, it := range list.Items {
			if it["id"] == float64(id) {
				item = it
			}
		}
		if item == nil || item["canApprove"] != (reason == "") || (item["cannotApproveReason"] == nil) != (reason == "") ||
			reason != "" && item["cannotApproveReason"] != reason {
			t.Fatalf("%s sees approval %d as %v, want reason %q", name, id, item, reason)
		}
		got := approve(name, id).want(status).json()
		if reason != "" && got["error"].(map[string]any)["message"] != message {
			t.Fatalf("%s approve %d: %v, want %q", name, id, got, message)
		}
		return got
	}
	production := `{"approverRoles": ["release_manager"]}`

	// AE1: the requester, who holds releases.approve, gets no buttons; another Release Manager does,
	// and the answer to the approval that completed it says not_pending.
	id, run := approval(production)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, e.userID("dev.a"))
	check("dev.a", id, "requester", http.StatusConflict, "self-approval is not allowed for this environment")
	check("dev.tan", id, "no_permission", http.StatusForbidden, "missing permission releases.approve")
	check("admin.x", id, "not_approver", http.StatusForbidden, "you are not an approver of approval "+itoa(id))
	if got := check("rm.ong", id, "", http.StatusOK, ""); got["canApprove"] != false || got["cannotApproveReason"] != "not_pending" {
		t.Fatalf("answer %v", got)
	}
	check("rm.kim", id, "not_pending", http.StatusConflict, "approval "+itoa(id)+" is approved")

	// One of two approves: the answer and the inbox say already_decided.
	id, _ = approval(`{"approverRoles": ["release_manager"], "minApprovals": 2}`)
	if got := check("rm.ong", id, "", http.StatusOK, ""); got["canApprove"] != false || got["cannotApproveReason"] != "already_decided" {
		t.Fatalf("answer %v", got)
	}
	check("rm.ong", id, "already_decided", http.StatusConflict, "you already decided approval "+itoa(id))

	// not_pending from expiry and from cancel.
	id, _ = pendingApproval(t, e.pool, pipeline, env.ID, "environment", production, time.Now().Add(-time.Minute))
	check("rm.ong", id, "not_pending", http.StatusConflict, "approval "+itoa(id)+" has expired")
	id, run = approval(production)
	if _, err := store.RequestRunCancel(ctx, e.pool, run, nil); err != nil {
		t.Fatal(err)
	}
	check("rm.ong", id, "not_pending", http.StatusConflict, "run "+itoa(run)+" was asked to cancel, so approval "+itoa(id)+" can no longer be decided")

	// A manual approval: a named user without releases.approve may decide it.
	id, _ = pendingApproval(t, e.pool, pipeline, 0, "manual", `{"approvers": ["DBA.Lim"], "onTimeout": "reject"}`, later)
	check("dev.tan", id, "not_approver", http.StatusForbidden, "you are not an approver of approval "+itoa(id))
	check("dba.lim", id, "", http.StatusOK, "")
}
