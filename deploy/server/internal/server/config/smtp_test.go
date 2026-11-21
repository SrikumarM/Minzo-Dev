// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func smtpEnv(kv ...string) func(string) string {
	m := map[string]string{"MZ_DATABASE_URL": "postgres://u:p@db/ci"}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

func TestSMTPSettings(t *testing.T) {
	c, err := Load(smtpEnv())
	if err != nil || c.SMTPHost != "" {
		t.Fatalf("no MZ_SMTP_HOST: %+v, %v", c, err)
	}
	for _, tc := range []struct {
		name string
		env  []string
		tls  string
		port int
	}{
		{"defaults", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "ci@example.internal"}, "starttls", 587},
		{"port 465 is implicit TLS", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "ci@example.internal", "MZ_SMTP_PORT", "465"}, "tls", 465},
		{"tls mode takes 465", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "Minzo Dev <ci@example.internal>", "MZ_SMTP_TLS", "tls"}, "tls", 465},
		{"relay", []string{"MZ_SMTP_HOST", "relay", "MZ_SMTP_FROM", "ci@example.internal", "MZ_SMTP_PORT", "25", "MZ_SMTP_TLS", "none"}, "none", 25},
		{"login", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "ci@example.internal", "MZ_SMTP_USERNAME", "u", "MZ_SMTP_PASSWORD", "p"}, "starttls", 587},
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
		{"no sender", "MZ_SMTP_FROM", []string{"MZ_SMTP_HOST", "mail"}},
		{"bad sender", "MZ_SMTP_FROM", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "nobody"}},
		{"bad port", "MZ_SMTP_PORT", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "a@b.co", "MZ_SMTP_PORT", "99999"}},
		{"bad mode", "MZ_SMTP_TLS", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "a@b.co", "MZ_SMTP_TLS", "ssl"}},
		{"half a login", "MZ_SMTP_USERNAME", []string{"MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "a@b.co", "MZ_SMTP_USERNAME", "u"}},
	} {
		_, err := Load(smtpEnv(tc.env...))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming %s", tc.name, err, tc.want)
		}
	}
	// The password never appears in an error.
	_, err = Load(smtpEnv("MZ_SMTP_HOST", "mail", "MZ_SMTP_FROM", "bad", "MZ_SMTP_USERNAME", "u", "MZ_SMTP_PASSWORD", "hunter2-secret"))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error %v", err)
	}
}
