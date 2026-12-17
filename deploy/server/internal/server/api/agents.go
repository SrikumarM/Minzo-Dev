// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

type agentJSON struct {
	ID                int64              `json:"id"`
	Pool              string             `json:"pool"`
	Name              string             `json:"name"`
	Hostname          string             `json:"hostname"`
	OS                string             `json:"os"`
	Arch              string             `json:"arch"`
	Version           string             `json:"version"`
	UpdateAvailable   bool               `json:"updateAvailable"`
	UpdateVersion     string             `json:"updateVersion,omitempty"`
	UpdateStatus      string             `json:"updateStatus,omitempty"`
	UpdateError       string             `json:"updateError,omitempty"`
	Status            string             `json:"status"`
	Enabled           bool               `json:"enabled"`
	LastHeartbeatAt   *string            `json:"lastHeartbeatAt"`
	CurrentDispatchID *int64             `json:"currentDispatchId"`
	Capabilities      map[string]string  `json:"capabilities"`
	UserCapabilities  map[string]string  `json:"userCapabilities"`
	Environments      []store.Membership `json:"environments"`
	RegisteredAt      string             `json:"registeredAt"`
}

func toAgent(a store.Agent) agentJSON {
	out := agentJSON{ID: a.ID, Pool: a.Pool, Name: a.Name, Hostname: a.Hostname, OS: a.OS, Arch: a.Arch, Version: a.Version,
		UpdateVersion: a.UpdateRequestedVersion, UpdateStatus: a.UpdateStatus, UpdateError: a.UpdateError,
		Status: a.State, Enabled: a.Enabled, CurrentDispatchID: a.CurrentDispatchID, Capabilities: a.SystemCapabilities,
		UserCapabilities: a.UserCapabilities, Environments: a.Environments, RegisteredAt: ts(a.RegisteredAt)}
	if a.LastHeartbeatAt != nil {
		s := ts(*a.LastHeartbeatAt)
		out.LastHeartbeatAt = &s
	}
	return out
}

// releaseName is the published binary an agent of this platform self-updates to, or "" for a
// platform nothing is published for.
func releaseName(osName, arch string) string {
	switch strings.ToLower(osName) + "/" + strings.ToLower(arch) {
	case "linux/x64", "linux/amd64":
		return "minzo-client-linux-amd64"
	case "windows/x64", "windows/amd64":
		return "minzo-client-windows-amd64.exe"
	}
	return ""
}

// agentRelease is the update offer for an agent of this platform. An empty version asks for the
// newest published build; a version asks for exactly that one, and a build that is not held is
// an error rather than a different version, because the agent checks the offer's checksum and
// then that the new binary reports the version it was asked for (ADR 0058).
//
// This reads the database rather than a process cache, so an upload is offered without restarting
// the server and every replica offers the same thing. It costs one indexed read, and only for an
// agent that has an update pending or a page that lists the fleet.
func (s *Server) agentRelease(ctx context.Context, osName, arch, version string) (protocol.AgentUpdate, error) {
	name := releaseName(osName, arch)
	if name == "" {
		return protocol.AgentUpdate{}, badRequest("no centrally published Minzo Dev binary for %s/%s", osName, arch)
	}
	f, err := s.agentFile(ctx, name, version)
	if err == nil {
		// The versioned name, not the plain one: the plain name resolves to the newest upload, so
		// offering it for a rollback would hand the agent bytes its checksum does not match.
		return protocol.AgentUpdate{Version: f.Version, URL: "/download/" + versionedName(f), SHA256: f.SHA256}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return protocol.AgentUpdate{}, err
	}
	// Nothing uploaded under this name: fall back to the copy the server image ships.
	rel, err := s.agentDirRelease(name)
	if err != nil {
		return protocol.AgentUpdate{}, err
	}
	if version != "" && version != rel.Version {
		return protocol.AgentUpdate{}, &apiError{status: http.StatusNotFound, code: "no_such_version",
			msg: "the server holds no " + name + " of version " + version}
	}
	return rel, nil
}

// agentDirRelease describes the copy of name in MZ_AGENT_DIR. hashCache keeps the digest until the
// file's size or modification time changes, so listing a fleet does not rehash the binaries.
func (s *Server) agentDirRelease(name string) (protocol.AgentUpdate, error) {
	missing := &apiError{status: http.StatusServiceUnavailable, code: "agent_binary_missing",
		msg: "the server has no published " + name}
	path := filepath.Join(s.opts.AgentDir, name)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return protocol.AgentUpdate{}, missing
	}
	sum, err := s.hashes.sum(path, st.Size(), st.ModTime())
	if err != nil {
		return protocol.AgentUpdate{}, missing
	}
	// build-agents.sh writes the binary's version beside it; without that file the binary is taken
	// to be the server's own build, as the server image ships them together.
	v := s.opts.AgentVersion
	if vb, err := os.ReadFile(path + ".version"); err == nil {
		v = strings.TrimSpace(string(vb))
	}
	return protocol.AgentUpdate{Version: v, URL: "/download/" + name, SHA256: sum}, nil
}

// agentReleases is the offer for each centrally published platform, keyed by release name and
// read once for a request that judges a whole fleet. agentRelease reads the database, so asking
// it per agent would be a query per row, and inside RequestPoolUpdate it would run while that
// function still holds a cursor open on its transaction.
func (s *Server) agentReleases(ctx context.Context, version string) map[string]protocol.AgentUpdate {
	out := map[string]protocol.AgentUpdate{}
	for _, v := range versionedFiles {
		if v.kind != "binary" {
			continue
		}
		if rel, err := s.agentRelease(ctx, v.os, v.arch, version); err == nil {
			out[v.name] = rel
		}
	}
	return out
}

// release is the offer for an agent's platform out of a map agentReleases built. The agent's own
// names for its platform (linux/x64) resolve through releaseName, as everywhere else.
func release(m map[string]protocol.AgentUpdate, osName, arch string) (protocol.AgentUpdate, bool) {
	rel, ok := m[releaseName(osName, arch)]
	return rel, ok
}

// olderVersion reports whether agent version have is older than want, comparing the leading
// dotted numbers (1.2.10 > 1.2.9). A version with no leading number, such as dev, is older than
// any numbered one, and a want with none updates nothing, so the button never downgrades.
func olderVersion(have, want string) bool {
	h, w := versionParts(have), versionParts(want)
	if w == nil {
		return false
	}
	if h == nil {
		return true
	}
	for i := range max(len(h), len(w)) {
		var a, b int
		if i < len(h) {
			a = h[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			return a < b
		}
	}
	return false
}

func versionParts(v string) []int {
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			// 1.2.3-rc1: keep the digits before the first non-digit, then stop.
			d := strings.IndexFunc(p, func(r rune) bool { return r < '0' || r > '9' })
			if n, err = strconv.Atoi(p[:max(d, 0)]); err == nil {
				out = append(out, n)
			}
			break
		}
		out = append(out, n)
	}
	return out
}

// agentStates are the values of an agent's status and of the ?status= filter.
var agentStates = map[string]bool{"idle": true, "busy": true, "offline": true, "disabled": true}

// agents lists agents, filtered by ?pool=, ?status= and ?registeredBy= (the id of the
// registration token that last registered them, plan R38). At Own, only agents that the caller's
// own tokens registered are listed (plan R18).
func (s *Server) agents(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	f := store.AgentFilter{Pool: q.Get("pool"), State: q.Get("status"), Owner: globalListOwner(c, rbac.AgentsView)}
	if f.State != "" && !agentStates[f.State] {
		return badRequest("status must be idle, busy, offline or disabled")
	}
	if v := q.Get("registeredBy"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("registeredBy must be the id of a registration token")
		}
		f.RegisteredBy = &id
	}
	as, err := store.ListAgents(c.ctx(), s.pool, f, after, limit)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, paged(s.agentItems(c.ctx(), as), limit, func(a agentJSON) int64 { return a.ID }))
	return nil
}

// agentItems is as with updateAvailable. One map serves them all: agentRelease reads the database, so
// asking it per agent would be a query per row.
func (s *Server) agentItems(ctx context.Context, as []store.Agent) []agentJSON {
	rels := s.agentReleases(ctx, "")
	items := make([]agentJSON, len(as))
	for i, a := range as {
		items[i] = toAgent(a)
		rel, ok := release(rels, a.OS, a.Arch)
		items[i].UpdateAvailable = ok && olderVersion(a.Version, rel.Version)
	}
	return items
}

// updateAgent enables or disables an agent and replaces its user capabilities as a whole; an
// empty map clears them.
func (s *Server) updateAgent(c *call) error {
	var b struct {
		Enabled          *bool
		UserCapabilities map[string]string
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Enabled == nil && b.UserCapabilities == nil {
		return badRequest("send enabled, userCapabilities or both")
	}
	if err := checkCapabilities(b.UserCapabilities); err != nil {
		return err
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("agent")
	}
	var a store.Agent
	err = s.tx(c, func(tx pgx.Tx) error {
		cur, err := store.AgentByID(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := access(c, rbac.AgentsEdit, "", store.Owns(cur.Owner, c.p.User.ID), "agent"); err != nil {
			return err
		}
		if err := store.UpdateAgent(c.ctx(), tx, id, b.Enabled, b.UserCapabilities); err != nil {
			return err
		}
		data := map[string]any{}
		if b.Enabled != nil {
			data["enabled"] = *b.Enabled
		}
		if b.UserCapabilities != nil {
			data["userCapabilities"] = b.UserCapabilities
		}
		if a, err = store.AgentByID(c.ctx(), tx, id); err != nil {
			return err
		}
		view := func(a store.Agent) any {
			return map[string]any{"enabled": a.Enabled, "userCapabilities": a.UserCapabilities}
		}
		data["name"] = cur.Name
		return c.audit(tx, "agent.update", "agent", itoa(id), changed(data, view(cur), view(a)))
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, s.agentItems(c.ctx(), []store.Agent{a})[0])
	return nil
}

// checkCapabilities checks user capabilities. Demands match names ignoring case, so two names
// that differ only in case are refused.
func checkCapabilities(caps map[string]string) error {
	seen := map[string]bool{}
	for k, v := range caps {
		if n := utf8.RuneCountInString(k); n < 1 || n > 100 || strings.ContainsAny(k, " \t\r\n") {
			return badRequest("capability name %q must be 1 to 100 characters without spaces", k)
		}
		if utf8.RuneCountInString(v) > 1000 {
			return badRequest("capability %q: value must be at most 1000 characters", k)
		}
		if seen[strings.ToLower(k)] {
			return badRequest("capability %q is given twice; names ignore case", k)
		}
		seen[strings.ToLower(k)] = true
	}
	return nil
}

// deleteAgent removes an agent and its environment resources. Its secret stops working at once,
// and the dispatches it ran or was pinned to fail with AgentLost.
func (s *Server) deleteAgent(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("agent")
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		a, err := store.AgentByID(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		if err := access(c, rbac.AgentsDelete, "", store.Owns(a.Owner, c.p.User.ID), "agent"); err != nil {
			return err
		}
		if err := store.DeleteAgent(c.ctx(), tx, id); err != nil {
			return err
		}
		return c.audit(tx, "agent.delete", "agent", itoa(id), map[string]any{"name": a.Name, "pool": a.Pool})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// updateVersionBody reads the optional {"version": "1.4.0"} of an update request. No body at all
// keeps the behaviour the UI and any existing script already rely on: update to the newest build.
func updateVersionBody(c *call) (string, error) {
	if c.r.ContentLength == 0 {
		return "", nil
	}
	var b struct{ Version string }
	if err := decode(c, &b); err != nil {
		return "", err
	}
	if b.Version == "" {
		return "", nil
	}
	if _, _, err := parseAgentFileName("minzo-client-linux-amd64-" + b.Version); err != nil {
		return "", badRequest("version %q is not a version this server can hold", b.Version)
	}
	return b.Version, nil
}

// lockOffer share-locks the uploaded version an offer came from, so a delete cannot remove it
// between the offer being resolved and the agents being pointed at it.
//
// An offer from MZ_AGENT_DIR has no row to lock, and nothing can delete it either; it is told
// apart by its URL, which is the plain name, while an upload's URL always carries its version. A
// missing row for an uploaded version therefore means a delete won the race, and the caller is
// refused rather than left asking agents for a version that is gone.
func lockOffer(ctx context.Context, tx pgx.Tx, rel protocol.AgentUpdate, osName, arch string) error {
	if rel.URL == "/download/"+releaseName(osName, arch) {
		return nil // the copy the server image shipped
	}
	if err := store.LockAgentVersion(ctx, tx, rel.Version); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return conflictErr("version %s was deleted while this update was being prepared; try again", rel.Version)
		}
		return err
	}
	return nil
}

// requestAgentUpdate asks one agent to install a version. With a version named it may be a
// downgrade: that is the rollback, and it is why the check below is skipped for an explicit
// version while the no-body call still refuses to move an agent backwards by accident.
func (s *Server) requestAgentUpdate(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("agent")
	}
	want, err := updateVersionBody(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		a, err := store.AgentByID(c.ctx(), tx, id)
		if err != nil {
			return err
		}
		// agents.update is Ownable, so an Own-scoped caller may update only their own agents.
		if err := access(c, rbac.AgentsUpdate, "", store.Owns(a.Owner, c.p.User.ID), "agent"); err != nil {
			return err
		}
		rel, err := s.agentRelease(c.ctx(), a.OS, a.Arch, want)
		if err != nil {
			return err
		}
		// FOR SHARE on the version row, which delete takes FOR UPDATE, so a delete cannot commit
		// between resolving this version and the agent being pointed at it. The version was
		// resolved outside this transaction, so without the lock a delete could commit in between
		// and the agent would be asked for a version that no longer exists -- and then stay
		// drained for ever, which is the failure this whole milestone exists to remove.
		if err := lockOffer(c.ctx(), tx, rel, a.OS, a.Arch); err != nil {
			return err
		}
		if want == "" && !olderVersion(a.Version, rel.Version) {
			return conflictErr("agent %q already runs %s or newer", a.Name, rel.Version)
		}
		if want != "" && a.Version == rel.Version {
			return conflictErr("agent %q already runs %s", a.Name, rel.Version)
		}
		if err := store.RequestAgentUpdate(c.ctx(), tx, id, rel.Version); err != nil {
			return err
		}
		return c.audit(tx, "agent.update.request", "agent", itoa(id), map[string]any{"version": rel.Version,
			"from": a.Version, "rollback": olderVersion(rel.Version, a.Version)})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("agent")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *Server) requestPoolUpdate(c *call) error {
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("pool")
	}
	want, err := updateVersionBody(c)
	if err != nil {
		return err
	}
	// A pool has no per-user owner, and this updates every owner's agents in it, so require
	// agents.update at All scope; an Own-scoped grant is 403 own_scope (F9).
	if err := allowed(c, rbac.AgentsUpdate, "", false); err != nil {
		return err
	}
	// Resolved before the transaction opens its cursor: RequestPoolUpdate calls this back while
	// its rows are still open, and agentRelease queries the database.
	rels := s.agentReleases(c.ctx(), want)
	if want != "" && len(rels) == 0 {
		return notFound("agent version " + want)
	}
	var n int64
	err = s.tx(c, func(tx pgx.Tx) error {
		if _, err := store.PoolNameByID(c.ctx(), tx, id); err != nil {
			return err
		}
		// Every offer this call may hand out, whether or not a version was named: the newest-only
		// path resolves an uploaded version too, and a delete racing it would drain those agents.
		for _, v := range versionedFiles {
			if rel, ok := rels[v.name]; ok {
				if err := lockOffer(c.ctx(), tx, rel, v.os, v.arch); err != nil {
					return err
				}
			}
		}
		// A pool may contain mixed operating systems; only centrally published platforms are queued.
		var err error
		n, err = store.RequestPoolUpdate(c.ctx(), tx, id, func(osName, arch, v string) (string, bool) {
			rel, ok := release(rels, osName, arch)
			if !ok {
				return "", false
			}
			// A named version is installed on every agent not already running it, including a
			// downgrade; without one only agents that are behind are asked.
			if want != "" {
				return rel.Version, v != rel.Version
			}
			return rel.Version, olderVersion(v, rel.Version)
		})
		if err != nil {
			return err
		}
		return c.audit(tx, "agent.update.pool.request", "pool", itoa(id),
			map[string]any{"agents": n, "version": want})
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("pool")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusAccepted, map[string]any{"agents": n})
	return nil
}
