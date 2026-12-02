// SPDX-License-Identifier: Apache-2.0

// Package config reads the minzo-server settings from the environment (docs/configuration.md).
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config holds the settings the server uses so far. Later milestones add theirs.
type Config struct {
	DatabaseURL    string
	Listen         string
	TLSCert        string
	TLSKey         string
	SessionTTL     time.Duration  // idle timeout of a UI session
	TrustedProxies []netip.Prefix // peers whose X-Forwarded-For is believed
	// HeartbeatTimeout is how long an agent may be silent before it is offline.
	HeartbeatTimeout time.Duration
	// AgentDir holds the agent binaries served under /download/.
	AgentDir string
	// GitCacheDir holds this replica's bare git mirrors.
	GitCacheDir string
	// BackupDir is the folder local backup destinations are folders in (ADR 0050).
	BackupDir string
	// StateDir holds the small files the server writes for an operator to read, so far only the
	// first-run setup token (ADR 0062).
	StateDir string
	// GitPollWorkers is how many git host polls run at once on this replica.
	GitPollWorkers int
	// LogRetentionDays is how many days log lines are kept after their dispatch finished; 0: for ever.
	LogRetentionDays int
	// S3 locates the artifact bucket; S3PublicEndpoint is the endpoint agents dial, when it differs.
	S3Endpoint, S3PublicEndpoint, S3Bucket, S3Region string
	// ArtifactRetentionDays is how many days a finished run's artifacts are kept; 0: for ever.
	ArtifactRetentionDays int
	// ArtifactKeepRuns is how many newest successful runs of each pipeline keep their artifacts.
	ArtifactKeepRuns int
	// AllowRemoteLoginTasks lets steps use the Gated tasks, which log in to another machine.
	AllowRemoteLoginTasks bool
	// MCPEnabled serves the Model Context Protocol endpoint, POST /api/mcp (ADR 0059).
	MCPEnabled bool
	// SMTP* send the email notifications (ADR 0036); SMTPHost "": email is not configured. SMTPTLS is starttls, tls or none.
	SMTPHost, SMTPUsername, SMTPPassword, SMTPFrom, SMTPTLS string
	SMTPPort                                                int
	// PublicURL and MasterKey are set by LoadServe only.
	PublicURL string
	MasterKey []byte // 32 bytes, decoded from base64
}

// LoadServe is Load plus the settings only serve needs, MZ_PUBLIC_URL, MZ_MASTER_KEY and
// MZ_S3_BUCKET, so migrate and bootstrap-admin keep working without them. Error text never includes the key.
func LoadServe(getenv func(string) string) (Config, error) {
	c, err := Load(getenv)
	errs := []error{err}
	c.PublicURL = getenv("MZ_PUBLIC_URL")
	if c.PublicURL == "" {
		errs = append(errs, errors.New("MZ_PUBLIC_URL is required"))
	} else if u, err := url.Parse(c.PublicURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, errors.New("MZ_PUBLIC_URL must be an absolute http or https URL, such as https://ci.example.internal"))
	}
	if key := getenv("MZ_MASTER_KEY"); key == "" {
		errs = append(errs, errors.New("MZ_MASTER_KEY is required"))
	} else if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 32 {
		errs = append(errs, errors.New("MZ_MASTER_KEY must be 32 random bytes in base64, such as the output of openssl rand -base64 32"))
	} else {
		c.MasterKey = b
	}
	if c.S3Bucket == "" {
		errs = append(errs, errors.New("MZ_S3_BUCKET is required"))
	}
	return c, errors.Join(errs...)
}

// Load reads the settings through getenv (os.Getenv in production) and reports every invalid
// one at once. Error text never includes the database password.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		DatabaseURL: getenv("MZ_DATABASE_URL"),
		Listen:      or(getenv("MZ_LISTEN"), ":8443"),
		TLSCert:     getenv("MZ_TLS_CERT"),
		TLSKey:      getenv("MZ_TLS_KEY"),
		AgentDir:    or(getenv("MZ_AGENT_DIR"), "/usr/share/minzo/agents"),
		GitCacheDir: or(getenv("MZ_GIT_CACHE_DIR"), "/var/lib/minzo/git"),
		BackupDir:   or(getenv("MZ_BACKUP_DIR"), "/var/lib/minzo/backups"),
		StateDir:    or(getenv("MZ_STATE_DIR"), "/var/lib/minzo"),
		S3Endpoint:  getenv("MZ_S3_ENDPOINT"),
		S3Bucket:    getenv("MZ_S3_BUCKET"),
		// The SDK refuses an empty region; S3-compatible stores accept any.
		S3Region: or(getenv("MZ_S3_REGION"), "us-east-1"),
	}
	c.S3PublicEndpoint = or(getenv("MZ_S3_PUBLIC_ENDPOINT"), c.S3Endpoint)
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("MZ_DATABASE_URL is required"))
	} else if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		errs = append(errs, errors.New("MZ_DATABASE_URL must be a postgres:// URL"))
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("set both MZ_TLS_CERT and MZ_TLS_KEY, or neither"))
	}
	ttl := or(getenv("MZ_SESSION_TTL"), "12h")
	d, err := time.ParseDuration(ttl)
	if err != nil || d <= 0 {
		errs = append(errs, fmt.Errorf("MZ_SESSION_TTL %q must be a positive duration such as 12h", ttl))
	}
	c.SessionTTL = d
	// Agents heartbeat every 10 s, so a shorter timeout would mark live agents offline.
	hb := or(getenv("MZ_HEARTBEAT_TIMEOUT"), "45s")
	if c.HeartbeatTimeout, err = time.ParseDuration(hb); err != nil || c.HeartbeatTimeout < 15*time.Second {
		errs = append(errs, fmt.Errorf("MZ_HEARTBEAT_TIMEOUT %q must be a duration of at least 15s, such as 45s", hb))
	}
	pw := or(getenv("MZ_GIT_POLL_WORKERS"), "4")
	if c.GitPollWorkers, err = strconv.Atoi(pw); err != nil || c.GitPollWorkers < 1 || c.GitPollWorkers > 64 {
		errs = append(errs, fmt.Errorf("MZ_GIT_POLL_WORKERS %q must be an integer from 1 to 64", pw))
	}
	lr := or(getenv("MZ_LOG_RETENTION_DAYS"), "30")
	if c.LogRetentionDays, err = strconv.Atoi(lr); err != nil || c.LogRetentionDays < 0 || c.LogRetentionDays > 3650 {
		errs = append(errs, fmt.Errorf("MZ_LOG_RETENTION_DAYS %q must be an integer from 0 to 3650", lr))
	}
	ar := or(getenv("MZ_ARTIFACT_RETENTION_DAYS"), "30")
	if c.ArtifactRetentionDays, err = strconv.Atoi(ar); err != nil || c.ArtifactRetentionDays < 0 || c.ArtifactRetentionDays > 3650 {
		errs = append(errs, fmt.Errorf("MZ_ARTIFACT_RETENTION_DAYS %q must be an integer from 0 to 3650", ar))
	}
	ak := or(getenv("MZ_ARTIFACT_KEEP_RUNS"), "10")
	if c.ArtifactKeepRuns, err = strconv.Atoi(ak); err != nil || c.ArtifactKeepRuns < 0 || c.ArtifactKeepRuns > 1000 {
		errs = append(errs, fmt.Errorf("MZ_ARTIFACT_KEEP_RUNS %q must be an integer from 0 to 1000", ak))
	}
	if c.AllowRemoteLoginTasks, err = strconv.ParseBool(or(getenv("MZ_ALLOW_REMOTE_LOGIN_TASKS"), "false")); err != nil {
		errs = append(errs, errors.New("MZ_ALLOW_REMOTE_LOGIN_TASKS must be true or false"))
	}
	if c.MCPEnabled, err = strconv.ParseBool(or(getenv("MZ_MCP_ENABLED"), "true")); err != nil {
		errs = append(errs, errors.New("MZ_MCP_ENABLED must be true or false"))
	}
	errs = append(errs, loadSMTP(getenv, &c)...)
	for _, e := range []struct{ name, v string }{{"MZ_S3_ENDPOINT", c.S3Endpoint}, {"MZ_S3_PUBLIC_ENDPOINT", c.S3PublicEndpoint}} {
		if u, err := url.Parse(e.v); e.v != "" && (err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https")) {
			errs = append(errs, fmt.Errorf("%s must be an absolute http or https URL, such as https://objects.example.internal", e.name))
		}
	}
	for _, s := range strings.Split(getenv("MZ_TRUSTED_PROXIES"), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := parsePrefix(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("MZ_TRUSTED_PROXIES: %q is not an address or CIDR", s))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}
	return c, errors.Join(errs...)
}

// parsePrefix accepts a CIDR or a single address, which becomes a one-address prefix.
func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), nil
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// loadSMTP reads MZ_SMTP_* into c and returns what is wrong with them. Nothing is checked while
// MZ_SMTP_HOST is empty. Error text never includes the password.
func loadSMTP(getenv func(string) string, c *Config) (errs []error) {
	c.SMTPHost, c.SMTPUsername, c.SMTPPassword, c.SMTPFrom = getenv("MZ_SMTP_HOST"), getenv("MZ_SMTP_USERNAME"), getenv("MZ_SMTP_PASSWORD"), getenv("MZ_SMTP_FROM")
	if c.SMTPHost == "" {
		return nil
	}
	port := getenv("MZ_SMTP_PORT")
	c.SMTPTLS = getenv("MZ_SMTP_TLS")
	if c.SMTPTLS == "" {
		c.SMTPTLS = "starttls"
		if port == "465" {
			c.SMTPTLS = "tls"
		}
	}
	if port == "" {
		port = "587"
		if c.SMTPTLS == "tls" {
			port = "465"
		}
	}
	var err error
	if c.SMTPPort, err = strconv.Atoi(port); err != nil || c.SMTPPort < 1 || c.SMTPPort > 65535 {
		errs = append(errs, fmt.Errorf("MZ_SMTP_PORT %q must be an integer from 1 to 65535", port))
	}
	if c.SMTPTLS != "starttls" && c.SMTPTLS != "tls" && c.SMTPTLS != "none" {
		errs = append(errs, fmt.Errorf("MZ_SMTP_TLS %q must be starttls, tls or none", c.SMTPTLS))
	}
	if a, err := mail.ParseAddress(c.SMTPFrom); err != nil || a.Address == "" {
		errs = append(errs, errors.New("MZ_SMTP_FROM must be an email address such as minzo@example.internal when MZ_SMTP_HOST is set"))
	}
	if (c.SMTPUsername == "") != (c.SMTPPassword == "") {
		errs = append(errs, errors.New("set both MZ_SMTP_USERNAME and MZ_SMTP_PASSWORD, or neither"))
	}
	return errs
}
