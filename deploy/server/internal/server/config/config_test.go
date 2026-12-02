// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const (
	dbURL = "postgres://ci:s3cret-pw@db:5432/ci?sslmode=disable"
	// masterKey is the bytes 0 to 31 in base64.
	masterKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"MZ_DATABASE_URL": dbURL}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8443" || c.SessionTTL != 12*time.Hour || c.TLSCert != "" || len(c.TrustedProxies) != 0 ||
		c.HeartbeatTimeout != 45*time.Second || c.AgentDir != "/usr/share/minzo/agents" ||
		c.GitCacheDir != "/var/lib/minzo/git" || c.StateDir != "/var/lib/minzo" || c.GitPollWorkers != 4 || c.LogRetentionDays != 30 ||
		c.S3Region != "us-east-1" || c.ArtifactRetentionDays != 30 || c.ArtifactKeepRuns != 10 || c.S3PublicEndpoint != "" {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestLoadServe(t *testing.T) {
	c, err := LoadServe(env(map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_PUBLIC_URL": "https://ci.example.internal",
		"MZ_MASTER_KEY": masterKey, "MZ_GIT_CACHE_DIR": "/data/git", "MZ_BACKUP_DIR": "/data/backups", "MZ_GIT_POLL_WORKERS": "64", "MZ_LOG_RETENTION_DAYS": "0",
		"MZ_S3_BUCKET": "minzo-artifacts", "MZ_S3_ENDPOINT": "http://objects:8333", "MZ_ARTIFACT_KEEP_RUNS": "0", "MZ_ARTIFACT_RETENTION_DAYS": "3650"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicURL != "https://ci.example.internal" || len(c.MasterKey) != 32 || c.MasterKey[0] != 0 || c.MasterKey[31] != 31 ||
		c.GitCacheDir != "/data/git" || c.BackupDir != "/data/backups" || c.GitPollWorkers != 64 || c.LogRetentionDays != 0 ||
		c.S3Bucket != "minzo-artifacts" || c.S3PublicEndpoint != "http://objects:8333" || c.ArtifactKeepRuns != 0 || c.ArtifactRetentionDays != 3650 {
		t.Fatalf("config: %+v", c)
	}
}

// TestServeErrors covers the settings only serve needs. No error text may contain the key.
func TestServeErrors(t *testing.T) {
	short := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xa5}, 31))
	for _, tc := range []struct {
		url, key, want string
	}{
		{"", masterKey, "MZ_PUBLIC_URL is required"},
		{"ci.example.internal", masterKey, "MZ_PUBLIC_URL must be an absolute http or https URL"},
		{"/ci", masterKey, "MZ_PUBLIC_URL must be an absolute http or https URL"},
		{"ftp://ci.example.internal", masterKey, "MZ_PUBLIC_URL must be an absolute http or https URL"},
		{"https://ci.example.internal", "", "MZ_MASTER_KEY is required"},
		{"https://ci.example.internal", "s3cret!key#not-base64", "MZ_MASTER_KEY must be 32 random bytes in base64"},
		{"https://ci.example.internal", short, "MZ_MASTER_KEY must be 32 random bytes in base64"},
		{"https://ci.example.internal", masterKey, "MZ_S3_BUCKET is required"},
	} {
		bucket := "minzo-artifacts"
		if tc.want == "MZ_S3_BUCKET is required" {
			bucket = ""
		}
		_, err := LoadServe(env(map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_PUBLIC_URL": tc.url, "MZ_MASTER_KEY": tc.key, "MZ_S3_BUCKET": bucket}))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q %q: got %v, want %q", tc.url, tc.key, err, tc.want)
		}
		if err != nil && tc.key != "" && strings.Contains(err.Error(), tc.key) {
			t.Errorf("%q: error leaks the master key: %v", tc.key, err)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	c, err := Load(env(map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.7 ,::1"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.7/32"), netip.MustParsePrefix("::1/128")}
	if len(c.TrustedProxies) != len(want) {
		t.Fatalf("got %v", c.TrustedProxies)
	}
	for i := range want {
		if c.TrustedProxies[i] != want[i] {
			t.Errorf("proxy %d = %v, want %v", i, c.TrustedProxies[i], want[i])
		}
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{}, "MZ_DATABASE_URL is required"},
		{map[string]string{"MZ_DATABASE_URL": "mysql://x"}, "must be a postgres:// URL"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_TLS_CERT": "/c.pem"}, "set both MZ_TLS_CERT and MZ_TLS_KEY"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_TLS_KEY": "/k.pem"}, "set both MZ_TLS_CERT and MZ_TLS_KEY"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_SESSION_TTL": "0"}, "MZ_SESSION_TTL \"0\" must be a positive duration"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_SESSION_TTL": "abc"}, "MZ_SESSION_TTL \"abc\""},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_TRUSTED_PROXIES": "10.0.0.0/33"}, "\"10.0.0.0/33\" is not an address or CIDR"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_HEARTBEAT_TIMEOUT": "abc"}, "MZ_HEARTBEAT_TIMEOUT \"abc\" must be a duration of at least 15s"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_HEARTBEAT_TIMEOUT": "0s"}, "MZ_HEARTBEAT_TIMEOUT \"0s\" must be a duration of at least 15s"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_HEARTBEAT_TIMEOUT": "10s"}, "MZ_HEARTBEAT_TIMEOUT \"10s\""},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_GIT_POLL_WORKERS": "0"}, "MZ_GIT_POLL_WORKERS \"0\" must be an integer from 1 to 64"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_GIT_POLL_WORKERS": "65"}, "MZ_GIT_POLL_WORKERS \"65\" must be an integer from 1 to 64"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_GIT_POLL_WORKERS": "x"}, "MZ_GIT_POLL_WORKERS \"x\" must be an integer from 1 to 64"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_LOG_RETENTION_DAYS": "-1"}, "MZ_LOG_RETENTION_DAYS \"-1\" must be an integer from 0 to 3650"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_LOG_RETENTION_DAYS": "abc"}, "MZ_LOG_RETENTION_DAYS \"abc\" must be an integer from 0 to 3650"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_LOG_RETENTION_DAYS": "3651"}, "MZ_LOG_RETENTION_DAYS \"3651\" must be an integer from 0 to 3650"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_ARTIFACT_RETENTION_DAYS": "4000"}, "MZ_ARTIFACT_RETENTION_DAYS \"4000\" must be an integer from 0 to 3650"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_ARTIFACT_KEEP_RUNS": "-1"}, "MZ_ARTIFACT_KEEP_RUNS \"-1\" must be an integer from 0 to 1000"},
		{map[string]string{"MZ_DATABASE_URL": dbURL, "MZ_S3_PUBLIC_ENDPOINT": "objects:8333"}, "MZ_S3_PUBLIC_ENDPOINT must be an absolute http or https URL"},
	} {
		_, err := Load(env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.env, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret-pw") {
			t.Errorf("%v: error leaks the database password: %v", tc.env, err)
		}
	}
}
