// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before a rule changes. The fake answers firewall-cmd --state, the --query-
// calls and ufw show added, all read-only, and records every other call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"STATE": "open", "PORT": "8080", "PROTOCOL": "tcp", "BACKEND": "auto"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	svc := negtest.With(base, "PORT", "", "SERVICE", "http")
	cases := []negtest.Case{
		{"state missing", w("STATE", ""), "state is required"},
		{"state spaces", w("STATE", "   "), "state is required"},
		{"state only a newline", w("STATE", "\n"), "state is required"},
		{"state unknown", w("STATE", "allow"), "input state"},
		{"neither port nor service", w("PORT", ""), "either"},
		{"port spaces, no service", w("PORT", "   "), "either"},
		{"port and service", w("SERVICE", "http"), "either"},
		{"port 0", w("PORT", "0"), "not a port"},
		{"port 65536", w("PORT", "65536"), "not a port"},
		{"port 80-", w("PORT", "80-"), "not a port"},
		{"port -80", w("PORT", "-80"), "not a port"},
		{"port +80", w("PORT", "+80"), "not a port"},
		{"port 100-50", w("PORT", "100-50"), "not a port"},
		{"port 0-80", w("PORT", "0-80"), "not a port"},
		{"port 80-65536", w("PORT", "80-65536"), "not a port"},
		{"port 1-2-3", w("PORT", "1-2-3"), "not a port"},
		{"port a word", w("PORT", "http"), "not a port"},
		{"port a fraction", w("PORT", "80.5"), "not a port"},
		{"port with protocol", w("PORT", "80/tcp"), "not a port"},
		{"port 25 digits", w("PORT", strings.Repeat("9", 25)), "not a port"},
		{"protocol unknown", w("PROTOCOL", "icmp"), "input protocol"},
		{"backend unknown", w("BACKEND", "iptables"), "input backend"},
		{"service with a space", negtest.With(svc, "SERVICE", "Nginx Full"), "not valid"},
		{"service with a slash", negtest.With(svc, "SERVICE", "../http"), "not valid"},
		{"zone with a slash", w("ZONE", "a/b"), "not valid"},
	}
	for _, in := range []string{"PORT"} {
		for _, p := range negtest.Injections {
			cases = append(cases, negtest.Case{in + " " + p[0], w(in, p[1]), "not a port"})
		}
	}
	cases = append(cases, negtest.Inject("SERVICE", svc, "not valid")...)
	cases = append(cases, negtest.Inject("ZONE", base, "not valid")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.MkdirAll(filepath.Join(dir, "etc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "etc", "services"), []byte(services), 0o644); err != nil {
			t.Fatal(err)
		}
		f := &fake{tools: "firewall-cmd ufw", running: true}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, sys{root: dir, has: f.has, run: f.run})
			return r.Changed, f.calls, err
		}
	})
}
