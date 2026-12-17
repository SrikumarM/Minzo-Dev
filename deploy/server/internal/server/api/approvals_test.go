// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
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
	// Another role in the project does not take the global one away (ADR 0072).
	if _, err := e.pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id)
		SELECT $1, 'viewer', id FROM projects WHERE name = 'platform'`, e.userID("rm.ong")); err != nil {
		t.Fatal(err)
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

	// R28, R29: a listed user without approvals.decide may respond to a manual approval; an unlisted
	// Developer may not; the requester may not when the step forbids it, an approvals.decide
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

	// AE1: the requester, who holds approvals.decide, gets no buttons; another Release Manager does,
	// and the answer to the approval that completed it says not_pending.
	id, run := approval(production)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, e.userID("dev.a"))
	check("dev.a", id, "requester", http.StatusConflict, "self-approval is not allowed for this environment")
	check("dev.tan", id, "no_permission", http.StatusForbidden, "missing permission approvals.decide")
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

	// A manual approval: a named user without approvals.decide may decide it.
	id, _ = pendingApproval(t, e.pool, pipeline, 0, "manual", `{"approvers": ["DBA.Lim"], "onTimeout": "reject"}`, later)
	check("dev.tan", id, "not_approver", http.StatusForbidden, "you are not an approver of approval "+itoa(id))
	check("dba.lim", id, "", http.StatusOK, "")
}

// TestApprovalsOfRun covers plan AE21, AE22, R18 and R84: runId lists one run's approvals of every
// status with their decisions, canApprove is judged per caller, an Own caller sees only the
// approvals they own, and a run outside the caller's scope is not found.
func TestApprovalsOfRun(t *testing.T) {
	e, _, _ := queueEnv(t)
	env, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	var pipeline int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&pipeline)
	tok := map[string]string{}
	for name, role := range map[string]store.Assignment{"rm.lee": global("release_manager"), "rm.ong": global("release_manager"),
		"rm.kim": global("release_manager"), "dev.tan": {Role: "own", Project: "platform"}} {
		tok[name] = e.token(e.user(name, role))
	}
	later := time.Now().Add(time.Hour)
	list := func(name, query string, status int) []map[string]any {
		t.Helper()
		var l struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/approvals" + query, bearer: tok[name]}).want(status).Body.Bytes(), &l)
		return l.Items
	}

	// AE21: run 20261023.2 waits on production; rm.lee is listed in the check, dev.tan requested it.
	id, run := pendingApproval(t, e.pool, pipeline, env.ID, "environment", `{"approverUsers": ["rm.lee"]}`, later)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, e.userID("dev.tan"))
	other, otherRun := pendingApproval(t, e.pool, pipeline, env.ID, "environment", `{"approverRoles": ["release_manager"]}`, later)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", otherRun, e.userID("rm.ong"))
	for name, want := range map[string]bool{"rm.lee": true, "dev.tan": false} {
		if got := list(name, "?runId="+itoa(run), http.StatusOK); len(got) != 1 || got[0]["id"] != float64(id) || got[0]["canApprove"] != want {
			t.Fatalf("%s: run %d approvals %v, want %d with canApprove %v", name, run, got, id, want)
		}
	}
	// dev.tan holds approvals.view at Own: the approval of their run, not rm.ong's.
	if got := list("dev.tan", "", http.StatusOK); len(got) != 1 || got[0]["id"] != float64(id) {
		t.Fatalf("dev.tan lists %v", got)
	}
	list("dev.tan", "?runId="+itoa(otherRun), http.StatusNotFound)
	list("rm.lee", "?runId=999999", http.StatusNotFound)
	e.do(req{method: "POST", path: "/api/approvals/" + itoa(other) + "/approve", body: map[string]string{}, bearer: tok["dev.tan"]}).
		want(http.StatusNotFound)

	// R84: a decided approval carries its decider, time and comment.
	e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/approve", body: map[string]string{"comment": "CAB-2291"},
		bearer: tok["rm.lee"]}).want(http.StatusOK)
	got := list("rm.ong", "?runId="+itoa(run), http.StatusOK)
	if len(got) != 1 || got[0]["status"] != "approved" {
		t.Fatalf("decided %v", got)
	}
	ds, _ := got[0]["decisions"].([]any)
	if len(ds) != 1 {
		t.Fatalf("decisions %v", got[0])
	}
	if d := ds[0].(map[string]any); d["user"] != "rm.lee" || d["decision"] != "approve" || d["comment"] != "CAB-2291" || d["at"] == "" {
		t.Fatalf("decision %v", d)
	}

	// AE22: under minApprovals 1, the second approver's reject comes after the approve that closed it.
	id, _ = pendingApproval(t, e.pool, pipeline, env.ID, "environment", `{"approverRoles": ["release_manager"]}`, later)
	e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/approve", body: map[string]string{}, bearer: tok["rm.ong"]}).
		want(http.StatusOK)
	r := e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/reject", body: map[string]string{"comment": "not yet"},
		bearer: tok["rm.kim"]}).want(http.StatusConflict)
	if msg := r.json()["error"].(map[string]any)["message"]; msg != "approval "+itoa(id)+" is approved" {
		t.Fatalf("second approver: %v", msg)
	}
}

// TestDecidableApprovals covers plan AE23 and R85: decidable=true lists the pending approvals the
// caller can decide across the projects they can read, oldest first, paged.
func TestDecidableApprovals(t *testing.T) {
	e, _, _ := queueEnv(t)
	platform, err := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	store.CreateProject(ctx, e.pool, "payments")
	payments, err := store.CreateEnvironment(ctx, e.pool, "payments", "production")
	if err != nil {
		t.Fatal(err)
	}
	var app int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&app)
	conn, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: "payments", Name: "repos", Kind: gitprovider.GenericGit,
		URL: e.host.URL, Auth: gitprovider.SealAuth(e.sealer, gitprovider.Auth{}), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, e.pool, conn.ID, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "payments", Name: "inbox", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	lee := e.token(e.user("rm.lee", global("release_manager")))
	e.user("rm.ong", global("release_manager"))
	later := time.Now().Add(time.Hour)
	first, _ := pendingApproval(t, e.pool, app, platform.ID, "environment", `{"approverRoles": ["release_manager"]}`, later)
	second, _ := pendingApproval(t, e.pool, inbox.ID, payments.ID, "environment", `{"approverUsers": ["rm.lee"]}`, later)
	pendingApproval(t, e.pool, app, platform.ID, "environment", `{"approverUsers": ["rm.ong"]}`, later) // rm.lee not listed
	_, own := pendingApproval(t, e.pool, app, platform.ID, "environment", `{"approverRoles": ["release_manager"]}`, later)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", own, e.userID("rm.lee")) // the requester
	done, _ := pendingApproval(t, e.pool, app, platform.ID, "environment", `{"approverRoles": ["release_manager"]}`, later)
	e.do(req{method: "POST", path: "/api/approvals/" + itoa(done) + "/approve", body: map[string]string{}, bearer: lee}).want(http.StatusOK)

	var l struct {
		Items      []map[string]any
		NextCursor *string
	}
	get := func(query string) {
		t.Helper()
		l.Items, l.NextCursor = nil, nil
		json.Unmarshal(e.do(req{method: "GET", path: "/api/approvals?decidable=true" + query, bearer: lee}).want(http.StatusOK).Body.Bytes(), &l)
	}
	get("")
	if len(l.Items) != 2 || l.Items[0]["id"] != float64(first) || l.Items[1]["id"] != float64(second) || l.Items[1]["project"] != "payments" {
		t.Fatalf("decidable %v", l.Items)
	}
	get("&limit=1")
	if len(l.Items) != 1 || l.Items[0]["id"] != float64(first) || l.NextCursor == nil {
		t.Fatalf("page 1 %v", l)
	}
	get("&limit=1&cursor=" + *l.NextCursor)
	if len(l.Items) != 1 || l.Items[0]["id"] != float64(second) {
		t.Fatalf("page 2 %v", l.Items)
	}
}
