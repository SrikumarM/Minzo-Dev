// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/api"
	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/backup"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/config"
	"minzo.dev/minzo/internal/server/cronrunner"
	"minzo.dev/minzo/internal/server/dispatcher"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/gitproxy"
	"minzo.dev/minzo/internal/server/leader"
	"minzo.dev/minzo/internal/server/notify"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/retention"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/scheduler"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/watchdog"
	"minzo.dev/minzo/internal/version"
	"minzo.dev/minzo/web"
)

// housekeeping is how often expired sessions, old login counters, old webhook delivery ids and
// old processed trigger events are deleted.
const housekeeping = 10 * time.Minute

// Tests point these at a gittest host: the CA file git trusts and the client of host API calls,
// and at a test object store. Operators have no setting for any.
var (
	gitCA       string
	hostClient  = http.DefaultClient
	objectStore objects.Store // nil: the S3 bucket of the settings
	// oidcClient makes the single sign-on provider calls; nil: the guarded client (ADR 0048).
	oidcClient *http.Client
)

// serve runs the server until ctx ends. ready, when set, is called with the listening address.
func serve(ctx context.Context, getenv func(string) string, log *slog.Logger, ready func(addr string)) error {
	cfg, err := config.LoadServe(getenv)
	if err != nil {
		return err
	}
	var certs []tls.Certificate
	if cfg.TLSCert != "" {
		// Read now, so a bad file stops the server before it touches the database.
		c, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return err
		}
		certs = append(certs, c)
	}
	sealer, err := secrets.New(cfg.MasterKey)
	if err != nil {
		return err
	}
	comp, err := compiler.New()
	if err != nil {
		return err
	}
	comp.Tasks().AllowRemoteLogin = cfg.AllowRemoteLoginTasks
	// git http-backend needs an absolute project root.
	cacheDir, err := filepath.Abs(cfg.GitCacheDir)
	if err != nil {
		return err
	}
	pool, applied, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	for _, name := range applied {
		log.Info("applied migration", "file", name)
		if name == "0022_global_template_libraries.sql" {
			logTemplateRenames(ctx, pool, log)
		}
		// This server's CI_SESSION_TTL becomes the stored idle timeout once; the database value
		// wins from then on (ADR 0057).
		if name == "0036_auth_policy.sql" {
			m, err := store.SeedSessionIdle(ctx, pool, cfg.SessionTTL)
			if err != nil {
				return err
			}
			log.Info("seeded the sign-in policy's idle timeout from CI_SESSION_TTL",
				"ci_session_ttl", cfg.SessionTTL, "idleMinutes", m)
		}
	}
	roles, err := rbac.NewCache(ctx, pool)
	if err != nil {
		return err
	}
	// One Mirrors per replica, so run creation, the poller and the proxy share its fetch locks.
	mirrors := &gitprovider.Mirrors{Dir: cacheDir, CAFile: gitCA}
	proxy, err := gitproxy.New(pool, mirrors, sealer, log)
	if err != nil {
		return err
	}
	objs := objectStore
	if objs == nil {
		if objs, err = objects.NewS3(ctx, objects.S3Options{Endpoint: cfg.S3Endpoint, PublicEndpoint: cfg.S3PublicEndpoint,
			Bucket: cfg.S3Bucket, Region: cfg.S3Region}); err != nil {
			return err
		}
	}
	creator := &runs.Creator{DB: pool, Compiler: comp, Mirrors: mirrors, Sealer: sealer, PublicURL: cfg.PublicURL}
	worker := runs.NewWorker(pool, creator, log, runs.Options{})
	statuses := gitprovider.NewStatusWorker(pool, sealer, hostClient, log, gitprovider.StatusOptions{})
	sender := notify.NewSender(sealer, notify.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword, From: cfg.SMTPFrom, TLS: cfg.SMTPTLS})
	recompute := func(ctx context.Context, tx pgx.Tx, pipeline int64, sha string) error {
		return gitprovider.Recompute(ctx, tx, cfg.PublicURL, pipeline, sha)
	}
	backups := (&backup.Service{Pool: pool, DatabaseURL: cfg.DatabaseURL, MasterKey: string(cfg.MasterKey), Log: log, Dir: cfg.BackupDir,
		S3: objects.S3Options{Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, Bucket: cfg.S3Bucket}}).Init()
	// A live restore stops the loops but not the HTTP server, which answers 503 until restart
	// closes, after the restore, and the server exits for its restart policy (ADR 0047).
	serverCtx := ctx
	restart := make(chan struct{})
	var restartOnce sync.Once
	// The background loops stop, and are waited for, before the pool closes.
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, stopLoops := context.WithCancel(ctx)
	defer stopLoops()
	// connect opens a connection outside the pool, for the wake-up listener and the leader lock.
	connect := func(ctx context.Context) (*pgx.Conn, error) {
		return pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	}
	hub := dispatcher.NewHub(log)
	wg.Go(func() { hub.Run(ctx, connect) })
	wg.Go(func() {
		(&leader.Leader{Connect: connect, Log: log}).Run(ctx, func(ctx context.Context) {
			// A new term starts a new watchdog, in grace, and a new cron runner, scheduler, log
			// retention and audit sealer beside it.
			var term sync.WaitGroup
			term.Go(func() { cronrunner.New(pool, log, cronrunner.Options{}).Run(ctx) })
			term.Go(func() { retention.New(pool, log, retention.Options{Days: cfg.LogRetentionDays}).Run(ctx) })
			term.Go(func() {
				retention.NewArtifactPruner(pool, objs, log, retention.ArtifactOptions{Days: cfg.ArtifactRetentionDays,
					Keep: cfg.ArtifactKeepRuns}).Run(ctx)
			})
			term.Go(func() { retention.NewRunPruner(pool, objs, log, retention.RunOptions{}).Run(ctx) })
			term.Go(func() {
				scheduler.New(pool, log, scheduler.Options{Recompute: recompute, StatusWake: statuses.Wake, Tasks: comp.Tasks(),
					PublicURL: cfg.PublicURL, Sealer: sealer}).Run(ctx)
			})
			term.Go(func() { auditchain.NewSealer(pool, log, auditchain.Options{}).Run(ctx) })
			term.Go(func() { backups.Run(ctx) })
			watchdog.New(pool, log, watchdog.Options{Timeout: cfg.HeartbeatTimeout}).Run(ctx)
			term.Wait()
		})
	})
	wg.Go(func() { worker.Run(ctx) })
	wg.Go(func() { statuses.Run(ctx) })
	wg.Go(func() { notify.NewWorker(pool, sender, log, notify.Options{PublicURL: cfg.PublicURL}).Run(ctx) })
	wg.Go(func() {
		gitprovider.NewPoller(pool, mirrors, sealer, hostClient, log,
			gitprovider.PollerOptions{Workers: cfg.GitPollWorkers, Wake: worker.Wake}).Run(ctx)
	})
	wg.Go(func() {
		t := time.NewTicker(housekeeping)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// The stored idle timeout, not CI_SESSION_TTL: housekeeping must not delete a
				// session the policy still accepts (ADR 0057).
				idle := cfg.SessionTTL
				if st, err := store.GetAuthSettings(ctx, pool); err == nil {
					idle = st.Idle()
				}
				if err := store.DeleteExpired(ctx, pool, idle); err != nil && ctx.Err() == nil {
					log.Error("housekeeping", "err", err)
				}
			}
		}
	})

	// Held job polls end when shutdown starts, so it does not wait for them; other requests
	// finish normally.
	pollStop, endPolls := context.WithCancel(context.Background())
	defer endPolls()
	mux := http.NewServeMux()
	mux.Handle("GET /download/{name}", downloads(cfg.AgentDir))
	// Outside the API's gates: the dispatch's job token is the proxy's only credential (ADR 0002).
	mux.Handle(gitproxy.Pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if backups.Maintenance() {
			http.Error(w, "the database is being restored from a backup", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	mux.Handle("/", web.Handler())
	mux.Handle("/api/", api.New(pool, roles, api.Options{SessionTTL: cfg.SessionTTL, TrustedProxies: cfg.TrustedProxies, Log: log,
		Hub: hub, PollStop: pollStop, Sealer: sealer, OIDC: &auth.OIDC{Client: oidcClient}, Wake: worker.Wake, PublicURL: cfg.PublicURL, Mirrors: mirrors, Runs: creator,
		Objects: objs, Tasks: comp.Tasks(), AgentDir: cfg.AgentDir, AgentVersion: version.Version, Notifier: sender,
		ArtifactKeepRuns: cfg.ArtifactKeepRuns, ArtifactRetentionDays: cfg.ArtifactRetentionDays, LogRetentionDays: cfg.LogRetentionDays,
		Backups: backups, StopLoops: stopLoops, Restart: func() { restartOnce.Do(func() { close(restart) }) }}))
	// No WriteTimeout: a proxied checkout streams for as long as the pack takes.
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	srv.RegisterOnShutdown(endPolls)
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	if certs != nil {
		// The listener is wrapped here, so Go adds HTTP/2 only when asked; a browser's log streams
		// and polls would otherwise hit the six-connection limit of HTTP/1.1.
		srv.TLSConfig = &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
		ln = tls.NewListener(ln, srv.TLSConfig)
	}
	log.Info("listening", "addr", ln.Addr().String(), "tls", certs != nil)
	if ready != nil {
		ready(ln.Addr().String())
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-serverCtx.Done():
	case <-restart:
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	select {
	case <-restart:
		return errors.New("a backup restore ended; exiting so the restart policy starts the server again")
	default:
	}
	log.Info("stopped")
	return nil
}

// downloads serves the files of api.AgentFiles in dir without sign-in, so a new machine can fetch the
// agent before it has any credential (docs/agents.md).
func downloads(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		checksum := strings.HasSuffix(name, ".sha256")
		lookup := strings.TrimSuffix(name, ".sha256")
		file, ok := api.AgentFiles[lookup]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(filepath.Join(dir, file))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if checksum {
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				http.Error(w, "checksum failed", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), lookup)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		http.ServeContent(w, r, name, st.ModTime(), f)
	})
}

// logTemplateRenames warns once per template library that migration 0022 renamed when libraries
// became global: pipelines that name the old name fail to compile until their YAML names the new
// one (docs/templates.md). The migration has committed, so a failed read only loses the warnings;
// template_library_renames still holds them.
func logTemplateRenames(ctx context.Context, db store.DB, log *slog.Logger) {
	renames, err := store.TemplateRenames(ctx, db)
	if err != nil {
		log.Error("template library renames could not be read; see the table template_library_renames", "err", err)
	}
	for _, r := range renames {
		log.Warn("template library renamed: names are global now; change the pipelines of the project that name it",
			"library", r.LibraryID, "project", r.Project, "old", r.OldName, "new", r.NewName)
	}
}
