// SPDX-License-Identifier: Apache-2.0

// Package protocol holds the messages of agent protocol v1, shared by minzo-server and minzo-client
// (docs/api/agent-protocol.md).
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Version is the protocol version, in the base path and in every job message.
const Version = "v1"

// BasePath is the path every agent call starts with.
const BasePath = "/api/agent/v1"

// AgentNameRule is the rule for agent names, checked by the server at registration and by
// configure before it spends a token use.
var AgentNameRule = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// JobTokenHeader carries the job token on job-scoped calls.
const JobTokenHeader = "X-Job-Token"

// CapabilityComputerName is the capability holding the agent's host name, which the server
// shows as the agent's hostname.
const CapabilityComputerName = "Agent.ComputerName"

// CapabilityContainerJobs is the capability of an agent that runs container jobs: Linux, with the
// docker CLI. The compiler demands it of a container job (ADR 0030).
const CapabilityContainerJobs = "containerJobs"

// CapabilityFileArtifacts is the capability of an agent that stores a single-file artifact as it is
// (ADR 0043). An agent without it packs every artifact into a tar.gz, and the run page warns.
const CapabilityFileArtifacts = "singleFileArtifacts"

// Agent states a heartbeat reports.
const (
	StatusIdle = "idle"
	StatusBusy = "busy"
)

// Job results.
const (
	Succeeded           = "Succeeded"
	SucceededWithIssues = "SucceededWithIssues"
	Failed              = "Failed"
	Canceled            = "Canceled"
	Skipped             = "Skipped" // a step whose condition was false
)

// Passed reports whether result is a success: Succeeded or SucceededWithIssues.
func Passed(result string) bool { return result == Succeeded || result == SucceededWithIssues }

// Error codes of a 401 on the agent API. The agent stops for good only on CodeUnauthorized: its
// own secret was refused. CodeJobTokenInvalid means the dispatch is no longer the agent's to
// report, so it drops the job and goes on.
const (
	CodeUnauthorized    = "unauthorized"
	CodeJobTokenInvalid = "job_token_invalid"
)

// Issue types.
const (
	IssueError   = "error"
	IssueWarning = "warning"
)

// Issue codes the server sets when it ends a dispatch itself, or drops part of what an agent
// reported.
const (
	IssueAgentLost      = "AgentLost"
	IssueTimedOut       = "TimedOut"
	IssueAgentDisabled  = "AgentDisabled"  // the agent a queued deployment target is pinned to is disabled
	IssueTargetRemoved  = "TargetRemoved"  // a queued dispatch's target is no longer a resource of its agent
	IssuePoolNotAllowed = "PoolNotAllowed" // a queued dispatch's pool no longer serves its run's project
	IssueOutputsDropped = "OutputsDropped" // complete's outputs were not stored (a warning)
	IssueSecretMissing  = "SecretMissing"  // the claim could not read a secret of the job (R2, R11)
	// IssueConnectionMissing: the claim could not read a connection a step of the job names (R27).
	IssueConnectionMissing = "ConnectionMissing"
)

// ServerIssueCodes are the issue codes only the server sets; complete clears them from an agent's
// issues, so a job cannot claim, for example, AgentDisabled to skip its own on.failure hook.
// OutputsDropped is not one: the agent sets it when it drops outputs itself, and nothing acts on it.
var ServerIssueCodes = []string{IssueAgentLost, IssueTimedOut, IssueAgentDisabled, IssueTargetRemoved, IssueSecretMissing,
	IssueConnectionMissing, IssuePoolNotAllowed}

// RegisterRequest is the body of POST /register.
type RegisterRequest struct {
	Token        string               `json:"token"`
	Name         string               `json:"name"`
	Pool         string               `json:"pool"`
	Environments []EnvironmentRequest `json:"environments"`
	OS           string               `json:"os"`
	Arch         string               `json:"arch"`
	Version      string               `json:"version"`
	Capabilities map[string]string    `json:"capabilities"`
	PublicKey    string               `json:"publicKey,omitempty"`
	// SealKey is the agent's X25519 public key, base64 (raw standard), to which the server seals
	// the secrets of its claims (ParseSealKey); an older agent sends none.
	SealKey string `json:"sealKey,omitempty"`
	// Tags are the agent's own, besides those of Environments: the server keeps both as the
	// agent's tags, by which a deployment to a pool resource selects it.
	Tags []string `json:"tags,omitempty"`
}

// AgentTokenRequest is an Ed25519-signed short-lived assertion. Signature covers the JSON of
// AgentTokenClaims exactly as Marshal encodes it.
type AgentTokenClaims struct {
	AgentID int64 `json:"agentId"`
	IAT     int64 `json:"iat"`
	Exp     int64 `json:"exp"`
}

type AgentTokenRequest struct {
	AgentTokenClaims
	Signature string `json:"signature"`
}

type AgentTokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt"`
}

type AgentKeyRequest struct {
	PublicKey string `json:"publicKey"`
}

// EnvironmentRequest names an environment to join, bare or as project/environment, and the
// resource's tags.
type EnvironmentRequest struct {
	Name string   `json:"name"`
	Tags []string `json:"tags"`
}

// RegisterResponse carries the agent's secret, shown only here.
type RegisterResponse struct {
	AgentID          int64  `json:"agentId"`
	PoolID           int64  `json:"poolId"`
	Secret           string `json:"secret"`
	HeartbeatSeconds int    `json:"heartbeatSeconds"`
	PollWaitSeconds  int    `json:"pollWaitSeconds"`
	// Brand is the server's application name, for the agent service's display name; an older
	// server leaves it out.
	Brand string `json:"brand,omitempty"`
}

// HeartbeatRequest is the body of POST /heartbeat. Capabilities are sent until a heartbeat
// carrying them is accepted.
type HeartbeatRequest struct {
	Status        string            `json:"status"`
	DispatchID    *int64            `json:"dispatchId,omitempty"`
	Capabilities  map[string]string `json:"capabilities,omitempty"`
	Version       string            `json:"version,omitempty"`
	UpdateVersion string            `json:"updateVersion,omitempty"`
	UpdateStatus  string            `json:"updateStatus,omitempty"`
	UpdateError   string            `json:"updateError,omitempty"`
}

// AgentUpdate is a same-server binary update requested by an administrator.
type AgentUpdate struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

// HeartbeatResponse lists the dispatches the agent must stop and whether it may claim work.
type HeartbeatResponse struct {
	Cancel []int64      `json:"cancel"`
	Drain  bool         `json:"drain"`
	Update *AgentUpdate `json:"update,omitempty"`
}

// JobMessage is the envelope of a claimed job. The fields that describe the job itself are stored
// with the dispatch and sent as stored next to these; the agent reads them from the raw message.
type JobMessage struct {
	Protocol               string `json:"protocol"`
	DispatchID             int64  `json:"dispatchId"`
	JobToken               string `json:"jobToken"`
	TimeoutInMinutes       int    `json:"timeoutInMinutes"`
	CancelTimeoutInMinutes int    `json:"cancelTimeoutInMinutes"`
	// Sealed holds the job's secrets and connection auth sealed to the agent's seal key (Sealed,
	// SealSecrets); empty for an agent without one, and for a job with neither.
	Sealed string `json:"sealed,omitempty"`
}

// StepTask is the task of a job message's task step. A built-in task has handler native and only
// its name and pinned version. A plugin task (ADR 0029) also has its id, the sha256 of its bundle
// zip, every handler its task.yaml lists (handler joins their names with commas), its
// minimumAgentVersion, and the types of its connection and secureFile inputs by input name.
type StepTask struct {
	Name                string                 `json:"name"`
	Version             string                 `json:"version"`
	Handler             string                 `json:"handler"`
	ID                  string                 `json:"id,omitempty"`
	SHA256              string                 `json:"sha256,omitempty"`
	Execution           map[string]TaskHandler `json:"execution,omitempty"`
	MinimumAgentVersion string                 `json:"minimumAgentVersion,omitempty"`
	InputTypes          map[string]string      `json:"inputTypes,omitempty"`
}

// TaskHandler is one handler of a plugin task: the file it runs, relative to the bundle root, and
// for process the platforms (<os>-<arch>) the file runs on.
type TaskHandler struct {
	Target    string   `json:"target"`
	Platforms []string `json:"platforms,omitempty"`
}

// Container is a container of a container job (ADR 0030): a resources.containers item, or a job's
// inline container with no alias, as the Plan stores it and the job message sends it. Endpoint
// names the registry connection the agent logs in with; Env values may hold $(var) macros.
type Container struct {
	Alias           string            `json:"alias,omitempty"`
	Image           string            `json:"image"`
	Endpoint        string            `json:"endpoint,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	Ports           []string          `json:"ports,omitempty"`
	Volumes         []string          `json:"volumes,omitempty"`
	Options         string            `json:"options,omitempty"`
	MapDockerSocket bool              `json:"mapDockerSocket"`
	MountReadOnly   MountReadOnly     `json:"mountReadOnly"`
}

// MountReadOnly says which agent folders a container gets read-only. Externals has no effect: the
// agent has no externals folder.
type MountReadOnly struct {
	Work      bool `json:"work"`
	Externals bool `json:"externals"`
	Tools     bool `json:"tools"`
	Tasks     bool `json:"tasks"`
}

// MaxTaskBundle is the most bytes a plugin task bundle zip may have (ADR 0029).
const MaxTaskBundle = 100 << 20

// Connection is one entry of a job message's connections, keyed by the name the steps use: a
// registry, package-feed, kubernetes, ssh, generic or git connection's kind, URL and auth (R25; a git one only
// for a connection:git input, ADR 0028 T3-4). Only the claim's answer
// holds it.
type Connection struct {
	Kind string `json:"kind"`
	URL  string `json:"url"`
	// Provider and Region are set on a cloud connection (design/cloud-tasks-plan.md): the provider
	// (aws|azure|oci) the agent builds the CLI environment for, and the connection's default region,
	// which a task's region input overrides. Empty on every other kind.
	Provider string         `json:"provider,omitempty"`
	Region   string         `json:"region,omitempty"`
	Auth     ConnectionAuth `json:"auth"`
}

// ConnectionAuth is a connection's credentials: a token, or a username and password. A
// kubernetes connection has a kubeconfig, or a token with the API server's PEM CA certificate or
// insecure (ADR 0028, T3-2). An ssh connection has a username with a private key and its optional
// passphrase, or a password, and optional known_hosts lines (ADR 0028, Gated).
type ConnectionAuth struct {
	Token      string `json:"token,omitempty"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
	Kubeconfig string `json:"kubeconfig,omitempty"`
	CACert     string `json:"caCert,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	KnownHosts string `json:"knownHosts,omitempty"`
	// A winrm connection's, with Username and Password: Negotiate (""), Kerberos or Basic; whether
	// the session uses HTTPS (nil is true); and an optional SHA-1 or SHA-256 hex thumbprint that pins
	// the target's HTTPS certificate. None is a secret.
	Authentication string `json:"authentication,omitempty"`
	UseHTTPS       *bool  `json:"useHttps,omitempty"`
	Thumbprint     string `json:"thumbprint,omitempty"`
	// A generic connection's extra request headers, one "Name: value" per line (ParseHeaders).
	// Every value is a secret.
	Headers string `json:"headers,omitempty"`
	// A cloud connection's credentials (design/cloud-tasks-plan.md); nil for every other kind. The
	// connection's provider, carried on Connection, decides which fields apply.
	Cloud *CloudAuth `json:"cloud,omitempty"`
}

// CloudAuth is a cloud connection's credentials. This is the wire shape the agent reads to build
// the CLI's environment; the provider on Connection decides which fields apply. CloudSecrets is
// the single source of truth for which of these are masked in logs — keep the two together.
type CloudAuth struct {
	AccessKeyID     string `json:"accessKeyId,omitempty"`     // aws
	SecretAccessKey string `json:"secretAccessKey,omitempty"` // aws, secret
	SessionToken    string `json:"sessionToken,omitempty"`    // aws, secret
	RoleARN         string `json:"roleArn,omitempty"`         // aws
	ExternalID      string `json:"externalId,omitempty"`      // aws
	TenantID        string `json:"tenantId,omitempty"`        // azure
	ClientID        string `json:"clientId,omitempty"`        // azure
	ClientSecret    string `json:"clientSecret,omitempty"`    // azure, secret
	SubscriptionID  string `json:"subscriptionId,omitempty"`  // azure
	UserOCID        string `json:"userOcid,omitempty"`        // oci
	TenancyOCID     string `json:"tenancyOcid,omitempty"`     // oci
	Fingerprint     string `json:"fingerprint,omitempty"`     // oci
	PrivateKey      string `json:"privateKey,omitempty"`      // oci, secret
	Ambient         bool   `json:"ambient,omitempty"`         // any provider: take the agent's instance identity
}

// CloudSecrets are the values of a cloud auth that both masking passes hide: every field that
// carries a credential, never an identifier or a scope. A field added to CloudAuth that is secret
// and left out here leaks into build logs (design risk #1), which TestCloudSecretsCoverage guards.
func (a CloudAuth) CloudSecrets() []string {
	return []string{a.SecretAccessKey, a.SessionToken, a.ClientSecret, a.PrivateKey}
}

// kubeconfigSecret finds a credential value in a kubeconfig, written as YAML or JSON.
var kubeconfigSecret = regexp.MustCompile(`["']?\b(token|client-key-data|password|id-token|refresh-token|client-secret)["']?[ \t]*:[ \t]*["']?([^"'\s,}]+)`)

// Secrets are the values both masking passes hide for a: the token, the password and
// username:password, whose base64 form is Basic auth (R26), an ssh private key and its passphrase,
// and the credential values of a kubeconfig. The kubeconfig itself is not one: its every line
// would be masked.
func (a ConnectionAuth) Secrets() []string {
	out := []string{a.Token, a.Password, a.PrivateKey, a.Passphrase}
	if a.Username != "" && a.Password != "" {
		out = append(out, a.Username+":"+a.Password)
	}
	for _, m := range kubeconfigSecret.FindAllStringSubmatch(a.Kubeconfig, -1) {
		out = append(out, m[2])
	}
	if a.Cloud != nil {
		out = append(out, a.Cloud.CloudSecrets()...)
	}
	// A header that does not parse was refused when the connection was saved.
	hs, _ := ParseHeaders(a.Headers)
	for _, h := range hs {
		out = append(out, h[1])
	}
	return out
}

// ParseHeaders reads a generic connection's headers: one "Name: value" per line, blank lines
// skipped. A name is an HTTP token; a value has no control character but tab.
func ParseHeaders(s string) ([][2]string, error) {
	var out [][2]string
	for i, line := range strings.Split(s, "\n") { // TrimSpace drops the \r of a CRLF line
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || strings.IndexFunc(name, notToken) >= 0 {
			return nil, fmt.Errorf("header line %d must be Name: value, with a name of letters, digits and !#$%%&'*+-.^_`|~", i+1)
		}
		if strings.IndexFunc(value, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) >= 0 {
			return nil, fmt.Errorf("header %s: its value has a control character", name)
		}
		out = append(out, [2]string{name, value})
	}
	return out, nil
}

// notToken reports whether r cannot be in an HTTP header name (RFC 9110 token).
func notToken(r rune) bool {
	return r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
}

// CompleteRequest is the body of POST /dispatches/{id}/complete. Outputs is a JSON object of
// strings: the job's non-secret output variables. The server drops outputs that are not such an
// object or exceed 64 KiB encoded, with an OutputsDropped warning, and still records the result.
type CompleteRequest struct {
	Result  string          `json:"result"`
	Outputs json.RawMessage `json:"outputs,omitempty"`
	Issues  []Issue         `json:"issues,omitempty"`
}

// Issue is one error or warning of a job or step. SourcePath and LineNumber come from a
// task.logissue command.
type Issue struct {
	Type       string `json:"type"` // error or warning
	Code       string `json:"code,omitempty"`
	Message    string `json:"message"`
	SourcePath string `json:"sourcePath,omitempty"`
	LineNumber int    `json:"lineNumber,omitempty"`
}

// Step record states.
const (
	StepRunning   = "running"
	StepCompleted = "completed"
)

// Limits of the job report routes. The server enforces them, because step code can read the job
// token; the agent applies them before it posts.
const (
	MaxBatchLines    = 1000      // lines in one log batch
	MaxLineBytes     = 32 << 10  // bytes of a log line's text; longer text is cut
	MaxDispatchLines = 1_000_000 // log lines one dispatch stores
	MaxRecords       = 1000      // records in one timeline post
	MaxRecordIssues  = 100       // issues of one record; later ones are dropped
	MaxIssueMessage  = 4 << 10   // bytes of an issue message; longer text is cut
	MaxNameLength    = 256       // characters of a record name (cut), a variable or step name (refused)
	MaxVariables     = 1000      // variables one dispatch stores
	MaxVariableValue = 64 << 10  // bytes of a variable value
	MaxOutputsBytes  = 64 << 10  // bytes of complete's encoded outputs (R25, R48)
	MaxRetryCount    = 10        // retries of a failed task step (R34)
	MaxRecordInputs  = 50        // resolved task inputs one record carries; later ones are dropped (ADR 0026)
	MaxInputValue    = 4 << 10   // bytes of one input value; longer text is cut
)

// Step record kinds (ADR 0026). A record without a kind, as an old agent sends it, is a task. Seq 0
// is the init record and seq steps+1 the finalize record, both written by the agent; the server
// accepts records and log batches for seq 0 to steps+1 only.
const (
	KindInit     = "init"
	KindCheckout = "checkout"
	KindTask     = "task"
	KindPost     = "post"
	KindFinalize = "finalize"
)

// KindValid reports whether kind is "" (an old agent) or one of the step record kinds.
func KindValid(kind string) bool {
	switch kind {
	case "", KindInit, KindCheckout, KindTask, KindPost, KindFinalize:
		return true
	}
	return false
}

// TimelineRecord is one step record of POST /dispatches/{id}/timeline, keyed by Seq; the body is
// an array of them. A completed record is never replaced by a running one. The run timeline
// lists the same records. Kind and Inputs are additive (ADR 0026): an old agent sends neither, an
// old server answers 400 to both, so the agent falls back to records without them. Inputs are the task's resolved inputs, masked, sent on the running record.
type TimelineRecord struct {
	Seq        int               `json:"seq"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind,omitempty"`   // init, checkout, task, post or finalize
	Inputs     map[string]string `json:"inputs,omitempty"` // at most MaxRecordInputs values of MaxInputValue bytes
	Status     string            `json:"status"`           // running or completed
	Result     string            `json:"result,omitempty"` // a job result or Skipped, once completed
	StartedAt  *time.Time        `json:"startedAt,omitempty"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
	Issues     []Issue           `json:"issues,omitempty"`
}

// LogBatch is the body of POST /dispatches/{id}/logs: lines of one step, where line i is stored
// as line number FromLine + i. Line numbers start at 1.
type LogBatch struct {
	StepSeq  int       `json:"stepSeq"`
	FromLine int       `json:"fromLine"`
	Lines    []LogLine `json:"lines"`
}

// LogLine is one masked line of a step's output.
type LogLine struct {
	TS   time.Time `json:"ts"`
	Text string    `json:"text"`
}

// Variable is one entry of POST /dispatches/{id}/variables; the body is an array of them. The
// route takes secret variables only: non-secret outputs travel in complete.
type Variable struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	IsSecret bool   `json:"isSecret"`
	IsOutput bool   `json:"isOutput"`
	StepName string `json:"stepName"`
}

// ErrorBody is the body of every error answer.
type ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Artifact presign operations.
const (
	ArtifactPut = "put"
	ArtifactGet = "get"
)

// ArtifactURLTTL is how long a presigned artifact URL stays valid (docs/security.md).
const ArtifactURLTTL = 15 * time.Minute

// Artifact limits (R50). The server enforces them; the agent checks the archive limits itself.
// shortcut: MaxArtifactSize caps an archive at one presigned PUT, add presigned multipart upload
// when packages outgrow it (TD-15).
const (
	MaxArtifactSize       = 5 << 30   // bytes of one archive
	MaxDispatchUploads    = 100       // uploads one dispatch may start
	MaxRunArtifacts       = 1000      // artifacts one run may hold
	MaxArtifactProperties = 16 << 10  // bytes of an artifact's encoded properties
	MaxExpandedBytes      = 64 << 30  // bytes an archive may expand to
	MaxArchiveEntries     = 1_000_000 // entries one archive may hold
)

// PresignRequest is the body of POST /artifacts/presign. Size is the archive's size, for put;
// File is the name of the file for a put of one file stored as it is, and empty for a folder's
// tar.gz; RunID is the run the artifact belongs to, for get, as resolve returned it.
type PresignRequest struct {
	DispatchID int64  `json:"dispatchId"`
	Op         string `json:"op"`
	Artifact   string `json:"artifact"`
	Size       int64  `json:"size,omitempty"`
	File       string `json:"file,omitempty"`
	RunID      int64  `json:"runId,omitempty"`
}

// PresignResponse carries a URL valid for one object, one method and 15 minutes. SHA256 and Size
// are the stored artifact's, for get. ContentType, set for the put of one file, is the
// Content-Type header the upload must send, because the URL is signed with it.
type PresignResponse struct {
	URL         string `json:"url"`
	SHA256      string `json:"sha256,omitempty"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// PresignConflict is the error body of a put presign for a name the run already holds:
// CommittedBy is the dispatch that published it and CommittedSHA256 the archive it committed, so
// a retried step can tell its own commit of the same bytes.
type PresignConflict struct {
	ErrorBody
	CommittedBy     int64  `json:"committedBy"`
	CommittedSHA256 string `json:"committedSha256"`
}

// CommitRequest is the body of POST /artifacts/commit. File is the same as in the put it commits.
// Properties is a JSON object whose keys start with user-.
type CommitRequest struct {
	DispatchID int64           `json:"dispatchId"`
	Artifact   string          `json:"artifact"`
	SHA256     string          `json:"sha256"`
	Size       int64           `json:"size"`
	File       string          `json:"file,omitempty"`
	Properties json.RawMessage `json:"properties,omitempty"`
}

// ResolveRequest is the body of POST /artifacts/resolve: the ArtifactDownload@1 inputs that pick
// the source run, by their input names. BuildType is current, specific or a pipeline resource
// alias; Artifact "" selects every artifact of the run.
type ResolveRequest struct {
	DispatchID                    int64  `json:"dispatchId"`
	BuildType                     string `json:"buildType"`
	Project                       string `json:"project,omitempty"`
	Definition                    string `json:"definition,omitempty"`
	SpecificBuildWithTriggering   bool   `json:"specificBuildWithTriggering,omitempty"`
	BuildVersionToDownload        string `json:"buildVersionToDownload,omitempty"`
	BranchName                    string `json:"branchName,omitempty"`
	PipelineID                    string `json:"pipelineId,omitempty"`
	Tags                          string `json:"tags,omitempty"`
	AllowPartiallySucceededBuilds bool   `json:"allowPartiallySucceededBuilds,omitempty"`
	AllowFailedBuilds             bool   `json:"allowFailedBuilds,omitempty"`
	Artifact                      string `json:"artifact,omitempty"`
}

// ResolveResponse names the source run and its artifacts that are not pruned, by name.
type ResolveResponse struct {
	RunID       int64              `json:"runId"`
	BuildNumber string             `json:"buildNumber"`
	Artifacts   []ResolvedArtifact `json:"artifacts"`
}

// SecureFileRequest is the body of POST /dispatches/{id}/secure-file: the secureFile input of a
// SecureFileDownload@1 step of the job, a secure file's name or id.
type SecureFileRequest struct {
	SecureFile string `json:"secureFile"`
}

// SecureFileResponse is the answer: the file's name and content, base64 in JSON (at most 1 MiB).
type SecureFileResponse struct {
	Name    string `json:"name"`
	Content []byte `json:"content"`
}

// ResolvedArtifact is one artifact of a resolved run. File is the name of the file when the
// artifact is one file stored as it is; empty when it is a tar.gz of a folder, which is how every
// artifact published before single files was stored.
type ResolvedArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	File   string `json:"file,omitempty"`
}

// MaxCacheKey is the most bytes a cache key or a restore key prefix may have.
const MaxCacheKey = 1024

// CacheRestoreRequest is the body of POST /cache/restore: the resolved key of a PipelineCache@1
// step and its restoreKeys prefixes, in order (R12).
type CacheRestoreRequest struct {
	DispatchID  int64    `json:"dispatchId"`
	Key         string   `json:"key"`
	RestoreKeys []string `json:"restoreKeys,omitempty"`
}

// CacheRestoreResponse is the entry found: a URL valid for one GET and 15 minutes, the entry's
// key and size, and whether key itself matched. URL is empty on a miss.
type CacheRestoreResponse struct {
	URL   string `json:"url,omitempty"`
	Key   string `json:"key,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Exact bool   `json:"exact,omitempty"`
}

// CacheSaveRequest is the body of POST /cache/save and of POST /cache/commit: the key to save
// under in the run's branch scope and the archive's size (R13).
type CacheSaveRequest struct {
	DispatchID int64  `json:"dispatchId"`
	Key        string `json:"key"`
	Size       int64  `json:"size"`
}

// CacheSaveResponse carries a URL valid for one PUT of the archive and 15 minutes. URL is empty
// when the scope already holds key: the first save wins, so the agent uploads nothing.
type CacheSaveResponse struct {
	URL string `json:"url,omitempty"`
}

// Test result limits (ADR 0028, batch T2-5). The server refuses a report past a count and cuts a
// text past its length; the agent cuts and drops first, so a report it sends fits.
const (
	MaxTestFailures     = 50      // failed cases one test run carries; later ones are only counted
	MaxDispatchTestRuns = 200     // test runs and coverage summaries one dispatch stores
	MaxTestName         = 512     // bytes of a test, class, title, format, platform or configuration name
	MaxTestMessage      = 4 << 10 // bytes of a failure message
	MaxTestStack        = 8 << 10 // bytes of a stack trace
	MaxTestCount        = 1 << 30 // tests one count may hold
	MaxTestKey          = 64      // bytes of a report key
)

// TestFormats are the result file formats a test run is read from.
var TestFormats = []string{"JUnit", "NUnit", "TRX", "XUnit", "CTest"}

// TestReport is the body of POST /dispatches/{id}/tests: one test run or one coverage summary a
// task step of the job published. Key is the agent's own, unique per report: a report resent
// with its key is stored once.
type TestReport struct {
	Key      string           `json:"key"`
	StepSeq  int              `json:"stepSeq"`
	Run      *TestRun         `json:"run,omitempty"`
	Coverage *CoverageSummary `json:"coverage,omitempty"`
}

// TestRun is the totals of one test run and its first MaxTestFailures failed cases. Skipped
// counts every test that neither passed nor failed. Artifact names the artifact of the run that
// holds the result files, when the step attached them.
type TestRun struct {
	Title         string        `json:"title"`
	Format        string        `json:"format"`
	Platform      string        `json:"platform,omitempty"`
	Configuration string        `json:"configuration,omitempty"`
	Passed        int           `json:"passed"`
	Failed        int           `json:"failed"`
	Skipped       int           `json:"skipped"`
	DurationMs    int64         `json:"durationMs"`
	Artifact      string        `json:"artifact,omitempty"`
	Failures      []TestFailure `json:"failures,omitempty"`
}

// TestFailure is one failed test case.
type TestFailure struct {
	Name       string `json:"name"`
	Class      string `json:"class,omitempty"`
	Message    string `json:"message,omitempty"`
	Stack      string `json:"stack,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// CoverageSummary is the line and branch counts of the coverage reports one step read, summed,
// and the artifact of the run that holds the reports.
type CoverageSummary struct {
	Format          string `json:"format"` // Cobertura, JaCoCo, or both joined with " + "
	Files           int    `json:"files"`
	LinesCovered    int64  `json:"linesCovered"`
	LinesTotal      int64  `json:"linesTotal"`
	BranchesCovered int64  `json:"branchesCovered"`
	BranchesTotal   int64  `json:"branchesTotal"`
	Artifact        string `json:"artifact,omitempty"`
}

// windowsDevices are names Windows reserves for devices, with or without an extension.
var windowsDevices = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

// ArtifactNameError reports why name cannot name an artifact, or returns nil (R8). An artifact
// name becomes a folder on Linux and Windows agents, so it must be a valid name on both.
func ArtifactNameError(name string) error {
	switch {
	case name == "":
		return errors.New("an artifact name must not be empty")
	case len(name) > 255:
		return errors.New("an artifact name must be at most 255 bytes")
	case !utf8.ValidString(name):
		return errors.New("an artifact name must be valid UTF-8")
	case name == "." || name == "..":
		return fmt.Errorf("%q cannot name an artifact", name)
	case strings.ContainsAny(name, `\/":<>|*?`):
		return fmt.Errorf(`artifact name %q has a character that is not allowed: \ / " : < > | * ?`, name)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return fmt.Errorf("artifact name %q has a control character", name)
	case strings.HasPrefix(name, ".") || strings.HasPrefix(name, " ") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
		return fmt.Errorf("artifact name %q must not start or end with a dot or a space", name)
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	if windowsDevices[base] || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
		return fmt.Errorf("artifact name %q is a name Windows reserves for a device", name)
	}
	return nil
}
