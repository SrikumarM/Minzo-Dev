// SPDX-License-Identifier: Apache-2.0

// Package api serves the /api routes of minzo-server. Every user route is declared in one table with
// the permission it needs, and every request passes the same gates before its handler runs:
// authentication, the CSRF header, the one-time-password gate, then the permission check
// (docs/rbac.md, ADR 0012). The agent API under /api/agent/v1 has its own table and gate, which
// accept only agent credentials (ADR 0013).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/dispatcher"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/mcp"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
	"minzo.dev/minzo/internal/version"
)

// Server serves the API.
type Server struct {
	pool    *pgxpool.Pool
	rbac    *rbac.Cache
	authn   *auth.Authenticator
	proxies []netip.Prefix
	log     *slog.Logger
	routes  []route
	mux     *http.ServeMux
	disp    *dispatcher.Dispatcher
	opts    Options
	oidc    *auth.OIDC
	// hashes keeps the digest of each file in MZ_AGENT_DIR until that file changes, so listing a
	// fleet does not rehash the binaries. The uploaded versions carry their own digest, taken as
	// the upload streamed through the server, so they are not in here (ADR 0058).
	hashes hashCache
	// authPolicy caches the sign-in policy for authPolicyTTL, because a policy value is read on
	// nearly every request (ADR 0057). setAuthSettings clears it on this replica.
	authPolicy atomic.Pointer[cachedPolicy]
	// checkSlots bounds the pipeline checks that reach a git host at once on this replica.
	checkSlots chan struct{}
	// mcp serves POST /api/mcp. Its tools loop back through this server, so it is built after it.
	mcp http.Handler
}

// Options are the settings the API needs.
type Options struct {
	SessionTTL     time.Duration
	TrustedProxies []netip.Prefix
	Log            *slog.Logger

	// Hub wakes held job polls; without one a poll only ends at its deadline.
	Hub *dispatcher.Hub
	// RunViews wakes run page event streams by run id; without one a stream only sends keepalives,
	// and the page falls back to polling.
	RunViews *dispatcher.Hub
	// PollStop ends every held job poll when it is done, so a stopping server does not wait for them.
	PollStop context.Context
	// Heartbeat is the interval agents are told to heartbeat at (default 10 s).
	Heartbeat time.Duration
	// LostClaim is how old an unreported claim must be before a heartbeat requeues or fails it
	// (default 30 s).
	LostClaim time.Duration
	// RequireSealedSecrets is MZ_REQUIRE_SEALED_SECRETS: a claim with secrets for an agent without
	// a seal key fails instead of sending them in plain.
	RequireSealedSecrets bool

	// Sealer seals and opens the connections' auth and webhook secrets, run variables, and the
	// library's secrets and files; the connection, pipeline, webhook, library and job routes and
	// the claim need it.
	Sealer *secrets.Sealer
	// Wake wakes this replica's trigger queue workers after a webhook delivery or a new pipeline
	// queued an event; nil: none.
	Wake func()
	// PublicURL is MZ_PUBLIC_URL, the base of each connection's webhookUrl.
	PublicURL string
	// Mirrors are this replica's git mirrors; registering a pipeline asks the host through them.
	Mirrors *gitprovider.Mirrors
	// Runs compiles and creates manual runs.
	Runs *runs.Creator
	// Objects is the artifact bucket; the artifact routes hand out its URLs.
	Objects objects.Store
	// Tasks is the compiler's task catalogue, which GET /api/tasks lists.
	Tasks *tasks.Catalog
	// AgentDir contains the centrally published Minzo Dev binaries. AgentVersion is the version
	// stamped into those binaries for update offers.
	AgentDir, AgentVersion string
	// Notifier sends the test messages of the notification channels (ADR 0036); nil: a sender with no email.
	Notifier *notify.Sender
	// LogRetentionDays is MZ_LOG_RETENTION_DAYS, which the retention routes report beside the policy.
	// (Artifact retention and kept-runs are admin settings in retention_settings, not here.)
	LogRetentionDays int
	// Backups runs the database backups and restores (ADR 0047); nil: one with no bucket settings.
	Backups *backup.Service
	// StopLoops stops the server's background loops before a live restore, and Restart exits the
	// server after it; nil: nothing.
	StopLoops, Restart func()
	// OIDC is the OpenID Connect client of single sign-on (ADR 0048); nil: one with the guarded
	// HTTP client.
	OIDC *auth.OIDC
	// SetupTokenFile is the file the first-run setup token was written to, deleted when the token
	// is claimed (ADR 0062); "": none, and the claim deletes nothing.
	SetupTokenFile string
}

// route is a declared route with its handler.
type route struct {
	rbac.Route
	h func(*call) error
	// pending routes stay open to a user who must still change their one-time password.
	pending bool
	// image routes are public GETs the browser loads as an <img> or favicon, which cannot set the
	// X-Requested-With header, so they are exempt from the CSRF-header requirement below. Safe: they
	// are read-only and return only an image.
	image bool
	// critical names the kinds of change the route makes when they can need the approval of other
	// people, such as user.delete (ADR 0071); empty: it never does.
	critical []string
}

// call is one request on its way through the gates.
type call struct {
	s      *Server
	w      http.ResponseWriter
	r      *http.Request
	rt     route
	caller auth.Caller
	p      *rbac.Principal // nil on a public route
	// Set while a critical change runs inside another call (ADR 0071): the transaction it joins, the
	// request it carries out, whether it is a trial that will be rolled back, and the events it wrote.
	txn     pgx.Tx
	request int64
	trial   bool
	events  *[]store.RequestEvent
}

func (c *call) ctx() context.Context { return c.r.Context() }

// New returns the API server over pool, judging callers by the role matrix of roles.
func New(pool *pgxpool.Pool, roles *rbac.Cache, o Options) *Server {
	return newServer(pool, roles, o)
}

func newServer(pool *pgxpool.Pool, roles *rbac.Cache, o Options, extra ...route) *Server {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Hub == nil {
		o.Hub = dispatcher.NewHub(o.Log)
	}
	if o.RunViews == nil {
		o.RunViews = dispatcher.NewHub(o.Log)
	}
	if o.PollStop == nil {
		o.PollStop = context.Background()
	}
	if o.Notifier == nil {
		o.Notifier = notify.NewSender(o.Sealer, pool)
	}
	if o.Wake == nil {
		o.Wake = func() {}
	}
	if o.Backups == nil {
		o.Backups = (&backup.Service{Pool: pool, Log: o.Log}).Init()
	}
	if o.StopLoops == nil {
		o.StopLoops = func() {}
	}
	if o.Restart == nil {
		o.Restart = func() {}
	}
	if o.OIDC == nil {
		o.OIDC = &auth.OIDC{}
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = 10 * time.Second
	}
	if o.LostClaim == 0 {
		o.LostClaim = 30 * time.Second
	}
	s := &Server{pool: pool, rbac: roles,
		proxies: o.TrustedProxies, log: o.Log, mux: http.NewServeMux(), disp: dispatcher.New(pool, o.Hub, o.Log, o.Sealer), opts: o, oidc: o.OIDC,
		checkSlots: make(chan struct{}, maxChecksRunning)}
	// The idle timeout is the sign-in policy's; MZ_SESSION_TTL stands in only while the policy
	// cannot be read, which is a database the next statement would fail on anyway (ADR 0057).
	s.authn = &auth.Authenticator{DB: pool, Idle: func(ctx context.Context) time.Duration {
		if st, err := s.policy(ctx); err == nil {
			return st.Idle()
		}
		return o.SessionTTL
	}}
	s.routes = append(s.table(), extra...)
	for _, rt := range s.routes {
		s.mux.HandleFunc(rt.Method+" "+rt.Pattern, s.handle(rt))
	}
	for _, rt := range s.agentTable() {
		s.mux.HandleFunc(rt.method+" "+rt.pattern, s.handleAgent(rt))
	}
	// Outside both tables: a host sends no session, token or X-Requested-With (KTD17).
	s.mux.HandleFunc("POST /api/hooks/{id}", s.hook)
	// Outside the table too: a provider's redirect sends no X-Requested-With (ADR 0048).
	s.mux.HandleFunc("GET "+callbackPath, s.oidcCallback)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, notFound("route").(*apiError))
	})
	// Built last and over s itself: every MCP tool runs its REST route through these same gates.
	s.mcp = mcp.New(s, version.Version)
	return s
}

// ServeHTTP serves the API, or answers 503 to every call while a restore runs (ADR 0047).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.opts.Backups.Maintenance() {
		writeError(w, errMaintenance)
		return
	}
	s.mux.ServeHTTP(w, r.WithContext(store.WithOrigin(r.Context(), s.origin(r))))
}

// origin is what the audit log keeps about where r came from: the client's address, the addresses
// the proxies passed on when they say more than that, and the program that called. The last two are
// the sender's own words: they help a reader, and no check may trust them.
func (s *Server) origin(r *http.Request) map[string]any {
	addr := auth.ClientAddr(r, s.proxies)
	o := map[string]any{"address": addr}
	if fwd := strings.Join(r.Header.Values("X-Forwarded-For"), ", "); fwd != "" && fwd != addr {
		o["forwardedFor"] = fwd[:min(len(fwd), 256)]
	}
	if ua := r.UserAgent(); ua != "" {
		o["userAgent"] = ua[:min(len(ua), 256)]
	}
	return o
}

// Routes returns every declared route.
func (s *Server) Routes() []rbac.Route {
	out := make([]rbac.Route, len(s.routes))
	for i, rt := range s.routes {
		out[i] = rt.Route
	}
	return out
}

// table declares every route. A route added in a later milestone needs a row here, or in its
// area's routes function, and a row in the matrix test (plan KTD3).
func (s *Server) table() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm}, h: h}
	}
	sessionOnly := func(rt route) route { rt.SessionOnly = true; return rt }
	pending := func(rt route) route { rt.pending = true; return rt }
	// project routes act on an object of a project; the handler checks the object's project.
	project := func(rt route) route { rt.Judged = rbac.Project; return rt }
	return slices.Concat([]route{
		r("POST", "/api/auth/login", rbac.Public, s.login),
		pending(sessionOnly(r("POST", "/api/auth/logout", rbac.Authenticated, s.logout))),
		pending(r("GET", "/api/me", rbac.Authenticated, s.me)),
		pending(r("POST", "/api/me/password", rbac.Authenticated, s.changePassword)),
		r("GET", "/api/me/preferences", rbac.Authenticated, s.myPreferences),
		r("PUT", "/api/me/preferences", rbac.Authenticated, s.setMyPreferences),
		r("GET", "/api/me/tokens", rbac.Authenticated, s.myTokens),
		sessionOnly(r("POST", "/api/me/tokens", rbac.Authenticated, s.createToken)),
		r("DELETE", "/api/me/tokens/{id}", rbac.Authenticated, s.revokeMyToken),
		r("GET", "/api/permissions", rbac.Authenticated, s.permissions),
		r("GET", "/api/roles", rbac.Authenticated, s.roles),
		r("GET", "/api/projects", rbac.Authenticated, s.projects),
		critical("project.create", r("POST", "/api/projects", rbac.ProjectsCreate, s.createProject)),
		r("GET", "/api/projects/{id}/delete-preview", rbac.ProjectsDelete, s.projectDeletePreview),
		critical("project.delete", r("DELETE", "/api/projects/{id}", rbac.ProjectsDelete, s.deleteProject)),
		r("GET", "/api/users", rbac.UsersView, s.users),
		critical("user.create", critical("user.roles", sessionOnly(r("POST", "/api/users", rbac.UsersCreate, s.createUser)))),
		r("GET", "/api/users/{id}", rbac.UsersView, s.user),
		critical("user.roles", critical("user.signin", r("PATCH", "/api/users/{id}", rbac.UsersEdit, s.updateUser))),
		critical("user.delete", sessionOnly(r("DELETE", "/api/users/{id}", rbac.UsersDisable, s.deleteUser))),
		critical("user.password", sessionOnly(r("POST", "/api/users/{id}/password-reset", rbac.UsersResetPassword, s.resetPassword))),
		r("GET", "/api/users/{id}/tokens", rbac.UsersTokens, s.userTokens),
		r("DELETE", "/api/users/{id}/tokens/{tokenId}", rbac.UsersTokens, s.revokeUserToken),
		r("GET", "/api/audit", rbac.AuditView, s.audit),
		r("GET", "/api/regtokens", rbac.RegTokensView, s.regTokens),
		critical("regtoken.save", r("POST", "/api/regtokens", rbac.RegTokensCreate, s.createRegToken)),
		critical("regtoken.delete", r("POST", "/api/regtokens/{id}/revoke", rbac.RegTokensRevoke, s.revokeRegToken)),
		critical("regtoken.delete", r("DELETE", "/api/regtokens/{id}", rbac.RegTokensRevoke, s.deleteRegToken)),
		r("GET", "/api/pools", rbac.PoolsView, s.pools),
		critical("pool.create", r("POST", "/api/pools", rbac.PoolsCreate, s.createPool)),
		critical("pool.update", r("PATCH", "/api/pools/{id}", rbac.PoolsCreate, s.updatePool)),
		r("GET", "/api/pools/{id}/delete-preview", rbac.PoolsDelete, s.poolDeletePreview),
		critical("pool.delete", r("DELETE", "/api/pools/{id}", rbac.PoolsDelete, s.deletePool)),
		r("GET", "/api/agents", rbac.AgentsView, s.agents),
		r("GET", "/api/agent-packages", rbac.BinariesView, s.agentPackageList),
		r("GET", "/api/agent-versions", rbac.BinariesView, s.agentVersions),
		sessionOnly(r("POST", "/api/agent-versions/{name}", rbac.BinariesManage, s.uploadAgentVersion)),
		critical("agentversion.delete", sessionOnly(r("DELETE", "/api/agent-versions/{version}", rbac.BinariesManage, s.deleteAgentVersion))),
		critical("agentversion.default", sessionOnly(r("PUT", "/api/agent-versions/default", rbac.BinariesManage, s.setDefaultAgentVersion))),
		critical("agentversion.delete", sessionOnly(r("DELETE", "/api/agent-versions/{version}/{name}", rbac.BinariesManage, s.deleteAgentVersionFile))),
		r("GET", "/api/tasks", rbac.TasksView, s.listTasks),
		r("POST", "/api/tasks/import", rbac.TasksImport, s.importTask),
		critical("task.delete", sessionOnly(r("DELETE", "/api/tasks/{id}/versions/{version}", rbac.TasksDelete, s.deleteTaskVersion))),
		critical("task.delete", sessionOnly(r("DELETE", "/api/tasks/{id}", rbac.TasksDelete, s.deleteTask))),
		critical("agent.save", r("PATCH", "/api/agents/{id}", rbac.AgentsEdit, s.updateAgent)),
		r("GET", "/api/agents/{id}/jobs", rbac.AgentsView, s.agentJobs),
		r("GET", "/api/pools/{id}/jobs", rbac.AgentsView, s.poolJobs),
		r("POST", "/api/agents/{id}/update", rbac.AgentsUpdate, s.requestAgentUpdate),
		r("POST", "/api/pools/{id}/agents/update", rbac.AgentsUpdate, s.requestPoolUpdate),
		critical("agent.delete", r("DELETE", "/api/agents/{id}", rbac.AgentsDelete, s.deleteAgent)),
		project(r("GET", "/api/environments", rbac.EnvironmentsView, s.environments)),
		critical("environment.save", project(r("POST", "/api/environments", rbac.EnvironmentsCreate, s.createEnvironment))),
		critical("environment.save", project(r("PATCH", "/api/environments/{id}", rbac.EnvironmentsEdit, s.updateEnvironment))),
		critical("environment.delete", project(r("DELETE", "/api/environments/{id}", rbac.EnvironmentsDelete, s.deleteEnvironment))),
		project(r("PUT", "/api/projects/{p}/environments/order", rbac.EnvironmentsEdit, s.setEnvironmentOrder)),
		project(r("GET", "/api/environments/{id}/checks", rbac.EnvironmentsView, s.checks)),
		critical("environment.checks", project(r("POST", "/api/environments/{id}/checks", rbac.EnvironmentsChecksEdit, s.replaceChecks))),
		project(r("GET", "/api/environments/{id}/resources", rbac.EnvironmentsView, s.resources)),
		critical("environment.targets", project(r("PATCH", "/api/environments/{id}/resources/{resourceId}", rbac.EnvironmentsResourcesEdit, s.updateResource))),
		critical("environment.targets", project(r("DELETE", "/api/environments/{id}/resources/{resourceId}", rbac.EnvironmentsResourcesEdit, s.deleteResource))),
		// The handler also checks environments.pools.add (ADR 0067).
		critical("environment.targets", project(r("POST", "/api/environments/{id}/resources", rbac.EnvironmentsResourcesEdit, s.addPoolResource))),
		project(r("GET", "/api/environments/{id}/resources/{resourceId}/agents", rbac.EnvironmentsView, s.poolResourceAgents)),
		project(r("GET", "/api/connections", rbac.ConnectionsView, s.connections)),
		critical("connection.save", project(r("POST", "/api/connections", rbac.ConnectionsCreate, s.createConnection))),
		project(r("POST", "/api/connections/test", rbac.ConnectionsCreate, s.testConnection)),
		critical("connection.save", project(r("PATCH", "/api/connections/{id}", rbac.ConnectionsEdit, s.updateConnection))),
		critical("connection.delete", project(r("DELETE", "/api/connections/{id}", rbac.ConnectionsDelete, s.deleteConnection))),
		project(r("GET", "/api/variable-groups", rbac.VariableGroupsView, s.variableGroups)),
		critical("variablegroup.save", project(r("POST", "/api/variable-groups", rbac.VariableGroupsCreate, s.createVariableGroup))),
		critical("variablegroup.save", project(r("PATCH", "/api/variable-groups/{id}", rbac.VariableGroupsEdit, s.updateVariableGroup))),
		critical("variablegroup.delete", project(r("DELETE", "/api/variable-groups/{id}", rbac.VariableGroupsDelete, s.deleteVariableGroup))),
		project(r("GET", "/api/secure-files", rbac.SecureFilesView, s.secureFiles)),
		project(r("POST", "/api/secure-files", rbac.SecureFilesUpload, s.uploadSecureFile)),
		critical("securefile.delete", project(r("DELETE", "/api/secure-files/{id}", rbac.SecureFilesDelete, s.deleteSecureFile))),
		project(r("GET", "/api/secure-files/{id}", rbac.SecureFilesView, s.secureFileDetail)),
		critical("securefile.update", project(r("PATCH", "/api/secure-files/{id}", rbac.SecureFilesEdit, s.updateSecureFile))),
		critical("securefile.replace", project(r("POST", "/api/secure-files/{id}/content", rbac.SecureFilesEdit, s.replaceSecureFileContent))),
		critical("securefile.pipelines", project(r("PUT", "/api/secure-files/{id}/pipelines", rbac.SecureFilesEdit, s.setSecureFilePipelines))),
		project(r("GET", "/api/secure-files/{id}/checks", rbac.SecureFilesView, s.secureFileChecks)),
		critical("securefile.checks", project(r("POST", "/api/secure-files/{id}/checks", rbac.SecureFilesChecksEdit, s.replaceSecureFileChecks))),
		project(r("GET", "/api/projects/{p}/pipelines", rbac.PipelinesView, s.pipelines)),
		critical("pipeline.save", project(r("POST", "/api/projects/{p}/pipelines", rbac.PipelinesCreate, s.createPipeline))),
		project(r("POST", "/api/projects/{p}/pipelines/{id}/runs", rbac.RunsQueue, s.queueRun)),
		// runs.queue, not runs.view: the answer fetches from the git host (ADR 0021).
		project(r("GET", "/api/projects/{p}/pipelines/{id}/parameters", rbac.RunsQueue, s.pipelineParameters)),
		// The Run dialog's branch picker; like parameters it reads the git host, so runs.queue.
		project(r("GET", "/api/projects/{p}/pipelines/{id}/ref-branches", rbac.RunsQueue, s.pipelineRefBranches)),
		project(r("GET", "/api/projects/{p}/deployments/current", rbac.RunsView, s.currentDeployments)),
		project(r("GET", "/api/runs", rbac.RunsView, s.listRuns)),
		project(r("GET", "/api/runs/stats", rbac.RunsView, s.runStats)),
		project(r("GET", "/api/runs/{id}", rbac.RunsView, s.run)),
		critical("run.delete", project(r("DELETE", "/api/runs/{id}", rbac.RunsDelete, s.deleteRun))),
		project(r("GET", "/api/runs/{id}/delete-preview", rbac.RunsDelete, s.runDeletePreview)),
		project(r("GET", "/api/runs/{id}/timeline", rbac.RunsView, s.timeline)),
		project(r("GET", "/api/runs/{id}/events", rbac.RunsView, s.runEvents)),
		project(r("POST", "/api/runs/{id}/cancel", rbac.RunsCancel, s.cancelRun)),
		project(r("POST", "/api/runs/{id}/authorize", rbac.RunsAuthorize, s.authorizeRun)),
		project(r("POST", "/api/runs/{id}/stages/{name}/start", rbac.RunsStageStart, s.startStage)),
		project(r("GET", "/api/dispatches/{id}/logs", rbac.RunsView, s.dispatchLogs)),
		project(r("GET", "/api/runs/{id}/artifacts/{name}/download", rbac.RunsView, s.downloadArtifact)),
		project(r("GET", "/api/runs/{id}/tests", rbac.RunsView, s.runTests)),
		project(r("GET", "/api/runs/{id}/tests/{testRunId}", rbac.RunsView, s.runTestFailures)),
		// approve and reject apply their per-kind rules in the handler: a ManualApproval@1 approver
		// needs no approvals.decide (KTD8).
		project(r("GET", "/api/approvals", rbac.ApprovalsView, s.approvals)),
		project(r("POST", "/api/approvals/{id}/approve", rbac.ApprovalsView, s.approve)),
		project(r("POST", "/api/approvals/{id}/reject", rbac.ApprovalsView, s.reject)),
	}, s.setupRoutes(), s.roleRoutes(), s.regTokenRoutes(), s.auditRoutes(), s.guideRoutes(), s.historyRoutes(), s.environmentRoutes(),
		s.renewRoutes(), s.folderRoutes(), s.rerunRoutes(), s.leaseRoutes(), s.favouriteRoutes(), s.draftRoutes(), s.changeRoutes(), s.wizardRoutes(), s.templateRoutes(), s.notificationRoutes(), s.myNotificationRoutes(), s.retentionRoutes(),
		s.backupRoutes(), s.ssoRoutes(), s.mcpRoutes(), s.orgRoutes(), s.auditExportRoutes(), s.approvalRequestRoutes())
}

func (s *Server) handle(rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &call{s: s, w: w, r: r, rt: rt}
		if err := s.gates(c); err != nil {
			s.fail(c, err)
		}
	}
}

// gates runs the checks every route passes, in order, then the handler.
func (s *Server) gates(c *call) error {
	csrf := c.r.Header.Get("X-Requested-With") == "minzo"
	if c.rt.Perm == rbac.Public {
		if !csrf && !c.rt.image {
			return forbidden("csrf", "send the header X-Requested-With: minzo")
		}
		return c.rt.h(c)
	}
	caller, err := s.authn.Authenticate(c.r)
	if errors.Is(err, auth.ErrUnauthenticated) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	c.caller = caller
	if c.p, err = s.rbac.Principal(c.ctx(), caller.User); err != nil {
		return err
	}
	if caller.Via == auth.ViaSession && mutation(c.r) && !csrf {
		return forbidden("csrf", "send the header X-Requested-With: minzo")
	}
	if passwordDue(caller) && !c.rt.pending {
		return errPasswordDue
	}
	if mfaDue(caller) && !c.rt.pending {
		return errMFADue
	}
	// A token caller does not trip mfaDue (it is session-scoped), so an account under require_mfa that
	// has not enrolled would keep full token access. Refuse its tokens too, since enrolment is a
	// browser action a token cannot perform (F2). Without a local sign-in the rule does not apply.
	if caller.Via == auth.ViaToken && caller.User.LocalLogin && caller.User.RequireMFA && !caller.User.MFAEnabled && !c.rt.pending {
		return errMFATokenBlocked
	}
	if c.rt.SessionOnly && caller.Via != auth.ViaSession {
		return forbidden("session_only", "this call needs a signed-in browser session, not an API token")
	}
	// A project typed in any case reaches the stored one before the permission check (ADR 0025).
	if raw := c.r.PathValue("p"); raw != "" {
		stored := raw
		if err := c.project(&stored); err != nil {
			return err
		}
		c.r.SetPathValue("p", stored)
	}
	if !rbac.Require(c.p, c.rt.Route, c.r) {
		return missing(c.rt.Perm)
	}
	if len(c.rt.critical) > 0 {
		return s.holdChange(c)
	}
	return c.rt.h(c)
}

// fail writes err as the error body. A refused mutation (403 or 409) by a signed-in caller also
// writes an access.denied row, in its own transaction since the request's one rolled back.
func (s *Server) fail(c *call, err error) {
	var e *apiError
	if !errors.As(err, &e) {
		s.log.Error("request failed", "method", c.r.Method, "path", c.r.URL.Path, "err", err)
		e = errInternal
	}
	if (e.status == http.StatusForbidden || e.status == http.StatusConflict) && c.p != nil && mutation(c.r) {
		data := map[string]any{"route": c.rt.Pattern, "method": c.r.Method, "reason": e.reason}
		if e.perm != "" {
			data["permission"] = e.perm
		}
		c.signIn(data)
		ev := store.Event{ActorID: c.p.User.ID, Action: "access.denied", TargetType: "route", TargetID: c.rt.Method + " " + c.rt.Pattern, Data: data}
		if err := store.Audit(context.WithoutCancel(c.ctx()), s.pool, ev); err != nil {
			s.log.Error("audit access.denied", "err", err)
		}
	}
	if e.status == http.StatusUnauthorized && hasCookie(c.r) {
		clearCookie(c.w)
	}
	writeError(c.w, e)
}

func writeError(w http.ResponseWriter, e *apiError) {
	body := map[string]any{"code": e.code, "message": e.msg}
	if e.diagnostics != nil {
		body["diagnostics"] = e.diagnostics
	}
	writeJSON(w, e.status, map[string]any{"error": body})
}

// tx runs fn in one transaction; the handler's audit rows go in it. Inside another call's transaction
// it is a savepoint.
func (s *Server) tx(c *call, fn func(pgx.Tx) error) error {
	if c.txn != nil {
		return pgx.BeginFunc(c.ctx(), c.txn, fn)
	}
	return store.InTx(c.ctx(), s.pool, fn)
}

// db reads what the call has just written: the transaction it runs in, else the pool.
func (c *call) db() store.DB {
	if c.txn != nil {
		return c.txn
	}
	return c.s.pool
}

// hold locks the caller's user row until tx ends and refuses with 401 when a reset, disable or
// password change committed since authentication has ended the caller's credential.
func (c *call) hold(tx pgx.Tx) error {
	if c.request != 0 { // an approved change: the one who asked may have signed out since
		u, err := store.LockUser(c.ctx(), tx, c.p.User.ID)
		if err == nil && u.Disabled {
			return errUnauthorized
		}
		return err
	}
	live, err := store.HoldCredential(c.ctx(), tx, c.p.User.ID, c.caller.SessionHash, c.caller.TokenID)
	if err == nil && !live {
		return errUnauthorized
	}
	return err
}

// project replaces the project name at name, typed in any case, with its stored spelling; a name
// that matches no project stays as typed, so the usual 403 or 404 follows.
func (c *call) project(name *string) (err error) {
	if *name == "" {
		return nil
	}
	*name, err = store.ProjectName(c.ctx(), c.s.pool, *name)
	return err
}

// audit writes one event by the caller. A trial only keeps what the event says.
func (c *call) audit(db store.DB, action, targetType, targetID string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	if c.events != nil {
		e := store.RequestEvent{Action: action, TargetType: targetType, TargetID: targetID}
		b, err := json.Marshal(data) // as it reads back from the database
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &e.Data); err != nil {
			return err
		}
		*c.events = append(*c.events, e)
	}
	if c.trial {
		return nil
	}
	if c.request != 0 {
		data["approvalRequest"] = c.request
	}
	c.signIn(data)
	return store.Audit(c.ctx(), db, store.Event{ActorID: c.p.User.ID, Action: action, TargetType: targetType, TargetID: targetID, Data: data})
}

// signIn adds how the caller proved who they are: a session opened with a password or single
// sign-on, or an API token, with its id.
func (c *call) signIn(data map[string]any) {
	switch {
	case c.caller.Via == auth.ViaToken:
		data["signedInWith"], data["apiTokenId"] = "token", c.caller.TokenID
	case c.caller.User.SessionVia != "":
		data["signedInWith"] = c.caller.User.SessionVia
	}
}

// changed adds to data the fields of was and now that differ, as "old" and "new", which the audit
// log shows side by side. Both go through JSON, so a tag names the field and "-" keeps a secret out.
func changed(data map[string]any, was, now any) map[string]any {
	fields := func(v any) (m map[string]any) {
		b, _ := json.Marshal(v)
		json.Unmarshal(b, &m)
		return m
	}
	a, b := fields(was), fields(now)
	for k, v := range a {
		if w, ok := b[k]; ok && reflect.DeepEqual(v, w) {
			delete(a, k)
			delete(b, k)
		}
	}
	if len(a)+len(b) > 0 {
		data["old"], data["new"] = a, b
	}
	return data
}

// mutation reports whether r may change state: anything but GET and HEAD.
func mutation(r *http.Request) bool { return r.Method != http.MethodGet && r.Method != http.MethodHead }

func hasCookie(r *http.Request) bool {
	_, err := r.Cookie(auth.CookieName)
	return err == nil
}

func setCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}
