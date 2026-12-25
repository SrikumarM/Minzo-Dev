// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// FuzzInputs: no panic; no run changes a file; a check-only run never waits out the timeout. To stay off the
// network, a host the task would dial is 127.0.0.1 and an excluded host name is localhost; the connection
// table is a fake; a path is kept inside a temp folder. A second is a nanosecond, and waits longer than 50ms
// are skipped.
func FuzzInputs(f *testing.F) {
	for _, s := range [][11]string{
		{"", "1", "", "", "", "", "", "0", "", "", ""},
		{"127.0.0.1", "1", "stopped", "", "", "", "", "1000", "0", "1", "1"},
		{"::1", "8080", "drained", "10.0.0.5, localhost", "", "", "", "1000", "", "", ""},
		{"", "", "", "", "ready.txt", "", "", "0", "", "", ""},
		{"", "", "", "", "log.txt", "present", "^done$", "1000", "", "", ""},
		{"", "", "", "", "log.txt", "absent", "", "1000", "", "", ""},
		{"a b", "65536", "up", "http://x", "../x", "gone", "(a", "-1", "-1", "0", "0"},
		{"x;echo INJECTED", "80", "", "", "", "", "x", "9999999999", "9999999999", "", "9999999999"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], s[10], false)
	}
	f.Fuzz(func(t *testing.T, host, port, portState, excludes, rel, pathState, search, timeout, delay, sleep, connectTimeout string, checkOnly bool) {
		task.Out = io.Discard
		for _, v := range []string{timeout, delay, sleep, connectTimeout} {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 50_000_000 && n <= math.MaxInt32 {
				return // a wait the task allows, but too long for a fuzz run
			}
		}
		unit = time.Nanosecond
		tcpConns = func(int) ([]conn, error) { return []conn{{state: 5, remote: net.ParseIP("10.0.0.5")}}, nil }
		defer func() { unit, tcpConns = time.Second, listConns }()
		tmp := t.TempDir()
		os.WriteFile(filepath.Join(tmp, "log.txt"), []byte("start\r\ndone\r\n"), 0o644)
		path := ""
		if rel != "" {
			path = tmp + string(os.PathSeparator) + rel // not filepath.Join, which would clean away a .. segment
		}
		if h := strings.TrimSpace(host); h != "" && (net.ParseIP(h) != nil || hostName.MatchString(h)) && !isLocal(h) {
			host = "127.0.0.1"
		}
		var ex []string
		for _, h := range strings.FieldsFunc(excludes, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
			if h = strings.TrimSpace(h); net.ParseIP(h) == nil && hostName.MatchString(h) {
				h = "localhost"
			}
			ex = append(ex, h)
		}
		in := map[string]string{"host": host, "port": port, "portState": portState, "excludeHosts": strings.Join(ex, ","), "path": path,
			"pathState": pathState, "search": search, "timeout": timeout, "delay": delay, "sleep": sleep, "connectTimeout": connectTimeout}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		before := checktest.Snapshot(tmp)
		err := run(checkOnly)
		if checktest.Snapshot(tmp) != before {
			t.Fatalf("the run changed a file (err %v)", err)
		}
		if checkOnly && err != nil && strings.Contains(err.Error(), "timed out") {
			t.Fatalf("a check-only run waited: %v", err)
		}
	})
}

// isLocal reports an IP address of this machine: a loopback one, or 0.0.0.0 or ::.
func isLocal(h string) bool {
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
