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
