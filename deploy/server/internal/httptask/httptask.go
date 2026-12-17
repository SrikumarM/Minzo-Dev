// SPDX-License-Identifier: Apache-2.0

// Package httptask sends one HttpRequest@1 attempt and judges the answer (KTD9). The agent
// runner and the server's pool: server worker both call Do; each owns its retry loop, macro
// expansion and masking, and Do owns building the request, sending it and the verdict.
package httptask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/safedial"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/protocol"
)

// MaxBody is the most of a response body Do reads (R20).
const MaxBody = 1 << 20

// MaxExcerpt is the most of the response body a Result carries for the log or the step
// message (R21).
const MaxExcerpt = 4 << 10

// DefaultHeaders is the headers input of docs/tasks/HttpRequest.md when a step leaves it empty.
// A caller puts it in inputs["headers"] before it expands macros; Do itself sends no headers
// for an empty input.
const DefaultHeaders = `{
  "Content-Type": "application/json",
  "PlanUrl": "$(System.ServerUri)",
  "ProjectId": "$(System.ProjectId)",
  "HubName": "$(System.HostType)",
  "PlanId": "$(System.PlanId)",
  "JobId": "$(System.JobId)",
  "TimelineId": "$(System.TimelineId)",
  "TaskInstanceId": "$(System.TaskInstanceId)"
}`

// Connection is a generic connection as Do needs it: the base URL, its auth and its headers. A
// token is sent as a Bearer token, else a username or password as Basic auth (R19). Headers is
// protocol.ParseHeaders text; each header replaces a step header of the same name.
type Connection struct {
	URL      string
	Token    string
	Username string
	Password string
	Headers  string
}

// Result is the outcome of one attempt that got a response.
type Result struct {
	// Status is the HTTP status code, the step's statusCode output.
	Status int
	// Passed is true when Status is expected and successCriteria holds (R21).
	Passed bool
	// Message says why the attempt passed or failed, for the log or the step message.
	Message string
	body    string
}

// Excerpt is the first MaxExcerpt bytes of the body, masked with m before the cut so a secret
// that spans the cut never shows its start.
func (r Result) Excerpt(m *mask.Masker) string {
	return mask.Cut(m.Mask(r.body), MaxExcerpt)
}

// ConnectionInput is the input of in that names the step's generic connection, as connectionType
// selects it.
func ConnectionInput(in map[string]string) string {
	if strings.EqualFold(in["connectionType"], "connectedServiceNamePlatform") {
		return "platformServiceConnection"
	}
	return "serviceConnection"
}

// client follows no redirect: a 3xx answer is the answer (R20). Its dialer refuses the loopback,
// link-local, multicast and unspecified addresses, because a pool: server job's HttpRequest@1 runs
// inside the server and must not be steered at the server's own loopback or the cloud metadata
// endpoint; a connection's host, the only other thing a step may name, cannot change the dialed
// address (httptask.go refuses a urlSuffix that alters scheme, host or port).
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: safedial.Dialer(30 * time.Second).DialContext},
}

// Do sends one attempt of the step whose expanded inputs are in (names as on the task page:
// method, headers, body, url, urlSuffix, expectedStatus, successCriteria), against conn when
// the step names a connection, else nil. The timeout comes from ctx. An error means no
// response: the inputs are invalid, the request was refused before sending, or the transport
// failed. Callers count it, like a Result that did not pass, as a failed attempt.
func Do(ctx context.Context, in map[string]string, conn *Connection) (Result, error) {
	codes, err := parseStatus(in["expectedStatus"])
	if err != nil {
		return Result{}, err
	}
	criteria, err := ParseCriteria(in["successCriteria"])
	if err != nil {
		return Result{}, err
	}
	req, err := build(ctx, in, conn)
	if err != nil {
		return Result{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, withoutURL(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return Result{}, err
	}
	r := Result{Status: resp.StatusCode, body: string(body)}
	switch {
	case !expected(codes, r.Status):
		want := in["expectedStatus"]
		if want == "" {
			want = "2xx"
		}
		r.Message = fmt.Sprintf("HTTP %d, expected %s", r.Status, want)
	case criteria != nil:
		ok, err := judge(criteria, r.Status, body)
		switch {
		case err != nil:
			r.Message = fmt.Sprintf("HTTP %d, successCriteria failed: %v", r.Status, err)
		case !ok:
			r.Message = fmt.Sprintf("HTTP %d, successCriteria is false", r.Status)
		default:
			r.Passed, r.Message = true, fmt.Sprintf("HTTP %d", r.Status)
		}
	default:
		r.Passed, r.Message = true, fmt.Sprintf("HTTP %d", r.Status)
	}
	return r, nil
}

// withoutURL drops the *url.Error around err: its text repeats the URL, whose query may hold a key.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// build makes the request: the base URL from conn or url, urlSuffix joined to it, auth from
// conn, the headers and the body.
func build(ctx context.Context, in map[string]string, conn *Connection) (*http.Request, error) {
	base := in["url"]
	switch {
	case base != "" && conn != nil:
		return nil, errors.New("set either input 'url' or a connection, not both")
	case base == "" && conn == nil:
		return nil, errors.New("task 'HttpRequest' needs input 'url' or a connection")
	case conn != nil:
		base = conn.URL
	}
	b, err := absolute(base)
	if err != nil {
		return nil, err
	}
	suffix := in["urlSuffix"]
	if strings.HasSuffix(base, "/") && strings.HasPrefix(suffix, "/") {
		suffix = suffix[1:]
	}
	u, err := url.Parse(base + suffix)
	if err != nil {
		return nil, fmt.Errorf("input 'urlSuffix' makes an invalid URL: %v", withoutURL(err))
	}
	// A suffix such as '@169.254.169.254/' turns the base into user info and sends the
	// request, with the connection's credentials, to another host (R19, AE10).
	if conn != nil && (u.Scheme != b.Scheme || !strings.EqualFold(u.Hostname(), b.Hostname()) || u.Port() != b.Port()) {
		return nil, fmt.Errorf("input 'urlSuffix' changes the request from host '%s' to '%s'; it must keep the connection's scheme, host and port", b.Host, u.Host)
	}
	method := strings.ToUpper(in["method"])
	if method == "" {
		method = http.MethodPost
	}
	var body io.Reader
	if in["body"] != "" && method != http.MethodGet && method != http.MethodHead {
		body = strings.NewReader(in["body"])
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if h := in["headers"]; strings.TrimSpace(h) != "" {
		var hs map[string]string
		if err := json.Unmarshal([]byte(h), &hs); err != nil {
			return nil, errors.New("input 'headers' must be a JSON object of header names to text values")
		}
		for k, v := range hs {
			req.Header.Set(k, v)
		}
	}
	if conn != nil {
		hs, err := protocol.ParseHeaders(conn.Headers)
		if err != nil {
			return nil, fmt.Errorf("the connection's headers: %v", err)
		}
		for _, h := range hs {
			req.Header.Set(h[0], h[1])
		}
		if conn.Token != "" {
			req.Header.Set("Authorization", "Bearer "+conn.Token)
		} else if conn.Username != "" || conn.Password != "" {
			req.SetBasicAuth(conn.Username, conn.Password)
		}
	}
	return req, nil
}

// absolute parses s as an absolute http or https URL.
func absolute(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		s, _, _ = strings.Cut(s, "?") // the query may hold a key
		return nil, fmt.Errorf("base URL '%s' is not an absolute http or https URL", s)
	}
	return u, nil
}

// statusRange is an inclusive range of status codes.
type statusRange struct{ lo, hi int }

// parseStatus parses expectedStatus: codes and NNN-NNN ranges, comma-separated. Empty means
// any 2xx.
func parseStatus(s string) ([]statusRange, error) {
	if strings.TrimSpace(s) == "" {
		return []statusRange{{200, 299}}, nil
	}
	var rs []statusRange
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		l, err1 := code(lo)
		h, err2 := code(hi)
		if err1 != nil || err2 != nil || l > h {
			return nil, fmt.Errorf("input 'expectedStatus' has '%s': want a status code such as 200 or a range such as 200-299", part)
		}
		rs = append(rs, statusRange{l, h})
	}
	return rs, nil
}

func code(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 100 || n > 599 {
		return 0, errors.New("not a status code")
	}
	return n, nil
}

func expected(rs []statusRange, status int) bool {
	return slices.ContainsFunc(rs, func(r statusRange) bool { return r.lo <= status && status <= r.hi })
}

// ParseCriteria parses a successCriteria expression and checks its functions, so the compiler
// can refuse one that does not parse (R21). Status functions are not allowed. Empty text gives
// a nil node, which always passes.
func ParseCriteria(text string) (expr.Node, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	n, err := expr.Parse(text)
	if err == nil {
		err = expr.Check(n, expr.CompileTime)
	}
	if err != nil {
		return nil, fmt.Errorf("input 'successCriteria' is not a valid expression: %v", err)
	}
	return n, nil
}

// judge evaluates criteria with root as the JSON body, or the body text when it is not JSON,
// and statusCode as the status.
func judge(criteria expr.Node, status int, body []byte) (bool, error) {
	root := expr.String(string(body))
	var j any
	if json.Unmarshal(body, &j) == nil {
		root = value(j)
	}
	names := func(name string) (expr.Value, bool) {
		switch expr.Fold(name) {
		case "ROOT":
			return root, true
		case "STATUSCODE":
			return expr.Number(float64(status)), true
		}
		return expr.Value{}, false
	}
	v, err := expr.Eval(criteria, &expr.Env{Mode: expr.CompileTime, Names: names})
	return expr.Truthy(v), err
}

// value converts decoded JSON to an expression value.
func value(j any) expr.Value {
	switch j := j.(type) {
	case bool:
		return expr.Bool(j)
	case float64:
		return expr.Number(j)
	case string:
		return expr.String(j)
	case []any:
		vs := make([]expr.Value, len(j))
		for i, e := range j {
			vs[i] = value(e)
		}
		return expr.Array(vs...)
	case map[string]any:
		o := expr.NewObject()
		for _, k := range slices.Sorted(maps.Keys(j)) {
			o.Set(k, value(j[k]))
		}
		return expr.ObjectOf(o)
	}
	return expr.Null()
}
