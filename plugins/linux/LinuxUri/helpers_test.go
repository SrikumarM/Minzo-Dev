// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// seen is one request a test server got.
type seen struct {
	method, path string
	header       http.Header
	body         string
}

// server is a test server that records its requests; handle answers them.
type server struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []seen
}

func newServer(t *testing.T, handle http.HandlerFunc) *server {
	s := &server{}
	s.Server = httptest.NewServer(s.wrap(handle))
	t.Cleanup(s.Close)
	return s
}

func (s *server) wrap(handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, seen{r.Method, r.URL.Path, r.Header.Clone(), string(b)})
		s.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(b))
		handle(w, r)
	}
}

func (s *server) hits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func (s *server) last() seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[len(s.reqs)-1]
}

// inputs sets the task inputs and a clean environment, and returns the step's log.
func inputs(t *testing.T, in map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	task.Out = &buf
	t.Cleanup(func() { task.Out = os.Stdout })
	t.Setenv("MZ_TEMP", t.TempDir())
	t.Setenv("NETRC", filepath.Join(t.TempDir(), "none"))
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(k, "")
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "INPUT_") {
			t.Setenv(k, "") // an empty input is an unset one
		}
	}
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	return &buf
}

// runTask runs the task once and returns whether it changed something, its outputs and its error.
func runTask(t *testing.T, checkOnly bool) (bool, map[string]string, error) {
	t.Helper()
	buf := task.Out.(*bytes.Buffer)
	buf.Reset()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return r.Changed, outputs(buf.String()), err
}

var unescape = strings.NewReplacer("%25", "%", "%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]")

// outputs reads the output variables the log sets.
func outputs(log string) map[string]string {
	out := map[string]string{}
	const p = "##mz[task.setvariable variable="
	for _, line := range strings.Split(log, "\n") {
		if rest, ok := strings.CutPrefix(line, p); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			out[unescape.Replace(name)] = unescape.Replace(value)
		}
	}
	return out
}
