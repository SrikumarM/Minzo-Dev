// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func smtpEnv(kv ...string) func(string) string {
	m := map[string]string{"CI_DATABASE_URL": "postgres://u:p@db/ci"}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

func TestSMTPSettings(t *testing.T) {
	c, err := Load(smtpEnv())
	if err != nil || c.SMTPHost != "" {
		t.Fatalf("no CI_SMTP_HOST: %+v, %v", c, err)
	}
	for _, tc := range []struct {
		name string
		env  []string
		tls  string
		port int
	}{
		{"defaults", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "ci@example.internal"}, "starttls", 587},
		{"port 465 is implicit TLS", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "ci@example.internal", "CI_SMTP_PORT", "465"}, "tls", 465},
		{"tls mode takes 465", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "Minzo Dev <ci@example.internal>", "CI_SMTP_TLS", "tls"}, "tls", 465},
		{"relay", []string{"CI_SMTP_HOST", "relay", "CI_SMTP_FROM", "ci@example.internal", "CI_SMTP_PORT", "25", "CI_SMTP_TLS", "none"}, "none", 25},
		{"login", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "ci@example.internal", "CI_SMTP_USERNAME", "u", "CI_SMTP_PASSWORD", "p"}, "starttls", 587},
	} {
		c, err := Load(smtpEnv(tc.env...))
		if err != nil || c.SMTPTLS != tc.tls || c.SMTPPort != tc.port {
			t.Errorf("%s: %+v, %v", tc.name, c, err)
		}
	}
	for _, tc := range []struct {
		name, want string
		env        []string
	}{
		{"no sender", "CI_SMTP_FROM", []string{"CI_SMTP_HOST", "mail"}},
		{"bad sender", "CI_SMTP_FROM", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "nobody"}},
		{"bad port", "CI_SMTP_PORT", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "a@b.co", "CI_SMTP_PORT", "99999"}},
		{"bad mode", "CI_SMTP_TLS", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "a@b.co", "CI_SMTP_TLS", "ssl"}},
		{"half a login", "CI_SMTP_USERNAME", []string{"CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "a@b.co", "CI_SMTP_USERNAME", "u"}},
	} {
		_, err := Load(smtpEnv(tc.env...))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming %s", tc.name, err, tc.want)
		}
	}
	// The password never appears in an error.
	_, err = Load(smtpEnv("CI_SMTP_HOST", "mail", "CI_SMTP_FROM", "bad", "CI_SMTP_USERNAME", "u", "CI_SMTP_PASSWORD", "hunter2-secret"))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error %v", err)
	}
}
