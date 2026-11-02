// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// A ManualPause@1 approval names its task, lists no approvers, and may be decided by any holder of
// approvals.decide, the requester included; a user without it is told no_permission and gets 403.
// A ManualApproval@1 approval names its task too, also from a snapshot written before the field.
func TestManualPauseApproval(t *testing.T) {
	e, _, _ := queueEnv(t)
	var pipeline int64
	e.pool.QueryRow(ctx, "SELECT id FROM pipelines WHERE name = 'app'").Scan(&pipeline)
	tok := map[string]string{}
	for name, role := range map[string]string{"dev.tan": "developer", "rm.lee": "release_manager"} {
		tok[name] = e.token(e.user(name, global(role)))
	}
	later := time.Now().Add(time.Hour)
	inbox := func(name string, id int64) map[string]any {
		t.Helper()
		var list struct{ Items []map[string]any }
		json.Unmarshal(e.do(req{method: "GET", path: "/api/approvals", bearer: tok[name]}).want(http.StatusOK).Body.Bytes(), &list)
		for _, it := range list.Items {
			if it["id"] == float64(id) {
				return it
			}
		}
		t.Fatalf("%s does not see approval %d", name, id)
		return nil
	}
	approve := func(name string, id int64) resp {
		return e.do(req{method: "POST", path: "/api/approvals/" + itoa(id) + "/approve", body: map[string]string{}, bearer: tok[name]})
	}

	pause := `{"task": "ManualPause", "approvers": [], "allowApproversToApproveTheirOwnRuns": true, "onTimeout": "reject", "instructions": "Swap DNS", "notifyUsers": "network-team"}`
	id, run := pendingApproval(t, e.pool, pipeline, 0, "manual", pause, later)
	e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", run, e.userID("rm.lee"))
	if it := inbox("dev.tan", id); it["task"] != "ManualPause" || it["canApprove"] != false || it["cannotApproveReason"] != "no_permission" ||
		it["notifyUsers"] != "network-team" || it["instructions"] != "Swap DNS" {
		t.Fatalf("developer sees %v", it)
	}
	if got := approve("dev.tan", id).want(http.StatusForbidden).json(); got["error"].(map[string]any)["message"] != "missing permission approvals.decide" {
		t.Fatalf("developer approve %v", got)
	}
	if it := inbox("rm.lee", id); it["canApprove"] != true {
		t.Fatalf("requester sees %v", it)
	}
	if got := approve("rm.lee", id).want(http.StatusOK).json(); got["status"] != "approved" || got["task"] != "ManualPause" {
		t.Fatalf("resume %v", got)
	}

	id, _ = pendingApproval(t, e.pool, pipeline, 0, "manual", `{"approvers": ["DBA.Lim"], "onTimeout": "reject"}`, later)
	if it := inbox("rm.lee", id); it["task"] != "ManualApproval" {
		t.Fatalf("manual approval %v", it)
	}
}
