// SPDX-License-Identifier: Apache-2.0

// Package gitprovider talks to git hosts: it keeps one bare mirror per repository on each replica
// (mirror.go), and per connection kind it builds git credentials and URLs, verifies and parses
// webhook deliveries, and lists open pull requests (this file and one file per kind).
//
// This is the only file allowed to name host products (internal/lint/brand_test.go).
package gitprovider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// The git connection kinds.
const (
	GitHub = "github"
	GitLab = "gitlab"
	// MSGit is the git service of Azure DevOps (Azure Repos). A connection's URL is the
	// organization, such as https://dev.azure.com/acme, and a repository path is project/repo.
	MSGit      = "ms-git-repos"
	GenericGit = "generic-git"
)

// MSGitLabel is the name people know MSGit by: the pickers, the messages and the Guide show it.
const MSGitLabel = "Azure Repos"

// AConnection says "a github connection" in a message, with the name people know the kind by.
func AConnection(kind string) string {
	if kind == MSGit {
		return "an " + MSGitLabel + " connection"
	}
	return "a " + kind + " connection"
}

// IsGit reports whether kind is a git connection kind.
func IsGit(kind string) bool {
	return kind == GitHub || kind == GitLab || kind == MSGit || kind == GenericGit
}

// KeptOnServer reports whether c is a git connection that polls its host or reports status: its token
// stays on the server, so no step may use it (R12, docs/git-hosts.md section 7.1).
func KeptOnServer(c store.Connection) bool {
	return IsGit(c.Kind) && (c.ReportStatus || c.TriggerMode == "poll" || c.TriggerMode == "both")
}

// InputTakes reports whether a step input of type connection:<input> may name a connection of
// kind: its own kind, or for connection:git a git kind with a host API, so not generic-git (ADR
// 0028, T3-4).
func InputTakes(input, kind string) bool {
	return kind == input || input == "git" && IsGit(kind) && kind != GenericGit
}

// Auth is a connection's credentials, sealed as this JSON (KTD4).
type Auth struct {
	Token    string `json:"token,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// A kubernetes connection's (ADR 0028, T3-2): a whole kubeconfig, or with a token the PEM CA
	// certificate of the API server, or insecure to skip the server certificate check.
	Kubeconfig string `json:"kubeconfig,omitempty"`
	CACert     string `json:"caCert,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	// An ssh connection's (ADR 0028, Gated): with the username, a private key in PEM or OpenSSH
	// text and its optional passphrase, or the password; and optional known_hosts lines that pin
	// the host key.
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	KnownHosts string `json:"knownHosts,omitempty"`
	// A winrm connection's (Gated): with the username and password, the Windows authentication
	// (Negotiate, Kerberos or Basic; "" is Negotiate), whether the session uses HTTPS (nil is
	// true), and an optional SHA-1 or SHA-256 thumbprint of the target's HTTPS certificate that
	// pins it, upper-case hex (CleanThumbprint).
	Authentication string `json:"authentication,omitempty"`
	UseHTTPS       *bool  `json:"useHttps,omitempty"`
	Thumbprint     string `json:"thumbprint,omitempty"`
	// A generic connection's extra request headers, one "Name: value" per line, sent by
	// HttpRequest@1 with its auth. Every value is a secret.
	Headers string `json:"headers,omitempty"`
	// A cloud connection's (design/cloud-tasks-plan.md). The connection's provider column, not any
	// field here, decides which of these apply; validate with CheckCloudAuth. The type is defined in
	// protocol because it is also the wire shape sent to the agent, and so that Auth converts to
	// protocol.ConnectionAuth whole. A nil pointer keeps Auth comparable by == and equal to the zero
	// Auth.
	Cloud *protocol.CloudAuth `json:"cloud,omitempty"`
}

// authShapes describes the auth each connection kind takes (R2).
var authShapes = map[string]string{
	GitHub:     "a token",
	GitLab:     "a token",
	MSGit:      "a token",
	GenericGit: "a token, a username and password, or nothing",
	"registry": "a username and password",
	"generic":  "a token, or a username and password, either with optional headers; or headers alone",
	// An npm or NuGet feed (ADR 0028).
	"package-feed": "a token, or a username and password",
	// A cluster's API server (ADR 0028, T3-2).
	"kubernetes": "a kubeconfig, or a token with an optional PEM caCert or insecure, not both",
	// A machine reached over SSH by the remote-login tasks (ADR 0028, Gated).
	"ssh": "a username with a privateKey (and an optional passphrase) or a password, not both, and optional knownHosts",
	// A Windows machine reached over WinRM by the remote-login tasks (Gated).
	"winrm": "a username and a password, with an optional authentication (Negotiate, Kerberos or Basic), useHttps and thumbprint",
	// A cloud provider (design/cloud-tasks-plan.md). Validated per provider by CheckCloudAuth; the
	// shape here is only for a kind-level message.
	"cloud": "a provider's credentials, checked against the connection's provider",
}

// KindInfo names and describes a connection kind for the pickers, so the web UI holds no host
// names (ADR 0026). Description is the line under the picker; Details says what the kind connects
// to and what pipelines use it for, for the kinds reference page. Both live here, because only
// this file may name a host product.
type KindInfo struct{ Kind, Label, Description, Details string }

// KindInfos lists every connection kind in menu order.
var KindInfos = []KindInfo{
	{GitHub, "GitHub", "Repositories on a hosted or self-managed server, read with an access token.",
		"A GitHub or GitHub Enterprise account. Pipelines check out its repositories, start on its pushes and pull requests, and post their result back on each commit."},
	{GitLab, "GitLab", "Projects on a hosted or self-managed server, read with an access token.",
		"A GitLab server (gitlab.com or your own). Same uses as GitHub: checkout, triggers on push and merge request, and result status on each commit."},
	{MSGit, MSGitLabel, "Repositories of an organization, read with a personal access token.",
		"Azure Repos. The URL is the organization and a repository is named project/repo. Same uses as the two above: checkout, triggers on push and pull request, and result status on each commit."},
	{GenericGit, "Generic git", "Any git server reachable over https, with a token, a user name and password, or nothing.",
		"A git server with no host API, such as a self-hosted plain git service or a bare SSH remote. Checkout and triggers by polling or webhook only. It cannot list your repositories, start a run from a pull request, or report a result back, because there is no API to ask or tell. Choose one of the three above when your host is one of them."},
	{"registry", "Container registry", "A container image registry, with a user name and password.",
		"A container image registry. Used to log in before pulling or pushing images, in Container tasks and container jobs."},
	{"package-feed", "Package feed", "An npm or NuGet feed, with a token or a user name and password.",
		"A package feed such as npm, NuGet, Maven or pip. Used by the feed sign-in tasks so builds can restore and publish packages."},
	{"kubernetes", "Kubernetes", "A cluster's API server, with a kubeconfig, or a token and the server's CA certificate.",
		"A Kubernetes cluster, given by its kubeconfig. Used by the kubectl, Helm and manifest deploy tasks."},
	{"ssh", "SSH", "A machine the remote-login tasks reach over SSH, with a user name and a private key or password.",
		"A machine reached over SSH with a username and key. Used by the SSH command and file copy tasks, for targets that run no agent."},
	{"winrm", "WinRM", "A Windows machine the remote PowerShell and file copy tasks reach, with a user name and password.",
		"A Windows machine reached over WinRM (PowerShell remoting) with a user name and password, for targets that run no agent. Used by RemotePowerShell and RemoteWindowsFileCopy. A machine outside a domain with a self-signed HTTPS certificate is pinned by the certificate's thumbprint."},
	{"cloud", "Cloud provider", "AWS, Azure or OCI, for the cloud CLI tasks. The provider is chosen when the connection is made.",
		"A cloud account on AWS, Azure or OCI. Used by the CloudCommand and CloudCli tasks to sign in before running that provider's CLI. The provider is chosen now and cannot change."},
	{"generic", "Generic", "Any other service, with a token, a user name and password, or request headers.",
		"Any other service: a URL with an optional username, password or token, and optional request headers such as an API key. Used by tasks such as HttpRequest."},
}

// CheckAuth reports whether a has the shape kind takes (R2). Unknown JSON fields are the
// decoder's to refuse.
func CheckAuth(kind string, a Auth) error {
	if a.Headers != "" {
		if kind != "generic" {
			return fmt.Errorf("only a generic connection takes headers")
		}
		hs, err := protocol.ParseHeaders(a.Headers)
		if err != nil {
			return err
		}
		if len(hs) == 0 {
			return fmt.Errorf("headers has only blank lines; leave it out instead")
		}
		for _, h := range hs {
			// The token or the username and password are the Authorization header; one set here too
			// would be silently replaced.
			if strings.EqualFold(h[0], "Authorization") && (a.Token != "" || a.Username != "" || a.Password != "") {
				return fmt.Errorf("header Authorization: leave out the token and the username and password, which are sent as Authorization")
			}
		}
	}
	k8s := a.Kubeconfig != "" || a.CACert != "" || a.Insecure
	ssh := a.PrivateKey != "" || a.Passphrase != "" || a.KnownHosts != ""
	winrm := a.Authentication != "" || a.UseHTTPS != nil || a.Thumbprint != ""
	token := a.Token != "" && a.Username == "" && a.Password == "" && !k8s && !ssh && !winrm
	basic := a.Token == "" && a.Username != "" && a.Password != "" && !k8s && !ssh && !winrm
	var ok bool
	switch kind {
	case GitHub, GitLab, MSGit:
		ok = token
	case GenericGit:
		ok = token || basic || a == Auth{}
	case "registry":
		ok = basic
	case "generic":
		ok = token || basic || a == Auth{Headers: a.Headers} && a.Headers != ""
	case "package-feed":
		ok = token || basic
	case "kubernetes":
		kubeconfig := a == Auth{Kubeconfig: a.Kubeconfig} && a.Kubeconfig != ""
		clusterToken := a.Token != "" && a.Username == "" && a.Password == "" && a.Kubeconfig == "" && !ssh && !winrm &&
			!(a.CACert != "" && a.Insecure) && (a.CACert == "" || strings.Contains(a.CACert, "-----BEGIN CERTIFICATE-----"))
		ok = kubeconfig || clusterToken
	case "ssh":
		ok = a.Token == "" && !k8s && !winrm && a.Username != "" &&
			(a.PrivateKey != "") != (a.Password != "") && (a.Passphrase == "" || a.PrivateKey != "")
	case "winrm":
		https := a.UseHTTPS == nil || *a.UseHTTPS
		switch {
		case !slices.Contains([]string{"", "Negotiate", "Kerberos", "Basic"}, a.Authentication):
			return fmt.Errorf("authentication of a winrm connection must be Negotiate, Kerberos or Basic")
		case a.Authentication == "Basic" && !https:
			return fmt.Errorf("Basic authentication sends the password itself, so a winrm connection takes it only with useHttps")
		case a.Thumbprint != "" && !https:
			return fmt.Errorf("a thumbprint pins an HTTPS certificate, so a winrm connection takes it only with useHttps")
		case a.Thumbprint != "" && len(a.Thumbprint) != 40 && len(a.Thumbprint) != 64 || strings.Trim(a.Thumbprint, "0123456789ABCDEF") != "":
			return fmt.Errorf("thumbprint must be the certificate's SHA-1 (40 hex digits) or SHA-256 (64 hex digits) thumbprint")
		// The pin is checked on a TLS connection of its own just before the session (the agent's
		// winremote.go), so Basic, which would hand the password itself to that session, is refused.
		case a.Thumbprint != "" && a.Authentication == "Basic":
			return fmt.Errorf("a winrm connection with a thumbprint takes Negotiate or Kerberos, not Basic")
		}
		ok = a.Token == "" && !k8s && !ssh && a.Cloud == nil && a.Username != "" && a.Password != ""
	case "cloud":
		// A cloud connection's auth depends on its provider, which Auth does not carry. The
		// connections API validates it with CheckCloudAuth once it knows the provider.
		return fmt.Errorf("a cloud connection's auth is checked per provider with CheckCloudAuth")
	default:
		return fmt.Errorf("unknown connection kind %q", kind)
	}
	if !ok {
		return fmt.Errorf("auth of %s must be %s", AConnection(kind), authShapes[kind])
	}
	return nil
}

// Remote is one repository on a host, with the credentials git sends to it.
type Remote struct {
	Kind string
	// Path is the repository path under the connection URL, as configured.
	Path string
	// URL is the clone URL. It never carries credentials.
	URL string
	// header is the http.extraHeader git sends, or "".
	header string
}

// String returns the clone URL, so a Remote printed in a log shows no credential.
func (r Remote) String() string { return r.URL }

// NewRemote returns repository path on the connection of kind at connURL, an https URL without
// user info. The path is checked (CheckRepoPath) and the clone URL keeps the connection's host
// (KTD6).
func NewRemote(kind, connURL, path string, auth Auth) (Remote, error) {
	base, err := baseURL(connURL, path)
	if err != nil {
		return Remote{}, err
	}
	var u *url.URL
	switch kind {
	case GitHub, GitLab:
		u = base.JoinPath(strings.TrimSuffix(strings.Trim(path, "/"), ".git") + ".git")
	case MSGit:
		project, repo, err := msgitSplit(path)
		if err != nil {
			return Remote{}, err
		}
		u = base.JoinPath(project, "_git", repo)
	case GenericGit:
		u = base.JoinPath(path)
	default:
		return Remote{}, fmt.Errorf("%q is not a git connection kind", kind)
	}
	if u.Host != base.Host {
		return Remote{}, fmt.Errorf("repository path %q leaves the connection's host", path)
	}
	return Remote{Kind: kind, Path: path, URL: u.String(), header: gitAuthHeader(kind, auth)}, nil
}

// baseURL parses a connection URL and checks the repository path under it.
func baseURL(connURL, path string) (*url.URL, error) {
	if err := CheckRepoPath(path); err != nil {
		return nil, err
	}
	return CheckConnectionURL(connURL)
}

// CheckSSHURL parses an ssh connection's URL: ssh://<host>[:<port>], nothing more.
func CheckSSHURL(connURL string) (*url.URL, error) { return checkHostURL("ssh", connURL) }

// CheckWinRMURL parses a winrm connection's URL: winrm://<host>[:<port>], nothing more.
func CheckWinRMURL(connURL string) (*url.URL, error) { return checkHostURL("winrm", connURL) }

// CleanThumbprint is a certificate thumbprint as pasted, without the spaces, colons and the
// invisible direction marks the Windows certificate dialog copies with it, in upper case.
func CleanThumbprint(s string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '\t' || r == '\u200e' || r == '\u200f' || r == '\ufeff' {
			return -1
		}
		return r
	}, s))
}

// checkHostURL parses a machine's URL: <scheme>://<host>[:<port>], nothing more.
func checkHostURL(scheme, connURL string) (*url.URL, error) {
	bad := fmt.Errorf("connection URL must be %s://<host> or %s://<host>:<port>", scheme, scheme)
	u, err := url.Parse(connURL)
	if err != nil {
		return nil, bad
	}
	port, _ := strconv.Atoi(u.Port())
	// A host starting with - would reach a command line as an option.
	if u.Scheme != scheme || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.Opaque != "" || u.Port() != "" && (port < 1 || port > 65535) || strings.HasSuffix(u.Host, ":") {
		return nil, bad
	}
	return u, nil
}

// CheckConnectionURL parses a connection URL: https, without user info, query or fragment.
func CheckConnectionURL(connURL string) (*url.URL, error) {
	u, err := url.Parse(connURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("connection URL must be an https URL without user info, query or fragment")
	}
	return u, nil
}

// gitAuthHeader is the Authorization header git sends to a host of kind (KTD6, AS13).
func gitAuthHeader(kind string, a Auth) string {
	var value string
	switch {
	case kind == GitHub:
		value = basicAuth("x-access-token", a.Token)
	case kind == GitLab:
		value = basicAuth("oauth2", a.Token)
	case kind == MSGit:
		value = basicAuth("", a.Token)
	case a.Token != "":
		value = "Bearer " + a.Token
	case a.Username != "":
		value = basicAuth(a.Username, a.Password)
	default:
		return ""
	}
	return "Authorization: " + value
}

func basicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// PullHeadRef is the host ref that holds the head of pull request number (KTD7): refs/pull/<n>/head
// on github, refs/merge-requests/<n>/head on gitlab, and the source branch on ms-git-repos, which
// documents no head ref. generic-git has no pull requests.
func PullHeadRef(kind string, number int, source string) string {
	switch kind {
	case GitHub:
		return fmt.Sprintf("refs/pull/%d/head", number)
	case GitLab:
		return fmt.Sprintf("refs/merge-requests/%d/head", number)
	case MSGit:
		return source
	}
	return ""
}

// What a Change is about.
const (
	ChangeBranch = "branch"
	ChangeTag    = "tag"
	ChangePull   = "pr"
)

// Change is one sighting of a branch, tag or pull request, from a webhook delivery (KTD9).
type Change struct {
	// Repository is the repository path under the connection URL, as the host names it. Find it
	// with store.RepositoryByPath among the delivering connection's repositories only (KTD8).
	Repository string
	// Kind is ChangeBranch, ChangeTag or ChangePull.
	Kind string
	// Ref is the full name of a branch or tag, such as refs/heads/main.
	Ref string
	// Before is what the host says the branch or tag held before the push: "" when it did not
	// exist. On a pull request it is the previous head when the host sends one, else "".
	Before string
	// After is the branch's commit, or the tag's raw target, which is a tag object for an
	// annotated tag (KTD9); "" when Deleted.
	After   string
	Deleted bool
	// Pull is the pull request's whole state (ChangePull).
	Pull PullRequest
	// Closed is set when the pull request is closed or merged (ChangePull).
	Closed bool
}

// PullRequest is the state of a pull request as the host reports it.
type PullRequest struct {
	Number int
	// Head is the head commit.
	Head string
	// Source and Target are full branch refs; Source is in the fork when Fork is set.
	Source, Target string
	Draft, Fork    bool
}

func (p PullRequest) valid() bool {
	return p.Number > 0 && ValidSHA(p.Head) && CheckRef(p.Source) == nil && CheckRef(p.Target) == nil
}

// BodySigned reports whether kind verifies a delivery by an HMAC of its body. The other kinds
// verify by a header alone, so the receiver checks them before it reads the body (KTD17).
func BodySigned(kind string) bool { return kind == GitHub || kind == GenericGit }

// Verify checks a webhook delivery against the connection's secret in constant time (R15):
//   - github: X-Hub-Signature-256, an HMAC-SHA256 of the body;
//   - gitlab: X-Gitlab-Token equal to the secret;
//   - ms-git-repos: Basic auth whose password is the secret;
//   - generic-git: X-Signature-256, an HMAC-SHA256 of the body.
//
// It reads body only when BodySigned(kind). An empty secret never verifies.
func Verify(kind string, h http.Header, body, secret []byte) bool {
	if len(secret) == 0 {
		return false
	}
	switch kind {
	case GitHub:
		return verifyHMAC(h.Get("X-Hub-Signature-256"), body, secret)
	case GitLab:
		return subtle.ConstantTimeCompare([]byte(h.Get("X-Gitlab-Token")), secret) == 1
	case MSGit:
		_, password, ok := (&http.Request{Header: h}).BasicAuth()
		return ok && subtle.ConstantTimeCompare([]byte(password), secret) == 1
	case GenericGit:
		return verifyHMAC(h.Get("X-Signature-256"), body, secret)
	}
	return false
}

// verifyHMAC checks a "sha256=<hex>" signature of body.
func verifyHMAC(signature string, body, secret []byte) bool {
	sum, ok := strings.CutPrefix(signature, "sha256=")
	got, err := hex.DecodeString(sum)
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return ok && err == nil && hmac.Equal(got, mac.Sum(nil))
}

// Delivery is a parsed webhook delivery.
type Delivery struct {
	// ID identifies the delivery for the replay check (R16): X-GitHub-Delivery; Idempotency-Key,
	// else X-Gitlab-Event-UUID; the ms-git-repos payload id; or the optional generic-git
	// X-Delivery-Id. It is "" when the host sent none.
	ID string
	// Changes are the sightings the delivery carries (R17), none for an event the server
	// ignores. A ref, SHA or repository path that fails the KTD6 checks gives no change.
	Changes []Change
}

// Parse reads a verified delivery. Only a body that the event needs and that is not JSON is an
// error.
func Parse(kind string, h http.Header, body []byte) (Delivery, error) {
	switch kind {
	case GitHub:
		return parseGitHub(h, body)
	case GitLab:
		return parseGitLab(h, body)
	case MSGit:
		return parseMSGit(body)
	case GenericGit:
		return parseGenericGit(h, body)
	}
	return Delivery{}, fmt.Errorf("%q is not a git connection kind", kind)
}

const zeroSHA = "0000000000000000000000000000000000000000"

// refKind is the change kind of a branch or tag ref; ok is false for any other ref.
func refKind(ref string) (kind string, ok bool) {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return ChangeBranch, true
	case strings.HasPrefix(ref, "refs/tags/"):
		return ChangeTag, true
	}
	return "", false
}

// refChange is a push of a branch or tag ref in repo from before to after, as hosts report them,
// with the zero SHA for a missing side. It is nothing for another ref or a malformed value.
func refChange(repo, ref, before, after string) []Change {
	kind, ok := refKind(ref)
	if !ok {
		return nil
	}
	if CheckRepoPath(repo) != nil || CheckRef(ref) != nil || !ValidSHA(before) || !ValidSHA(after) || before == zeroSHA && after == zeroSHA {
		return nil
	}
	c := Change{Repository: repo, Kind: kind, Ref: ref, Before: before, After: after}
	if before == zeroSHA {
		c.Before = ""
	}
	if after == zeroSHA {
		c.After, c.Deleted = "", true
	}
	return []Change{c}
}

// pullChange is the whole state of a pull request in repo (KTD9), or nothing for a malformed
// value. before is the previous head when the host sent one, else "".
func pullChange(repo string, p PullRequest, before string, closed bool) []Change {
	if CheckRepoPath(repo) != nil || !p.valid() || before != "" && !ValidSHA(before) {
		return nil
	}
	return []Change{{Repository: repo, Kind: ChangePull, Before: before, Pull: p, Closed: closed}}
}

// PullList is one read of a repository's open pull requests (R18).
type PullList struct {
	// Pulls holds every open pull request, unless NotModified.
	Pulls []PullRequest
	// NotModified means the host answered 304 to the ETag passed in: the list is unchanged.
	NotModified bool
	// ETag is the github list's validator, for the next read. It is kept only when the list fits
	// one page, because a later page can change while the first stays the same.
	ETag string
	// RetryAt is set when the host answered but asked for no call before then (Retry-After on a
	// success). The connection then waits as for a RateLimitError.
	RetryAt time.Time
}

// RateLimitError is a host refusing a call for its rate limit (docs/git-hosts.md, section 3.5).
// The limit belongs to the token, so every repository of the connection waits until Until.
type RateLimitError struct{ Until time.Time }

func (e *RateLimitError) Error() string {
	return "rate limited by the host until " + e.Until.UTC().Format(time.RFC3339)
}

// ListPulls reads every page of the open pull requests of repository path on the github, gitlab
// or ms-git-repos connection at connURL. hc makes the calls. etag is the ETag of the last read,
// or "".
func ListPulls(ctx context.Context, hc *http.Client, kind, connURL, path string, auth Auth, etag string) (PullList, error) {
	base, err := baseURL(connURL, path)
	if err != nil {
		return PullList{}, err
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git") // the API names the project, as NewRemote does
	switch kind {
	case GitHub:
		return listGitHub(ctx, hc, githubAPI(base), path, auth, etag)
	case GitLab:
		return listGitLab(ctx, hc, base.JoinPath("api/v4"), path, auth)
	case MSGit:
		return listMSGit(ctx, hc, base, path, auth)
	}
	return PullList{}, fmt.Errorf("a %s connection has no pull request list", kind)
}

// githubAPI is the API base of a github connection at base: api.github.com for github.com, else
// the GitHub Enterprise Server's /api/v3.
func githubAPI(base *url.URL) *url.URL {
	if strings.EqualFold(base.Host, "github.com") {
		return &url.URL{Scheme: "https", Host: "api.github.com"}
	}
	return base.JoinPath("api/v3")
}

// hostStates maps a status state to the state each kind posts (docs/git-hosts.md section 6).
var hostStates = map[string]map[string]string{
	GitHub: {"pending": "pending", "running": "pending", "succeeded": "success", "failed": "failure", "canceled": "error",
		"neutral": "success"},
	GitLab: {"pending": "pending", "running": "running", "succeeded": "success", "failed": "failed", "canceled": "canceled",
		"neutral": "success"},
	MSGit: {"pending": "pending", "running": "pending", "succeeded": "succeeded", "failed": "failed", "canceled": "error",
		"neutral": "notApplicable"},
}

// gitlabRefusedTransition is in the message of a GitLab 400 that refused a status's state change
// (StateMachines::InvalidTransition). GitLab has still stored the new description then (AS8).
const gitlabRefusedTransition = "Cannot transition status"

// PostStatus posts s to repository path on the github, gitlab or ms-git-repos connection at
// connURL (docs/git-hosts.md section 6). hc makes the call. A host answer other than 2xx is a
// *PostError, and a failed call a *url.Error.
func PostStatus(ctx context.Context, hc *http.Client, kind, connURL, path string, auth Auth, s HostStatus) error {
	base, err := baseURL(connURL, path)
	if err != nil {
		return err
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git") // the API names the project, as NewRemote does
	switch kind {
	case GitHub:
		return post(ctx, hc, githubAPI(base).JoinPath("repos", path, "statuses", s.SHA).String(), http.Header{
			"Accept":               {"application/vnd.github+json"},
			"X-Github-Api-Version": {"2022-11-28"},
			"Authorization":        {"Bearer " + auth.Token},
		}, struct {
			State       string `json:"state"`
			TargetURL   string `json:"target_url,omitempty"`
			Description string `json:"description"`
			Context     string `json:"context"`
		}{s.State, s.Link, s.Description, "minzo/" + s.Name})
	case GitLab:
		// The project path is one escaped segment: group%2Fapp.
		u := base.JoinPath("api/v4").String() + "/projects/" + url.PathEscape(path) + "/statuses/" + url.PathEscape(s.SHA)
		return post(ctx, hc, u, http.Header{"Private-Token": {auth.Token}}, struct {
			State       string `json:"state"`
			Name        string `json:"name"`
			TargetURL   string `json:"target_url,omitempty"`
			Description string `json:"description"`
			Ref         string `json:"ref,omitempty"`
		}{s.State, "minzo/" + s.Name, s.Link, s.Description, s.Ref})
	case MSGit:
		project, repo, err := msgitSplit(path)
		if err != nil {
			return err
		}
		// A pull request target goes to the pull request, which the merge policy reads.
		u := base.JoinPath(project, "_apis/git/repositories", repo, "commits", s.SHA, "statuses")
		if s.Pull > 0 {
			u = base.JoinPath(project, "_apis/git/repositories", repo, "pullRequests", strconv.Itoa(s.Pull), "statuses")
		}
		u.RawQuery = "api-version=7.1"
		type statusContext struct {
			Genre string `json:"genre"`
			Name  string `json:"name"`
		}
		return post(ctx, hc, u.String(), http.Header{"Authorization": {basicAuth("", auth.Token)}}, struct {
			State       string        `json:"state"`
			Description string        `json:"description"`
			TargetURL   string        `json:"targetUrl,omitempty"`
			Context     statusContext `json:"context"`
		}{s.State, s.Description, s.Link, statusContext{"minzo", s.Name}})
	}
	return fmt.Errorf("a %s connection has no status API", kind)
}

// get reads one page of a host API. A call refused for the rate limit is a RateLimitError, and a
// Retry-After on a success moves l.RetryAt.
func (l *PullList) get(ctx context.Context, hc *http.Client, u string, h http.Header) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header = h.Clone()
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, nil, err
	}
	until, limited := rateLimit(resp, time.Now())
	if limited {
		return nil, nil, &RateLimitError{Until: until}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotModified {
		return nil, nil, fmt.Errorf("GET %s: %s", req.URL, resp.Status)
	}
	if until.After(l.RetryAt) {
		l.RetryAt = until
	}
	return resp, body, nil
}

// rateLimit classifies a host answer (docs/git-hosts.md, section 3.5). It is limited when it is a
// 429, or a 403 with x-ratelimit-remaining: 0 or Retry-After. until is when to call again: after
// Retry-After, else at the rate-limit reset, else in 60 s. A success with Retry-After is not
// limited but still has an until.
func rateLimit(resp *http.Response, now time.Time) (until time.Time, limited bool) {
	h := resp.Header
	limited = resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusForbidden && (h.Get("X-Ratelimit-Remaining") == "0" || h.Get("Retry-After") != "")
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
		return now.Add(time.Duration(s) * time.Second), limited
	}
	if !limited {
		return time.Time{}, false
	}
	for _, key := range []string{"X-Ratelimit-Reset", "Ratelimit-Reset"} {
		if s, err := strconv.ParseInt(h.Get(key), 10, 64); err == nil {
			return time.Unix(s, 0), true
		}
	}
	return now.Add(time.Minute), true
}
