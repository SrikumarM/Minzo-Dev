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
	setup(t, map[string]string{"PATH": path, "TIMEOUT": "100", "SLEEP": "1"})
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
		{"both", map[string]string{"PORT": "80", "PATH": "/x"}, "either the input port or the input path"},
		{"port out of range", map[string]string{"PORT": "70000"}, "between 1 and 65535"},
		{"port not a number", map[string]string{"PORT": "http"}, "not an integer"},
		{"search without path", map[string]string{"PORT": "80", "SEARCH": "x"}, "needs the input path"},
		{"search with absent", map[string]string{"PATH": "/x", "PATHSTATE": "absent", "SEARCH": "x"}, "needs path state present"},
		{"bad regex", map[string]string{"PATH": "/x", "SEARCH": "("}, "not a valid regular expression"},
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

// fakeNet writes a tcp and a tcp6 table under a temp folder and points procNet at it.
func fakeNet(t *testing.T, tcp, tcp6 string) {
	dir := t.TempDir()
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for name, body := range map[string]string{"tcp": tcp, "tcp6": tcp6} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(head+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := procNet
	procNet = dir
	t.Cleanup(func() { procNet = old })
}

// The tables: a listener on 127.0.0.1:8080, a connection to it from 10.0.0.5, and over IPv6 a connection to
// ::ffff:127.0.0.1:8080 from ::ffff:10.0.0.6 in CLOSE_WAIT, and one to 192.168.1.2:8080 from 10.0.0.7.
const (
	tcpTable = "   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1\n" +
		"   1: 0100007F:1F90 0500000A:D431 01 00000000:00000000 00:00000000 00000000     0        0 2 1\n" +
		"   2: 0201A8C0:1F90 0700000A:D432 01 00000000:00000000 00:00000000 00000000     0        0 3 1\n"
	tcp6Table = "   0: 0000000000000000FFFF00000100007F:1F90 0000000000000000FFFF00000600000A:D433 08 0 0 0 0 0 4 1\n"
)

func TestDrained(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		ok     bool
	}{
		{"a connection from 10.0.0.5 is active", map[string]string{}, false},
		{"excluding it drains the port", map[string]string{"EXCLUDEHOSTS": "10.0.0.5"}, true},
		{"CLOSE_WAIT counts when asked", map[string]string{"EXCLUDEHOSTS": "10.0.0.5", "ACTIVECONNECTIONSTATES": "close_wait"}, false},
		{"LISTEN counts when asked", map[string]string{"ACTIVECONNECTIONSTATES": "LISTEN", "EXCLUDEHOSTS": "10.0.0.5,10.0.0.6"}, false},
		{"only TIME_WAIT counts", map[string]string{"ACTIVECONNECTIONSTATES": "TIME_WAIT"}, true},
		{"any address sees 192.168.1.2", map[string]string{"HOST": "0.0.0.0", "EXCLUDEHOSTS": "10.0.0.5"}, false},
		{"any address, all excluded", map[string]string{"HOST": "::", "EXCLUDEHOSTS": "10.0.0.5\n10.0.0.7"}, true},
		{"another port is drained", map[string]string{"PORT": "8081"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeNet(t, tcpTable, tcp6Table)
			setup(t, merge(map[string]string{"PORT": "8080", "PORTSTATE": "drained", "TIMEOUT": "0"}, tt.inputs))
			err := run(false)
			if (err == nil) != tt.ok || err != nil && !strings.Contains(err.Error(), "no active connections") {
				t.Errorf("err %v, want ok %v", err, tt.ok)
			}
		})
	}
}

func merge(base, over map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	for k, v := range over {
		m[k] = v
	}
	return m
}

func TestDrainedNoTable(t *testing.T) {
	old := procNet
	procNet = t.TempDir()
	defer func() { procNet = old }()
	setup(t, map[string]string{"PORT": "8080", "PORTSTATE": "drained", "TIMEOUT": "0"})
	if err := run(false); err == nil {
		t.Error("drained with no TCP table to read")
	}
}

func TestHexAddr(t *testing.T) {
	for in, want := range map[string]string{"0100007F:1F90": "127.0.0.1 8080", "0000000000000000FFFF00000100007F:0050": "127.0.0.1 80",
		"00000000000000000000000001000000:0016": "::1 22"} {
		ip, port, ok := hexAddr(in)
		if got := ip.String() + " " + strconv.Itoa(port); !ok || got != want {
			t.Errorf("hexAddr(%s) = %s %v, want %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "0100007F", "XX00007F:1F90", "0100007F:XYZ", "01007F:1F90", "0100007F:10000"} {
		if _, _, ok := hexAddr(bad); ok {
			t.Errorf("hexAddr(%q) ok", bad)
		}
	}
}

func TestMsgOnTimeout(t *testing.T) {
	setup(t, map[string]string{"PORT": freePort(t), "TIMEOUT": "0", "MSG": "the web server did not come up"})
	if err := run(false); err == nil || err.Error() != "the web server did not come up" {
		t.Errorf("err %v", err)
	}
}

// connectTimeout bounds each try: a port that drops packets is not reachable here, so this checks the input is read.
func TestConnectTimeoutRead(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	setup(t, map[string]string{"PORT": strconv.Itoa(l.Addr().(*net.TCPAddr).Port), "TIMEOUT": "50", "CONNECTTIMEOUT": "2"})
	if err := run(false); err != nil {
		t.Fatal(err)
	}
}
