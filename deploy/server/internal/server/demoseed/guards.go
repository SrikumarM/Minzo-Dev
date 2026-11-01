// SPDX-License-Identifier: Apache-2.0

// Package demoseed fills a development database with sample data so every screen of the web UI
// has rows (ADR 0025, "Seed data"). Only agenthall-server seed-demo imports it: serve never does, and a
// test in internal/server/cli checks the import graph.
package demoseed

import (
	"context"
	"net/netip"
	"net/url"
	"strings"

	"github.com/batikair/pipelines/internal/server/store"
)

// Prefix starts the name of every demo project; the guards tell demo data from real work by it.
const Prefix = "Demo-"

// Facts is what the guards judge (plan R25).
type Facts struct {
	Flag         bool   // --i-understand-this-is-demo-data was given
	EnabledAdmin bool   // an enabled global Admin exists
	Foreign      int    // projects, pipelines and runs outside the Demo- projects
	PublicURL    string // CI_PUBLIC_URL; "": unset
}

// Refusals returns why seed-demo must not write, one sentence each; nil: it may.
// shortcut: a freshly bootstrapped real database (an Admin and no project) passes every guard, so
// only the long flag stands between it and the demo data; a rule that tells the two apart needs a
// marker row written at bootstrap, add one if demo data lands on a real database (TD-124).
func Refusals(f Facts) []string {
	if !f.Flag {
		return []string{"this command writes demo data that cannot be removed; give --i-understand-this-is-demo-data to run it on a development database"}
	}
	var out []string
	if !f.EnabledAdmin {
		out = append(out, "no enabled global Admin exists; run bootstrap-admin first")
	}
	if f.Foreign > 0 {
		out = append(out, "the database holds projects, pipelines or runs that are not demo data")
	}
	if f.PublicURL != "" && !Loopback(f.PublicURL) {
		out = append(out, "CI_PUBLIC_URL does not name a loopback host, so this looks like a shared server")
	}
	return out
}

// Loopback reports whether raw is a URL whose host is localhost or a loopback address.
func Loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.IsLoopback()
}

// Check reads the database facts and returns the refusals for publicURL: flag is whether the
// long flag was given. It writes nothing.
func Check(ctx context.Context, db store.DB, flag bool, publicURL string) ([]string, error) {
	f := Facts{Flag: flag, PublicURL: publicURL}
	if !flag {
		return Refusals(f), nil
	}
	n, err := store.CountEnabledGlobalAdmins(ctx, db)
	if err != nil {
		return nil, err
	}
	f.EnabledAdmin = n > 0
	err = db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM projects WHERE `+notDemo("projects")+`)
		+ (SELECT count(*) FROM pipelines p JOIN projects j ON j.id = p.project_id WHERE `+notDemo("j")+`)
		+ (SELECT count(*) FROM runs r JOIN pipelines p ON p.id = r.pipeline_id JOIN projects j ON j.id = p.project_id
			WHERE `+notDemo("j")+`)`, Prefix).Scan(&f.Foreign)
	if err != nil {
		return nil, err
	}
	return Refusals(f), nil
}

// notDemo is the SQL condition, with the Demo- prefix as $1, that is true for a project alias
// that is not demo data: a Demo- name alone proves nothing, since a user may create one, so the
// project's own project.create audit row must say demo.
func notDemo(alias string) string {
	return `NOT (starts_with(` + alias + `.name, $1) AND EXISTS (SELECT FROM audit_log a WHERE a.action = 'project.create'
		AND a.target_type = 'project' AND a.target_id = ` + alias + `.id::text AND a.data->>'demo' = 'true'))`
}
