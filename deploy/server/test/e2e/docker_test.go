// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The Engine API helper creates, kills and restarts the agent containers on the mounted Docker
// socket (ADR 0023). It touches only containers named pipelines-e2e-agent-* that carry the
// pipelines-e2e=1 label, so a mistake here cannot stop or remove anything else on the host (KTD2).
const (
	agentPrefix = "pipelines-e2e-agent-"
	e2eLabel    = "pipelines-e2e"
	e2eNetwork  = "pipelines-e2e"
)

var docker = &http.Client{Timeout: time.Minute, Transport: &http.Transport{
	DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
	}}}

// guardName refuses every container name but an e2e agent's.
func guardName(name string) error {
	if !strings.HasPrefix(name, agentPrefix) {
		return fmt.Errorf("e2e: SAFETY: refusing container %q, which is not an e2e agent", name)
	}
	return nil
}

// guardLabels refuses a container whose inspect JSON lacks the pipelines-e2e=1 label.
func guardLabels(inspect []byte) error {
	var c struct {
		Config struct{ Labels map[string]string }
	}
	if err := json.Unmarshal(inspect, &c); err != nil || c.Config.Labels[e2eLabel] != "1" {
		return fmt.Errorf("e2e: SAFETY: refusing a container without the label %s=1", e2eLabel)
	}
	return nil
}

// agentName is agent n's container name; its agent registers as e2e-agent-n.
func agentName(n int) string { return fmt.Sprintf("%s%d", agentPrefix, n) }

// agentSpec is the create body of agent n: the server image with its entrypoint replaced, which
// registers once with the registration token and then runs (KTD3). State stays in the container
// layer, so a restarted container resumes as the same agent.
func agentSpec(n int, token string) map[string]any {
	const run = `a=/usr/share/minzo/agents/minzo-client-linux-amd64
[ -f "$MZ_AGENT_CONFIG_DIR/agent.json" ] || "$a" configure --url http://server:8080 --insecure-dev --token "$E2E_TOKEN" \
  --pool linux-docker-builds --name "$E2E_NAME" --work /tmp/agent/work --environment shop/production --tags docker,orders || exit 1
exec "$a" run`
	return map[string]any{
		"Image":      image(),
		"Entrypoint": []string{"sh", "-c", run},
		"Env": []string{"MZ_AGENT_CONFIG_DIR=/tmp/agent/config", "HOME=/tmp/agent",
			"E2E_TOKEN=" + token, fmt.Sprintf("E2E_NAME=e2e-agent-%d", n)},
		"Labels":     map[string]string{e2eLabel: "1"},
		"HostConfig": map[string]any{"NetworkMode": e2eNetwork},
	}
}

// image is the server image run.sh built.
func image() string {
	if v := os.Getenv("MZ_E2E_IMAGE"); v != "" {
		return v
	}
	return "pipelines-e2e-server:local"
}

// engine sends one Engine API request and returns the body of a 2xx answer.
func engine(method, path string, body any) ([]byte, error) {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://docker"+path, in)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := docker.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the Docker Engine API on /var/run/docker.sock: %w", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s %s: %s %s", method, path, resp.Status, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// act runs op (kill or start) on container name once both guards pass. It acts on the Id the
// inspect returned, not on the name, so a container renamed in between cannot be hit instead.
func act(name, op string) error {
	if err := guardName(name); err != nil {
		return err
	}
	info, err := engine("GET", "/containers/"+name+"/json", nil)
	if err != nil {
		return fmt.Errorf("%s %s: %w", op, name, err)
	}
	if err := guardLabels(info); err != nil {
		return fmt.Errorf("%s %s: %w", op, name, err)
	}
	var c struct{ Id string }
	if err := json.Unmarshal(info, &c); err != nil || c.Id == "" || strings.ContainsAny(c.Id, "/?#") {
		return fmt.Errorf("e2e: SAFETY: refusing container %q, whose inspect has no usable Id", name)
	}
	if _, err := engine("POST", "/containers/"+c.Id+"/"+op, nil); err != nil {
		return fmt.Errorf("%s %s: %w", op, name, err)
	}
	return nil
}

// actOrFail is act for a test that cannot go on without it.
func actOrFail(t *testing.T, name, op string) {
	t.Helper()
	if err := act(name, op); err != nil {
		t.Fatal(err)
	}
}

// startAgent creates and starts agent n (1 to 3).
func startAgent(t *testing.T, n int, token string) {
	t.Helper()
	name := agentName(n)
	if err := guardName(name); err != nil {
		t.Fatal(err)
	}
	if _, err := engine("POST", "/containers/create?name="+name, agentSpec(n, token)); err != nil {
		t.Fatal(err)
	}
	actOrFail(t, name, "start")
}

// killAgent kills agent n's container with SIGKILL, as a host loss would.
func killAgent(t *testing.T, n int) { actOrFail(t, agentName(n), "kill") }

// restartAgent starts agent n's killed container again.
func restartAgent(t *testing.T, n int) { actOrFail(t, agentName(n), "start") }

// TestDockerGuard checks the name and label rules without Docker (KTD2).
func TestDockerGuard(t *testing.T) {
	for _, name := range []string{"pipelines-ui", "pipelines-testdb", "pipelines-tests3", "pm-api", "pipelines-e2e-server", ""} {
		if guardName(name) == nil {
			t.Errorf("guardName(%q) accepted it", name)
		}
	}
	if err := guardName("pipelines-e2e-agent-1"); err != nil {
		t.Errorf("guardName(pipelines-e2e-agent-1): %v", err)
	}
	for _, inspect := range []string{`{"Name":"/pipelines-e2e-agent-2","Config":{"Labels":{}}}`,
		`{"Name":"/pipelines-e2e-agent-2","Config":{"Labels":{"pipelines-e2e":"0"}}}`,
		`{"Name":"/pipelines-e2e-agent-2","Config":{}}`, `not json`} {
		if guardLabels([]byte(inspect)) == nil {
			t.Errorf("guardLabels accepted %s", inspect)
		}
	}
	if err := guardLabels([]byte(`{"Config":{"Labels":{"pipelines-e2e":"1","x":"y"}}}`)); err != nil {
		t.Errorf("guardLabels refused a labelled container: %v", err)
	}
	var spec struct {
		Labels     map[string]string
		HostConfig struct{ NetworkMode string }
	}
	b, _ := json.Marshal(agentSpec(2, "mz_x"))
	if err := json.Unmarshal(b, &spec); err != nil || spec.Labels[e2eLabel] != "1" || spec.HostConfig.NetworkMode != e2eNetwork {
		t.Errorf("agentSpec lacks the label or the network: %s", b)
	}
}

// recorder is a Docker Engine API stand-in: it records each request and answers 200 with
// inspect for a GET and {} for anything else.
type recorder struct {
	inspect string
	reqs    []string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.reqs = append(r.reqs, req.Method+" "+req.URL.Path)
	body := "{}"
	if req.Method == http.MethodGet {
		body = r.inspect
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// TestActRefusesUnguarded checks, without Docker, which requests act sends for each guard (KTD2).
func TestActRefusesUnguarded(t *testing.T) {
	saved := docker
	t.Cleanup(func() { docker = saved })
	for _, tc := range []struct {
		what, name, inspect string
		ok                  bool
		want                []string
	}{
		{"a wrong name", "pipelines-ui", `{"Id":"abc","Config":{"Labels":{"pipelines-e2e":"1"}}}`, false, nil},
		{"an unlabelled container", "pipelines-e2e-agent-1", `{"Id":"abc","Config":{"Labels":{}}}`, false,
			[]string{"GET /containers/pipelines-e2e-agent-1/json"}},
		{"a labelled agent", "pipelines-e2e-agent-1", `{"Id":"abc123","Config":{"Labels":{"pipelines-e2e":"1"}}}`, true,
			[]string{"GET /containers/pipelines-e2e-agent-1/json", "POST /containers/abc123/kill"}},
	} {
		rec := &recorder{inspect: tc.inspect}
		docker = &http.Client{Transport: rec}
		err := act(tc.name, "kill")
		if (err == nil) != tc.ok {
			t.Errorf("%s: act returned %v", tc.what, err)
		}
		if strings.Join(rec.reqs, "; ") != strings.Join(tc.want, "; ") {
			t.Errorf("%s: requests %q, want %q", tc.what, rec.reqs, tc.want)
		}
	}
}
