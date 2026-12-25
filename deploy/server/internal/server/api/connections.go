// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

type pollStateJSON struct {
	LastPollAt *string `json:"lastPollAt"`
	NextPollAt *string `json:"nextPollAt"`
	LastResult *string `json:"lastResult"`
	LastError  *string `json:"lastError"`
}

// statusStateJSON is the delivery state of a connection's statuses (R35).
type statusStateJSON struct {
	Stopped     int     `json:"stopped"`     // undelivered statuses whose delivery stopped
	LastError   *string `json:"lastError"`   // the newest failed post of any status
	LastErrorAt *string `json:"lastErrorAt"` // when it failed
}

// webhookSilentAfter is how long a webhook-only connection with a pipeline may go without a delivery
// before the Connections screen suggests poll mode: a cloud host cannot reach an internal server.
const webhookSilentAfter = 15 * time.Minute

// connectionJSON is a connection without its secrets (R3). The git fields are left out on the
// other kinds.
type connectionJSON struct {
	ID                  int64            `json:"id"`
	Project             string           `json:"project"`
	Name                string           `json:"name"`
	Kind                string           `json:"kind"`
	Provider            *string          `json:"provider,omitempty"`      // a cloud connection's provider (aws|azure|oci)
	DefaultRegion       *string          `json:"defaultRegion,omitempty"` // a cloud connection's optional default region
	URL                 string           `json:"url"`
	WebhookURL          string           `json:"webhookUrl,omitempty"`
	TriggerMode         string           `json:"triggerMode,omitempty"`
	PollIntervalSeconds int              `json:"pollIntervalSeconds,omitempty"`
	ReportStatus        *bool            `json:"reportStatus,omitempty"`
	PollState           *pollStateJSON   `json:"pollState,omitempty"`
	WebhookLastAt       *string          `json:"webhookLastAt,omitempty"` // the last verified webhook delivery; absent: none yet
	WebhookSilent       bool             `json:"webhookSilent,omitempty"` // webhook-only, a pipeline registered, and no delivery for webhookSilentAfter
	StatusState         *statusStateJSON `json:"statusState,omitempty"`
	CreatedAt           string           `json:"createdAt"`
}

// toConnection returns c as the API shows it, with the delivery state of its statuses read from db.
func (s *Server) toConnection(ctx context.Context, db store.DB, c store.Connection) (connectionJSON, error) {
	out := connectionJSON{ID: c.ID, Project: c.Project, Name: c.Name, Kind: c.Kind, Provider: c.Provider,
		DefaultRegion: c.DefaultRegion, URL: c.URL, CreatedAt: ts(c.CreatedAt)}
	if gitprovider.IsGit(c.Kind) {
		out.WebhookURL = strings.TrimSuffix(s.opts.PublicURL, "/") + "/api/hooks/" + itoa(c.ID)
		out.TriggerMode, out.PollIntervalSeconds, out.ReportStatus = c.TriggerMode, c.PollIntervalSeconds, &c.ReportStatus
		out.WebhookLastAt = optTS(c.WebhookLastAt)
		out.WebhookSilent = c.TriggerMode == "webhook" && c.WebhookLastAt == nil && c.FirstPipelineAt != nil &&
			time.Since(*c.FirstPipelineAt) > webhookSilentAfter
		p := c.Poll
		out.PollState = &pollStateJSON{LastPollAt: optTS(p.LastPollAt), NextPollAt: optTS(p.NextPollAt), LastResult: p.LastResult,
			LastError: p.LastError}
		// shortcut: each connection's statusState is one more query, so a list page of n connections
		// makes n; read it in ListConnections' query when connection lists grow to hundreds (TD-52).
		st, err := store.ConnectionStatusState(ctx, db, c.ID)
		if err != nil {
			return out, err
		}
		out.StatusState = &statusStateJSON{Stopped: st.Stopped, LastErrorAt: optTS(st.LastErrorAt)}
		if st.LastError != "" {
			out.StatusState.LastError = &st.LastError
		}
	}
	return out, nil
}

func optTS(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

// connectionFields are the fields a create sets and an edit may change. An omitted field keeps
// its value; webhookSecret null or "" clears the secret.
type connectionFields struct {
	Name                *string
	Provider            *string // cloud only, set once on create; an edit may not change it
	DefaultRegion       *string // cloud only, editable; "" or null clears it
	URL                 *string
	Auth                *gitprovider.Auth
	WebhookSecret       json.RawMessage
	TriggerMode         *string
	PollIntervalSeconds *int32
	ReportStatus        *bool
}

var connectionKinds = []string{gitprovider.GitHub, gitprovider.GitLab, gitprovider.MSGit, gitprovider.GenericGit, "registry", "package-feed", "kubernetes", "ssh", "winrm", "cloud", "generic"}

// maxConnectionURL is far past any real host and path; a longer url is a paste gone wrong.
const maxConnectionURL = 2048

// apply checks b against the rules of docs/api/rest.md (/api/connections) and writes it over c,
// sealing the secrets. A c without an ID is a new connection, whose auth is checked even when b
// has none. It returns the audit data of what b sets; Audit writes the secrets as "***".
func (s *Server) apply(c *store.Connection, b connectionFields) (map[string]any, error) {
	data := map[string]any{"project": c.Project}
	git := gitprovider.IsGit(c.Kind)
	if b.Name != nil {
		c.Name, data["name"] = *b.Name, *b.Name
	}
	if n := utf8.RuneCountInString(c.Name); n < 1 || n > 100 {
		return nil, badRequest("name must be 1 to 100 characters")
	}
	// A task input such as NuGetCli@1's externalFeedCredentials lists names separated by commas.
	if b.Name != nil && strings.Contains(c.Name, ",") {
		return nil, badRequest("name must not contain a comma")
	}
	if b.URL != nil && *b.URL != c.URL {
		if b.Auth == nil && c.ID != 0 {
			return nil, badRequest("a new url needs its auth too, so the stored credentials never go to another host")
		}
		c.URL, data["url"] = *b.URL, *b.URL
	}
	switch c.Kind {
	case "ssh":
		if _, err := gitprovider.CheckSSHURL(c.URL); err != nil {
			return nil, badRequest("url must be ssh://<host> or ssh://<host>:<port>")
		}
	case "winrm":
		if _, err := gitprovider.CheckWinRMURL(c.URL); err != nil {
			return nil, badRequest("url must be winrm://<host> or winrm://<host>:<port>")
		}
	case "cloud":
		// A cloud connection has no URL; its region is a task input (design D3).
		c.URL = ""
	default:
		if _, err := gitprovider.CheckConnectionURL(c.URL); err != nil || len(c.URL) > maxConnectionURL {
			return nil, badRequest("url must be an https URL without user info, query or fragment, at most %d characters", maxConnectionURL)
		}
	}
	if c.Kind == "cloud" {
		if c.ID == 0 { // create: the provider is required and fixed from here on
			if b.Provider == nil || !gitprovider.CheckCloudProvider(*b.Provider) {
				return nil, badRequest("a cloud connection needs a provider: one of aws, azure, oci")
			}
			c.Provider, data["provider"] = b.Provider, *b.Provider
		} else if b.Provider != nil && (c.Provider == nil || *b.Provider != *c.Provider) {
			return nil, badRequest("a connection's provider cannot change")
		}
		if b.DefaultRegion != nil {
			if r := strings.TrimSpace(*b.DefaultRegion); r != "" {
				c.DefaultRegion, data["defaultRegion"] = &r, r
			} else {
				c.DefaultRegion, data["defaultRegion"] = nil, ""
			}
		}
	} else if b.Provider != nil || b.DefaultRegion != nil {
		return nil, badRequest("provider and defaultRegion exist on the cloud kind only")
	}
	if b.Auth != nil || c.ID == 0 {
		a := gitprovider.Auth{}
		if b.Auth != nil {
			a = *b.Auth
		}
		a.Token = strings.TrimSpace(a.Token) // a pasted token often brings spaces or a line break
		a.Thumbprint = gitprovider.CleanThumbprint(a.Thumbprint)
		if c.Kind == "cloud" {
			if (a != gitprovider.Auth{Cloud: a.Cloud}) {
				return nil, badRequest("a cloud connection's auth has only cloud fields")
			}
			ca := protocol.CloudAuth{}
			if a.Cloud != nil {
				ca = *a.Cloud
			}
			provider := ""
			if c.Provider != nil {
				provider = *c.Provider
			}
			if err := gitprovider.CheckCloudAuth(provider, ca); err != nil {
				return nil, badRequest("%v", err)
			}
		} else if err := gitprovider.CheckAuth(c.Kind, a); err != nil {
			return nil, badRequest("%v", err)
		}
		c.Auth, data["auth"] = gitprovider.SealAuth(s.opts.Sealer, a), true
	}
	if !git && (b.WebhookSecret != nil || b.TriggerMode != nil || b.PollIntervalSeconds != nil || b.ReportStatus != nil) {
		return nil, badRequest("webhookSecret, triggerMode, pollIntervalSeconds and reportStatus exist on the git kinds only")
	}
	if b.WebhookSecret != nil {
		var secret *string
		if err := json.Unmarshal(b.WebhookSecret, &secret); err != nil {
			return nil, badRequest("webhookSecret must be a string or null")
		}
		c.WebhookSecret, data["webhookSecret"] = nil, true
		if secret != nil && *secret != "" {
			c.WebhookSecret = s.opts.Sealer.Seal(gitprovider.WebhookSecretPurpose, []byte(*secret))
		}
	}
	if b.TriggerMode != nil {
		c.TriggerMode, data["triggerMode"] = *b.TriggerMode, *b.TriggerMode
	}
	if !slices.Contains([]string{"webhook", "poll", "both"}, c.TriggerMode) {
		return nil, badRequest("triggerMode must be webhook, poll or both")
	}
	if b.PollIntervalSeconds != nil {
		c.PollIntervalSeconds, data["pollIntervalSeconds"] = int(*b.PollIntervalSeconds), *b.PollIntervalSeconds
	}
	if c.PollIntervalSeconds < 30 {
		return nil, badRequest("pollIntervalSeconds must be at least 30")
	}
	if b.ReportStatus != nil {
		c.ReportStatus, data["reportStatus"] = *b.ReportStatus, *b.ReportStatus
	}
	if c.ReportStatus && c.Kind == gitprovider.GenericGit {
		return nil, badRequest("reportStatus is always false on generic-git")
	}
	return data, nil
}

// connections lists the connections the caller can see (plan R18).
func (s *Server) connections(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	cs, err := store.ListConnections(c.ctx(), s.pool, c.p.Visibility(rbac.ConnectionsView), after, limit)
	if err != nil {
		return err
	}
	items := make([]connectionJSON, len(cs))
	for i, conn := range cs {
		if items[i], err = s.toConnection(c.ctx(), s.pool, conn); err != nil {
			return err
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(c connectionJSON) int64 { return c.ID }))
	return nil
}

func (s *Server) createConnection(c *call) error {
	var b struct {
		Project, Kind string
		connectionFields
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if !slices.Contains(connectionKinds, b.Kind) {
		return badRequest("kind must be one of %s", strings.Join(connectionKinds, ", "))
	}
	if err := c.project(&b.Project); err != nil {
		return err
	}
	// The caller will own what they create (plan R18).
	if err := access(c, rbac.ConnectionsCreate, b.Project, true, "project"); err != nil {
		return err
	}
	conn := store.Connection{Project: b.Project, Kind: b.Kind, TriggerMode: "webhook", PollIntervalSeconds: 60,
		ReportStatus: gitprovider.IsGit(b.Kind) && b.Kind != gitprovider.GenericGit, CreatedBy: &c.p.User.ID}
	data, err := s.apply(&conn, b.connectionFields)
	if err != nil {
		return err
	}
	data["project"], data["name"], data["kind"], data["url"] = conn.Project, conn.Name, conn.Kind, conn.URL
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		conn, err = store.CreateConnection(c.ctx(), tx, conn)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return notFound("project")
		case errors.Is(err, store.ErrConflict):
			return conflictErr("connection %q exists in project %q", conn.Name, conn.Project)
		case err != nil:
			return err
		}
		if err := c.audit(tx, "connection.create", "connection", itoa(conn.ID), data); err != nil {
			return err
		}
		return store.SyncPollSet(c.ctx(), tx)
	})
	if err != nil {
		return err
	}
	return s.writeConnection(c, http.StatusCreated, conn)
}

// testConnection checks the url and credentials of a connection that is not saved yet, by asking
// the host for one repository. It stores nothing. Only the kinds with a repository list can be
// tested; the others have no call that needs no repository and answer tested false.
func (s *Server) testConnection(c *call) error {
	var b struct {
		Project, Kind, URL string
		Auth               gitprovider.Auth
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := c.project(&b.Project); err != nil {
		return err
	}
	if err := access(c, rbac.ConnectionsCreate, b.Project, true, "project"); err != nil {
		return err
	}
	if !gitprovider.Listable(b.Kind) {
		writeJSON(c.w, http.StatusOK, map[string]bool{"ok": false, "tested": false})
		return nil
	}
	if _, err := gitprovider.CheckConnectionURL(b.URL); err != nil {
		return badRequest("url must be an https URL without user info, query or fragment")
	}
	b.Auth.Token = strings.TrimSpace(b.Auth.Token)
	if err := gitprovider.CheckAuth(b.Kind, b.Auth); err != nil {
		return badRequest("%v", err)
	}
	if n, err := store.RecordAttempt(c.ctx(), s.pool, "conntest:"+itoa(c.p.User.ID)); err != nil {
		return err
	} else if n > repoCalls {
		return errRateLimited
	}
	hc, err := s.hostClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx(), 30*time.Second)
	defer cancel()
	_, err = gitprovider.ListRepositories(ctx, hc, b.Kind, b.URL, b.Auth, "", "", 1)
	var rl *gitprovider.RateLimitError
	switch {
	case errors.As(err, &rl):
		return &apiError{status: http.StatusTooManyRequests, code: "rate_limited",
			msg: "the git host is limiting calls; try again after " + rl.Until.UTC().Format("15:04 MST")}
	case err != nil:
		return hostUnreachable("the host did not accept the url and credentials: %v", err)
	}
	writeJSON(c.w, http.StatusOK, map[string]bool{"ok": true, "tested": true})
	return nil
}

// pathConnection loads the {id} connection and checks perm in its project.
func (s *Server) pathConnection(c *call, perm rbac.Permission) (store.Connection, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Connection{}, notFound("connection")
	}
	conn, err := store.ConnectionByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return conn, notFound("connection")
	}
	if err != nil {
		return conn, err
	}
	return conn, access(c, perm, conn.Project, store.Owns(conn.CreatedBy, c.p.User.ID), "connection")
}

// updateConnection changes a connection's fields; kind and project never change (KTD17). A URL
// change marks its repositories unbaselined and recomputes their pipelines' status keys.
func (s *Server) updateConnection(c *call) error {
	var b connectionFields
	if err := decode(c, &b); err != nil {
		return err
	}
	conn, err := s.pathConnection(c, rbac.ConnectionsEdit)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if conn, err = store.LockConnection(c.ctx(), tx, conn.ID); err != nil {
			return err
		}
		view := func(n store.Connection) any {
			return map[string]any{"name": n.Name, "url": n.URL, "defaultRegion": n.DefaultRegion, "triggerMode": n.TriggerMode,
				"pollIntervalSeconds": n.PollIntervalSeconds, "reportStatus": n.ReportStatus}
		}
		old := view(conn)
		var data map[string]any
		if data, err = s.apply(&conn, b); err != nil {
			return err
		}
		data["project"], data["name"] = conn.Project, conn.Name
		err = store.UpdateConnection(c.ctx(), tx, conn)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("the name %q is taken in project %q, or two pipelines would post the same statusName to one repository",
				conn.Name, conn.Project)
		}
		if err != nil {
			return err
		}
		if b.Auth != nil {
			// New credentials may post what the old ones could not (docs/git-hosts.md section 5.4).
			if _, err := store.RequeueStoppedStatuses(c.ctx(), tx, conn.ID); err != nil {
				return err
			}
		}
		if !conn.ReportStatus {
			// Statuses already on the host stay there (docs/git-hosts.md section 5.5).
			if _, err := store.DeleteUndeliveredStatuses(c.ctx(), tx, conn.ID); err != nil {
				return err
			}
		}
		if err := c.audit(tx, "connection.update", "connection", itoa(conn.ID), changed(data, old, view(conn))); err != nil {
			return err
		}
		if err := store.SyncPollSet(c.ctx(), tx); err != nil {
			return err
		}
		conn, err = store.ConnectionByID(c.ctx(), tx, conn.ID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("connection")
	}
	if err != nil {
		return err
	}
	return s.writeConnection(c, http.StatusOK, conn)
}

// writeConnection answers with connection conn and code.
func (s *Server) writeConnection(c *call, code int, conn store.Connection) error {
	out, err := s.toConnection(c.ctx(), s.pool, conn)
	if err != nil {
		return err
	}
	writeJSON(c.w, code, out)
	return nil
}

// deleteConnection deletes a connection that no pipeline uses (R5, AS6).
func (s *Server) deleteConnection(c *call) error {
	conn, err := s.pathConnection(c, rbac.ConnectionsDelete)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		err := store.DeleteConnection(c.ctx(), tx, conn.ID)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("connection %q is used by a pipeline", conn.Name)
		}
		if err != nil {
			return err
		}
		if err := c.audit(tx, "connection.delete", "connection", itoa(conn.ID), map[string]any{"project": conn.Project,
			"name": conn.Name, "kind": conn.Kind}); err != nil {
			return err
		}
		return store.SyncPollSet(c.ctx(), tx)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("connection")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
