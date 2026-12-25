// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: no panic; no run changes a file; a check-only run never waits out the timeout. To stay off the
// network, a host the task would dial or look up is 127.0.0.1 and an excluded host name is localhost; the TCP
// tables are files in a temp folder, with table added to them; a path is kept inside a temp folder. A second
// is a nanosecond, and waits longer than 50ms are skipped.
func FuzzInputs(f *testing.F) {
	for _, s := range [][13]string{
		{"", "1", "", "", "", "", "0", "", "", "", "", "", ""},
		{"127.0.0.1", "8080", "drained", "", "", "", "1000", "", "", "", "10.0.0.5, localhost", "established,TIME_WAIT", "not drained"},
		{"0.0.0.0", "8080", "drained", "", "", "", "1000", "", "", "", "", "", ""},
		{"::1", "1", "stopped", "", "", "", "1000", "0", "1", "1", "", "", ""},
		{"", "", "", "ready", "", "", "0", "", "", "", "", "", ""},
		{"", "", "", "log", "present", "^done$", "1000", "", "", "", "", "", ""},
		{"", "", "", "log", "absent", "", "1000", "", "", "", "", "", "gone"},
		{"a b", "65536", "up", "../x", "gone", "(a", "-1", "-1", "0", "0", "http://x", "OPEN", ""},
		{"x;echo INJECTED", "80", "", "", "", "x", "99999999999999999999", "", "", "", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], s[10], s[11], s[12], "   9: 0100007F:1F90 0600000A:D431 01 0 0 0\n", false)
	}
	f.Fuzz(func(t *testing.T, host, port, portState, rel, pathState, search, timeout, delay, sleep, connectTimeout, excludes, states, msg, table string, checkOnly bool) {
		task.Out = io.Discard
		for _, v := range []string{timeout, delay, sleep, connectTimeout} {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 50_000_000 {
				return // a wait the task allows, but too long for a fuzz run
			}
		}
		unit = time.Nanosecond
		defer func() { unit = time.Second }()
		fakeNet(t, tcpTable+table, tcp6Table+table)
		tmp := t.TempDir()
		os.WriteFile(filepath.Join(tmp, "log"), []byte("start\r\ndone\r\n"), 0o644)
		path := ""
		if rel != "" {
			path = tmp + "/" + rel // not filepath.Join, which would clean away a .. segment
		}
		if h := strings.TrimSpace(host); h != "" && (net.ParseIP(h) != nil || validHost.MatchString(h)) && !isLocal(h) {
			host = "127.0.0.1"
		}
		var ex []string
		for _, h := range strings.FieldsFunc(excludes, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
			if h = strings.TrimSpace(h); net.ParseIP(h) == nil && validHost.MatchString(h) {
				h = "localhost"
			}
			ex = append(ex, h)
		}
		in := map[string]string{"HOST": host, "PORT": port, "PORTSTATE": portState, "PATH": path, "PATHSTATE": pathState, "SEARCH": search,
			"TIMEOUT": timeout, "DELAY": delay, "SLEEP": sleep, "CONNECTTIMEOUT": connectTimeout, "EXCLUDEHOSTS": strings.Join(ex, ","),
			"ACTIVECONNECTIONSTATES": states, "MSG": msg}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		before := negtest.Snapshot(t, tmp)
		err := run(checkOnly)
		if negtest.Snapshot(t, tmp) != before {
			t.Fatalf("the run changed a file (err %v)", err)
		}
		if checkOnly && err != nil && (strings.Contains(err.Error(), "timed out") || msg != "" && err.Error() == strings.TrimSpace(msg)) {
			t.Fatalf("a check-only run waited: %v", err)
		}
	})
}

// isLocal reports an IP address of this machine: a loopback one, or 0.0.0.0 or ::.
func isLocal(h string) bool {
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
