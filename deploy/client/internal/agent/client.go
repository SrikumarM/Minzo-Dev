// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// Client calls the agent API of one server.
type Client struct {
	server      string
	base        string
	secret      string
	http        *http.Client
	mu          sync.Mutex
	agentID     int64
	key         ed25519.PrivateKey
	sealKey     *ecdh.PrivateKey // asks for secure files sealed to it; nil asks for none
	accessUntil time.Time
}

// UseKey enables signed assertions and short-lived access tokens.
func (c *Client) UseKey(agentID int64, key ed25519.PrivateKey) { c.agentID, c.key = agentID, key }

// UseSealKey makes SecureFile ask for the content sealed to key, and open it.
func (c *Client) UseSealKey(key *ecdh.PrivateKey) { c.sealKey = key }

func (c *Client) ensureAccess(ctx context.Context) error {
	if len(c.key) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.secret != "" && time.Until(c.accessUntil) > 5*time.Minute {
		return nil
	}
	// every other call waits for this one
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	now := time.Now()
	claims := protocol.AgentTokenClaims{AgentID: c.agentID, IAT: now.Unix(), Exp: now.Add(5 * time.Minute).Unix()}
	b, _ := json.Marshal(claims)
	reqBody := protocol.AgentTokenRequest{AgentTokenClaims: claims, Signature: base64.RawStdEncoding.EncodeToString(ed25519.Sign(c.key, b))}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(reqBody); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/token", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agent token request answered %s", resp.Status)
	}
	var out protocol.AgentTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	c.secret, c.accessUntil = out.Token, time.Unix(out.ExpiresAt, 0)
	return nil
}

func (c *Client) bearer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.secret
}

// NewClient returns a client of the server at base that authenticates with secret ("" before
// registration).
func NewClient(base, secret string) *Client {
	server := strings.TrimSuffix(base, "/")
	return &Client{server: server, base: server + protocol.BasePath, secret: secret, http: &http.Client{}}
}

// DownloadUpdate downloads a same-server update path. Arbitrary and cross-origin URLs are
// refused so a compromised update row cannot turn the agent into a general downloader: the path
// must be a plain /download/minzo-client-* file name, and a redirect is an error.
func (c *Client) DownloadUpdate(ctx context.Context, path string, w io.Writer) error {
	name, ok := strings.CutPrefix(path, "/download/")
	if !ok || !strings.HasPrefix(name, "minzo-client-") || strings.ContainsAny(name, "/\\?#%:@") || strings.Contains(name, "..") {
		return fmt.Errorf("update URL %q is not an agent download on this server", path)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.server+path, nil)
	if err != nil {
		return err
	}
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download answered %s", resp.Status)
	}
	_, err = io.Copy(w, io.LimitReader(resp.Body, 256<<20))
	return err
}

// APIError is an error answer of the server.
type APIError struct {
	Status  int
	Code    string
	Message string
	// Committer is the dispatch that published the artifact a put presign answered 409 for, and
	// CommitterSHA256 the sha256 of what it published.
	Committer       int64
	CommitterSHA256 string
}

// StatusCode returns the HTTP status, so packages that cannot import this one can classify the
// answer.
func (e *APIError) StatusCode() int { return e.Status }

// CommittedBy returns the dispatch that holds the artifact name of a 409 put presign, 0 for
// any other answer, so the executor can tell its own earlier commit (R5).
func (e *APIError) CommittedBy() int64 { return e.Committer }

// CommittedSHA256 returns the sha256 of the artifact a 409 put presign names, "" for any other
// answer.
func (e *APIError) CommittedSHA256() string { return e.CommitterSHA256 }

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("server answered %d", e.Status)
	}
	return fmt.Sprintf("server answered %d %s: %s", e.Status, e.Code, e.Message)
}

// Refused reports whether err is the server refusing this agent's secret.
func Refused(err error) bool { return hasCode(err, http.StatusUnauthorized, protocol.CodeUnauthorized) }

// JobTokenInvalid reports whether err is the server refusing a job token.
func JobTokenInvalid(err error) bool {
	return hasCode(err, http.StatusUnauthorized, protocol.CodeJobTokenInvalid)
}

// Retryable reports whether a request may succeed when sent again: a network error or a 5xx.
func Retryable(err error) bool {
	var e *APIError
	return !errors.As(err, &e) || e.Status >= 500
}

func hasCode(err error, status int, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == status && e.Code == code
}

// requestTimeout bounds each call except polls, which get their wait plus pollSlack.
const (
	requestTimeout = 30 * time.Second
	pollSlack      = 10 * time.Second
)

// tokenTimeout bounds the token request; a variable for the tests.
var tokenTimeout = requestTimeout

// do sends body (nil for none) and decodes a JSON answer into out (nil to ignore it), or copies
// the answer to out when it is an io.Writer. It returns the status, which is 204 when there was no
// content.
func (c *Client) do(ctx context.Context, method, path string, timeout time.Duration, headers map[string]string, body, out any) (int, error) {
	if path != "/register" && path != "/token" {
		if err := c.ensureAccess(ctx); err != nil {
			return 0, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		// HTML escaping off: a log line of <tag> text stays one byte a character, so the body
		// size the executor measured holds.
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(body); err != nil {
			return 0, err
		}
		rd = &b
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if secret := c.bearer(); secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var eb protocol.PresignConflict
		json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&eb) //nolint:errcheck // a body without detail still fails
		return resp.StatusCode, &APIError{Status: resp.StatusCode, Code: eb.Error.Code, Message: eb.Error.Message, Committer: eb.CommittedBy,
			CommitterSHA256: eb.CommittedSHA256}
	}
	if w, ok := out.(io.Writer); ok {
		// A download, a task bundle, capped at the largest one.
		n, err := io.Copy(w, io.LimitReader(resp.Body, protocol.MaxTaskBundle+1))
		if err == nil && n > protocol.MaxTaskBundle {
			err = fmt.Errorf("%s %s: the answer is over %d bytes", method, path, protocol.MaxTaskBundle)
		}
		return resp.StatusCode, err
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// Register registers this machine with a registration token.
func (c *Client) Register(ctx context.Context, r protocol.RegisterRequest) (protocol.RegisterResponse, error) {
	var out protocol.RegisterResponse
	_, err := c.do(ctx, "POST", "/register", requestTimeout, nil, r, &out)
	return out, err
}

// UpgradeKey replaces a legacy long-lived bearer secret with an Ed25519 public key.
func (c *Client) UpgradeKey(ctx context.Context, public ed25519.PublicKey) error {
	_, err := c.do(ctx, "POST", "/key", requestTimeout, nil,
		protocol.AgentKeyRequest{PublicKey: base64.RawStdEncoding.EncodeToString(public)}, nil)
	return err
}

// Heartbeat reports the agent's status.
func (c *Client) Heartbeat(ctx context.Context, r protocol.HeartbeatRequest) (protocol.HeartbeatResponse, error) {
	var out protocol.HeartbeatResponse
	_, err := c.do(ctx, "POST", "/heartbeat", requestTimeout, nil, r, &out)
	return out, err
}

// Next waits up to wait for a job and returns its message, or nil when none came.
func (c *Client) Next(ctx context.Context, wait time.Duration) (json.RawMessage, error) {
	var out json.RawMessage
	status, err := c.do(ctx, "GET", "/jobs/next?wait="+strconv.Itoa(int(wait/time.Second)), wait+pollSlack, nil, nil, &out)
	if err != nil || status == http.StatusNoContent {
		return nil, err
	}
	return out, nil
}

// Complete finishes dispatch id with its job token.
func (c *Client) Complete(ctx context.Context, id int64, jobToken string, r protocol.CompleteRequest) error {
	return c.jobPost(ctx, id, "complete", jobToken, r)
}

// Timeline sends step records of dispatch id.
func (c *Client) Timeline(ctx context.Context, id int64, jobToken string, recs []protocol.TimelineRecord) error {
	return c.jobPost(ctx, id, "timeline", jobToken, recs)
}

// Logs sends a batch of one step's log lines of dispatch id.
func (c *Client) Logs(ctx context.Context, id int64, jobToken string, b protocol.LogBatch) error {
	return c.jobPost(ctx, id, "logs", jobToken, b)
}

// Variables sends secret variables of dispatch id.
func (c *Client) Variables(ctx context.Context, id int64, jobToken string, vars []protocol.Variable) error {
	return c.jobPost(ctx, id, "variables", jobToken, vars)
}

// TestResults sends one test run or coverage summary of dispatch id.
func (c *Client) TestResults(ctx context.Context, id int64, jobToken string, r protocol.TestReport) error {
	return c.jobPost(ctx, id, "tests", jobToken, r)
}

func (c *Client) jobPost(ctx context.Context, id int64, route, jobToken string, body any) error {
	_, err := c.do(ctx, "POST", "/dispatches/"+strconv.FormatInt(id, 10)+"/"+route, requestTimeout,
		map[string]string{protocol.JobTokenHeader: jobToken}, body, nil)
	return err
}

// bundleTimeout bounds a task bundle download, which may be 100 MiB.
const bundleTimeout = 10 * time.Minute

// TaskBundle writes the bundle zip of version of plugin task id to w (ADR 0029).
func (c *Client) TaskBundle(ctx context.Context, id, version string, w io.Writer) error {
	_, err := c.do(ctx, "GET", "/tasks/"+url.PathEscape(id)+"/"+url.PathEscape(version)+".zip", bundleTimeout, nil, nil, w)
	return err
}

// SecureFile fetches the secure file ref, which a SecureFileDownload@1 step of dispatch id names.
func (c *Client) SecureFile(ctx context.Context, id int64, jobToken, ref string) (protocol.SecureFileResponse, error) {
	var out protocol.SecureFileResponse
	ask := func(seal bool) error {
		_, err := c.do(ctx, "POST", "/dispatches/"+strconv.FormatInt(id, 10)+"/secure-file", requestTimeout,
			map[string]string{protocol.JobTokenHeader: jobToken}, protocol.SecureFileRequest{SecureFile: ref, Seal: seal}, &out)
		return err
	}
	err := ask(c.sealKey != nil)
	if e := (*APIError)(nil); c.sealKey != nil && errors.As(err, &e) && e.Status == http.StatusBadRequest {
		err = ask(false) // a server older than the seal field refuses it as an unknown field
	}
	if err != nil || out.Sealed == "" {
		return out, err
	}
	if c.sealKey == nil {
		return out, errors.New("the server sent the secure file sealed, and this agent has no seal key")
	}
	if out.Content, err = protocol.OpenSecrets(c.sealKey, id, c.agentID, out.Sealed); err != nil {
		return out, fmt.Errorf("the sealed secure file: %w", err)
	}
	out.Sealed = ""
	return out, nil
}

// Presign asks for a presigned URL of an artifact of the dispatch in r.
func (c *Client) Presign(ctx context.Context, jobToken string, r protocol.PresignRequest) (protocol.PresignResponse, error) {
	var out protocol.PresignResponse
	err := c.artifactPost(ctx, "presign", jobToken, r, &out)
	return out, err
}

// Commit records an uploaded artifact; a repeated commit of the same bytes succeeds.
func (c *Client) Commit(ctx context.Context, jobToken string, r protocol.CommitRequest) error {
	return c.artifactPost(ctx, "commit", jobToken, r, nil)
}

// Resolve picks the source run of a download and lists its artifacts.
func (c *Client) Resolve(ctx context.Context, jobToken string, r protocol.ResolveRequest) (protocol.ResolveResponse, error) {
	var out protocol.ResolveResponse
	err := c.artifactPost(ctx, "resolve", jobToken, r, &out)
	return out, err
}

// CacheRestore looks up the newest cache entry for r's key or restore keys (R12).
func (c *Client) CacheRestore(ctx context.Context, jobToken string, r protocol.CacheRestoreRequest) (protocol.CacheRestoreResponse, error) {
	var out protocol.CacheRestoreResponse
	err := c.cachePost(ctx, "restore", jobToken, r, &out)
	return out, err
}

// CacheSave asks for a URL to upload a cache entry to; an empty URL means the key is saved already.
func (c *Client) CacheSave(ctx context.Context, jobToken string, r protocol.CacheSaveRequest) (protocol.CacheSaveResponse, error) {
	var out protocol.CacheSaveResponse
	err := c.cachePost(ctx, "save", jobToken, r, &out)
	return out, err
}

// CacheCommit records an uploaded cache entry; a save another job committed first wins.
func (c *Client) CacheCommit(ctx context.Context, jobToken string, r protocol.CacheSaveRequest) error {
	return c.cachePost(ctx, "commit", jobToken, r, nil)
}

// cachePost posts to a cache route, which takes the dispatch id in the body.
func (c *Client) cachePost(ctx context.Context, route, jobToken string, body, out any) error {
	_, err := c.do(ctx, "POST", "/cache/"+route, requestTimeout, map[string]string{protocol.JobTokenHeader: jobToken}, body, out)
	return err
}

// artifactPost posts to an artifact route, which takes the dispatch id in the body.
func (c *Client) artifactPost(ctx context.Context, route, jobToken string, body, out any) error {
	_, err := c.do(ctx, "POST", "/artifacts/"+route, requestTimeout, map[string]string{protocol.JobTokenHeader: jobToken}, body, out)
	return err
}
