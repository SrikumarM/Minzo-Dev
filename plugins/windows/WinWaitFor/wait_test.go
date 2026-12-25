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
)

func setup(t *testing.T, inputs map[string]string) {
	task.Out = io.Discard
	unit = 10 * time.Millisecond
	for k, v := range inputs {
		t.Setenv("INPUT_"+k, v)
	}
}

// freePort returns a local port that nothing listens on.
func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func TestPortOpen(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	setup(t, map[string]string{"PORT": strconv.Itoa(l.Addr().(*net.TCPAddr).Port), "TIMEOUT": "50"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
}

func TestPortStopped(t *testing.T) {
	setup(t, map[string]string{"PORT": freePort(t), "PORTSTATE": "stopped", "TIMEOUT": "50"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
}

func TestPortTimesOut(t *testing.T) {
	setup(t, map[string]string{"PORT": freePort(t), "TIMEOUT": "20"})
	if err := run(false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err %v", err)
	}
}

func TestFileAppears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	// The server sends every input's default, so host, portState and pathState always arrive set.
	setup(t, map[string]string{"PATH": path, "TIMEOUT": "100", "SLEEP": "1", "HOST": "127.0.0.1", "PORTSTATE": "started", "PATHSTATE": "present"})
	go func() { time.Sleep(50 * time.Millisecond); os.WriteFile(path, nil, 0o644) }()
	if err := run(false); err != nil {
		t.Fatal(err)
	}
}

func TestFileAbsent(t *testing.T) {
	setup(t, map[string]string{"PATH": filepath.Join(t.TempDir(), "gone"), "PATHSTATE": "absent", "TIMEOUT": "0"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
}

func TestSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte("starting\nlistening on :8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setup(t, map[string]string{"PATH": path, "SEARCH": `listening on :\d+`, "TIMEOUT": "10"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INPUT_SEARCH", "ready")
	if err := run(false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err %v", err)
	}
}

// ^ and $ match at each line, with LF or CRLF endings (the first run on agents timed out here).
func TestSearchLineAnchors(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		path := filepath.Join(t.TempDir(), "conf")
		if err := os.WriteFile(path, []byte("port=8080"+nl+"a=2"+nl), 0o644); err != nil {
			t.Fatal(err)
		}
		setup(t, map[string]string{"PATH": path, "SEARCH": "^a=2$", "TIMEOUT": "1"})
		if err := run(false); err != nil {
			t.Errorf("%q endings: %v", nl, err)
		}
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"neither", map[string]string{}, "either the input port or the input path"},
		{"both", map[string]string{"PORT": "80", "PATH": `C:\x`}, "either the input port or the input path"},
		{"port out of range", map[string]string{"PORT": "70000"}, "between 1 and 65535"},
		{"port not a number", map[string]string{"PORT": "http"}, "not an integer"},
		{"search without path", map[string]string{"PORT": "80", "SEARCH": "x"}, "needs the input path"},
		{"search with absent", map[string]string{"PATH": `C:\x`, "PATHSTATE": "absent", "SEARCH": "x"}, "needs path state present"},
		{"bad regex", map[string]string{"PATH": `C:\x`, "SEARCH": "("}, "not a valid regular expression"},
		{"bad state", map[string]string{"PORT": "80", "PORTSTATE": "up"}, "not one of"},
		{"negative timeout", map[string]string{"PORT": "80", "TIMEOUT": "-1"}, "0 or more"},
		{"zero sleep", map[string]string{"PORT": "80", "SLEEP": "0"}, "1 or more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t, tt.inputs)
			if err := run(false); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
		})
	}
}

// checkOnly checks once and returns at once, whether or not the wait would hold.
func TestCheckOnlyDoesNotWait(t *testing.T) {
	setup(t, map[string]string{"PORT": freePort(t), "TIMEOUT": "300", "DELAY": "300"})
	var b strings.Builder
	task.Out = &b
	start := time.Now()
	if err := run(true); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second || !strings.Contains(b.String(), "does not hold now") {
		t.Errorf("took %s, logged %q", time.Since(start), b.String())
	}
}

func TestDrained(t *testing.T) {
	monitor := net.ParseIP("10.0.0.5")
	var tables [][]conn
	tcpConns = func(port int) ([]conn, error) {
		if port != 8080 {
			t.Errorf("port %d", port)
		}
		c := tables[0]
		if len(tables) > 1 {
			tables = tables[1:]
		}
		return c, nil
	}
	defer func() { tcpConns = listConns }()
	busy := []conn{{5, net.ParseIP("10.0.0.9")}, {5, monitor}, {2, nil}}
	idle := []conn{{5, monitor}, {2, nil}, {11, net.ParseIP("10.0.0.9")}}

	tables = [][]conn{busy, busy, idle}
	setup(t, map[string]string{"PORT": "8080", "PORTSTATE": "drained", "EXCLUDEHOSTS": "10.0.0.5", "TIMEOUT": "100"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	tables = [][]conn{busy}
	setup(t, map[string]string{"PORT": "8080", "PORTSTATE": "drained", "EXCLUDEHOSTS": "10.0.0.5", "TIMEOUT": "5"})
	if err := run(false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("busy port: %v", err)
	}
	// Without the exclusion the monitor's connection counts.
	tables = [][]conn{idle}
	setup(t, map[string]string{"PORT": "8080", "PORTSTATE": "drained", "EXCLUDEHOSTS": "", "TIMEOUT": "5"})
	if err := run(false); err == nil {
		t.Error("the monitor connection did not count")
	}
	tables = [][]conn{busy}
	if err := run(true); err != nil {
		t.Errorf("checkOnly: %v", err)
	}
}

func TestActive(t *testing.T) {
	v4 := net.ParseIP("10.0.0.5")
	conns := []conn{{1, v4}, {2, nil}, {3, net.ParseIP("::1")}, {5, net.IP{10, 0, 0, 5}}, {8, net.IP{10, 0, 0, 6}}, {11, v4}, {12, v4}}
	if n := active(conns, nil); n != 3 {
		t.Errorf("active = %d, want 3", n)
	}
	if n := active(conns, []net.IP{v4}); n != 2 {
		t.Errorf("active without 10.0.0.5 = %d, want 2", n)
	}
}

func TestParseTable(t *testing.T) {
	row4 := func(state uint32, lport int, remote [4]byte) []byte {
		b := make([]byte, 20)
		b[0] = byte(state)
		b[8], b[9] = byte(lport>>8), byte(lport)
		copy(b[12:], remote[:])
		return b
	}
	buf := []byte{2, 0, 0, 0}
	buf = append(buf, row4(5, 8080, [4]byte{10, 0, 0, 9})...)
	buf = append(buf, row4(2, 443, [4]byte{})...)
	got, err := parseTable(buf, false, 8080)
	if err != nil || len(got) != 1 || got[0].state != 5 || !got[0].remote.Equal(net.ParseIP("10.0.0.9")) {
		t.Errorf("v4: %v %v", got, err)
	}
	row6 := make([]byte, 52)
	row6[0] = 5
	row6[24], row6[25] = 0x1f, 0x90 // 8080
	copy(row6[28:], net.ParseIP("fe80::1"))
	got, err = parseTable(append([]byte{1, 0, 0, 0}, row6...), true, 8080)
	if err != nil || len(got) != 1 || !got[0].remote.Equal(net.ParseIP("fe80::1")) {
		t.Errorf("v6: %v %v", got, err)
	}
	if _, err := parseTable([]byte{9, 0, 0, 0, 1, 2}, false, 1); err == nil {
		t.Error("a short table gave no error")
	}
	if got, err := parseTable(nil, false, 1); err != nil || got != nil {
		t.Errorf("an empty table: %v %v", got, err)
	}
}

func TestConnectTimeout(t *testing.T) {
	setup(t, map[string]string{"PORT": freePort(t), "TIMEOUT": "20", "CONNECTTIMEOUT": "3"})
	if err := run(false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err %v", err)
	}
}
