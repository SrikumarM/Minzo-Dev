// SPDX-License-Identifier: Apache-2.0

// Package config reads the ci-server settings from the environment (docs/configuration.md).
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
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
	// GitPollWorkers is how many git host polls run at once on this replica.
	GitPollWorkers int
	// LogRetentionDays is how many days log lines are kept after their dispatch finished; 0: for ever.
	LogRetentionDays int
	// PublicURL and MasterKey are set by LoadServe only.
	PublicURL string
	MasterKey []byte // 32 bytes, decoded from base64
}

// LoadServe is Load plus the settings only serve needs, CI_PUBLIC_URL and CI_MASTER_KEY, so
// migrate and bootstrap-admin keep working without them. Error text never includes the key.
func LoadServe(getenv func(string) string) (Config, error) {
	c, err := Load(getenv)
	errs := []error{err}
	c.PublicURL = getenv("CI_PUBLIC_URL")
	if c.PublicURL == "" {
		errs = append(errs, errors.New("CI_PUBLIC_URL is required"))
	} else if u, err := url.Parse(c.PublicURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, errors.New("CI_PUBLIC_URL must be an absolute http or https URL, such as https://ci.example.internal"))
	}
	if key := getenv("CI_MASTER_KEY"); key == "" {
		errs = append(errs, errors.New("CI_MASTER_KEY is required"))
	} else if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 32 {
		errs = append(errs, errors.New("CI_MASTER_KEY must be 32 random bytes in base64, such as the output of openssl rand -base64 32"))
	} else {
		c.MasterKey = b
	}
	return c, errors.Join(errs...)
}

// Load reads the settings through getenv (os.Getenv in production) and reports every invalid
// one at once. Error text never includes the database password.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		DatabaseURL: getenv("CI_DATABASE_URL"),
		Listen:      or(getenv("CI_LISTEN"), ":8443"),
		TLSCert:     getenv("CI_TLS_CERT"),
		TLSKey:      getenv("CI_TLS_KEY"),
		AgentDir:    or(getenv("CI_AGENT_DIR"), "/usr/share/ci/agents"),
		GitCacheDir: or(getenv("CI_GIT_CACHE_DIR"), "/var/lib/ci/git"),
	}
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("CI_DATABASE_URL is required"))
	} else if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		errs = append(errs, errors.New("CI_DATABASE_URL must be a postgres:// URL"))
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("set both CI_TLS_CERT and CI_TLS_KEY, or neither"))
	}
	ttl := or(getenv("CI_SESSION_TTL"), "12h")
	d, err := time.ParseDuration(ttl)
	if err != nil || d <= 0 {
		errs = append(errs, fmt.Errorf("CI_SESSION_TTL %q must be a positive duration such as 12h", ttl))
	}
	c.SessionTTL = d
	// Agents heartbeat every 10 s, so a shorter timeout would mark live agents offline.
	hb := or(getenv("CI_HEARTBEAT_TIMEOUT"), "45s")
	if c.HeartbeatTimeout, err = time.ParseDuration(hb); err != nil || c.HeartbeatTimeout < 15*time.Second {
		errs = append(errs, fmt.Errorf("CI_HEARTBEAT_TIMEOUT %q must be a duration of at least 15s, such as 45s", hb))
	}
	pw := or(getenv("CI_GIT_POLL_WORKERS"), "4")
	if c.GitPollWorkers, err = strconv.Atoi(pw); err != nil || c.GitPollWorkers < 1 || c.GitPollWorkers > 64 {
		errs = append(errs, fmt.Errorf("CI_GIT_POLL_WORKERS %q must be an integer from 1 to 64", pw))
	}
	lr := or(getenv("CI_LOG_RETENTION_DAYS"), "30")
	if c.LogRetentionDays, err = strconv.Atoi(lr); err != nil || c.LogRetentionDays < 0 || c.LogRetentionDays > 3650 {
		errs = append(errs, fmt.Errorf("CI_LOG_RETENTION_DAYS %q must be an integer from 0 to 3650", lr))
	}
	for _, s := range strings.Split(getenv("CI_TRUSTED_PROXIES"), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := parsePrefix(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("CI_TRUSTED_PROXIES: %q is not an address or CIDR", s))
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
