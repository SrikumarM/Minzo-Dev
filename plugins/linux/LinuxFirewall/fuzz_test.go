// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: no panic, and a check-only run makes no changing call. tools picks the firewalls on the fake's
// PATH (firewalld running or not, ufw), which holds the rules port 8080/tcp and service http.
func FuzzInputs(f *testing.F) {
	for _, s := range [][6]string{
		{"open", "8080", "tcp", "", "", "auto"},
		{"closed", "8000-8010", "udp", "", "public", "firewalld"},
		{"open", "", "", "http", "", "ufw"},
		{"closed", "", "", "ssh", "", ""},
		{"open", "514", "udp", "", "", "ufw"},
		{"allow", "0-80", "icmp", "Nginx Full", "a/b", "iptables"},
		{"open", "x;echo INJECTED", "", "$(echo INJECTED)", "-x", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], uint8(0), false)
	}
	f.Fuzz(func(t *testing.T, state, port, protocol, service, zone, backend string, tools uint8, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"STATE": state, "PORT": port, "PROTOCOL": protocol, "SERVICE": service, "ZONE": zone, "BACKEND": backend}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "etc"), 0o755)
		os.WriteFile(filepath.Join(dir, "etc", "services"), []byte(services), 0o644)
		fk := &fake{tools: []string{"firewall-cmd ufw", "firewall-cmd", "ufw", ""}[tools%4], running: tools&4 == 0,
			rules: map[string]bool{"permanent|port=8080/tcp": true, "runtime|service=http": true}, added: "ufw allow 8080/tcp\n"}
		before := negtest.Snapshot(t, dir)
		run(&task.Run{CheckOnly: checkOnly}, sys{root: dir, has: fk.has, run: fk.run})
		if checkOnly && (len(fk.calls) > 0 || negtest.Snapshot(t, dir) != before) {
			t.Fatalf("a check-only run made the calls %q or changed a file", fk.calls)
		}
	})
}
