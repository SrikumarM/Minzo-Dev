# Cloud tasks: AWS, Azure and OCI through one connection kind

Plan for building cloud CLI tasks on Minzo Dev. Two task shapes over one provider-pluggable
connection. No per-service tasks (no `S3Upload@1` equivalent) — deliberately out of scope.

Status: proposal. Nothing below is built.

---

## 1. Where we start

| Thing | State today |
|---|---|
| `connection:cloud` input type | **Already exists** in 11 shipped manifests, all marked `unsupported: cloud connections are not built yet` — 19 markers in total |
| `cloud` connection kind | Not in `connections_kind_check` (last set in `0019_ssh_connections.sql`) |
| `Auth` struct | `gitprovider/kinds.go` — token / username / password / kubeconfig / caCert / insecure / SSH. No cloud shape |
| `CheckAuth`, `authShapes` | Same file. No `cloud` arm; `default` returns `unknown connection kind` |
| `connectionEnv` | `deploy/client/internal/agent/executor/plugin.go:303`. `SCHEME` is one of token, basic, kubeconfig, none |
| `CloudCli@1` | Doc only (`docs/tasks/CloudCli.md`), tier `Cloud` in `catalog.yaml`, **no manifest**, so it is a compile error |
| Agent runners | 91 registered in `executor/tasks.go`. None cloud |
| Next migration | **0045** (`0044_artifacts_unpruned_idx.sql` is highest) |

Two consequences worth seeing before planning:

- The hard part is the **connection**, not the tasks. Every cloud task is blocked on it, and so are
  the 19 placeholders in `ComposeServices`, `DotNetCli`, `HelmRun`, `HttpRequest`, `ImageSign`,
  `InstallJava`, `K8sManifest`, `KubectlRun`, `MavenBuild`, `TestPlatformRun` and
  `ExternalJobArtifactDownload`.
- `CloudCli@1` as specced is `AzureCLI@2` with the vendor words removed. `addSpnToEnvironment`,
  `allowNoSubscriptions` and `connectionType: cloudRM` are Azure concepts wearing neutral names.
  It has not shipped, so this is the cheap moment to redesign rather than defend it later.

---

## 2. Decisions

### D1 — One `cloud` kind with a provider field, not three kinds

The manifests already say `connection:cloud` in 19 places. Three kinds (`aws`, `azure`, `oci`)
would mean rewriting all of them and teaching `InputTakes` a family relation, the way `git` already
covers four git kinds. One kind with `provider: aws | azure | oci` costs one column and matches
what is written.

The provider is stored on the connection row, never sniffed. Same reasoning as the git kinds: a
discriminator a caller can influence is a discriminator an attacker can choose.

### D2 — Cloud credentials go in a nested struct, not more flat fields on `Auth`

`Auth` is already nine flat fields serving five kinds, and `CheckAuth` is a tangle of booleans
(`k8s`, `ssh`, `token`, `basic`) proving fields are absent. Adding eight more makes every existing
arm wrong unless it is updated.

```go
// A cloud connection's (provider on the connection row decides which fields apply).
type CloudAuth struct {
    // aws: static keys, or empty with RoleARN to assume a role, or all empty to take the
    // agent's instance credentials.
    AccessKeyID     string `json:"accessKeyId,omitempty"`
    SecretAccessKey string `json:"secretAccessKey,omitempty"`
    SessionToken    string `json:"sessionToken,omitempty"`
    RoleARN         string `json:"roleArn,omitempty"`
    ExternalID      string `json:"externalId,omitempty"`

    // azure: a service principal, or empty with Federated for workload identity.
    TenantID       string `json:"tenantId,omitempty"`
    ClientID       string `json:"clientId,omitempty"`
    ClientSecret   string `json:"clientSecret,omitempty"`
    SubscriptionID string `json:"subscriptionId,omitempty"`

    // oci
    UserOCID    string `json:"userOcid,omitempty"`
    TenancyOCID string `json:"tenancyOcid,omitempty"`
    Fingerprint string `json:"fingerprint,omitempty"`
    PrivateKey  string `json:"privateKey,omitempty"`

    // any provider: no stored secret, take the identity from the agent's environment
    // (instance metadata, managed identity, instance principal).
    Ambient bool `json:"ambient,omitempty"`
}
```

`Auth` gains one field: `Cloud *CloudAuth`. Every existing `a == Auth{}` comparison keeps working
because a nil pointer is the zero value — **verify this**, `Auth` is compared by `==` in
`CheckAuth` and a pointer field keeps it comparable.

### D3 — Region is an input, not a connection field

AWS makes region a per-task input (`regionName`) falling back to `AWS_REGION` then instance
metadata. One connection is used across regions, so burying it in the connection is wrong.

Compromise: optional `defaultRegion` on the connection, overridable by a `region` input. The input
wins.

### D4 — Two task shapes, both provider-pluggable

| Task | Shape | Why |
|---|---|---|
| `CloudCommand@1` | `command` + `arguments` | Real argv, **no shell**. Safe by construction |
| `CloudCli@1` | sign in, then run a script | Multi-step work, pipes, loops |

**`command` takes the whole command path, not a single word, and there is no `subCommand`.**
AWS is two levels (`aws s3 sync`), OCI is three (`oci os object bulk-upload`), Azure is two or
three (`az webapp deployment source config`). A fixed command/subCommand pair fits AWS and breaks
the other two. `command: os object bulk-upload` splits on whitespace into argv tokens, each
validated as a safe token, and works at any depth.

`CloudCommand@1` is the one to build first and the one to recommend in docs. It spawns the CLI
directly with an argv slice, so a pipeline variable cannot inject a second command. `CloudCli@1`
must spawn a shell, so it inherits quoting problems that cannot be fully designed away.

This mirrors what AWS ships (`AWSCLI@1` and `AWSShellScript@1` as separate tasks) rather than what
Azure ships (one task with a `scriptLocation` switch).

### D5 — `CloudCli@1` loses its Azure-shaped inputs

| Drop | Replace with |
|---|---|
| `connectionType: cloudRM \| ciServer` | the connection's own `provider` and `ambient` |
| `addSpnToEnvironment` | `exposeCredentials` (boolean, same intent, true for every provider) |
| `allowNoSubscriptions` | gone — an Azure scope concern, handled by the adapter |
| `visibleCliLogin`, `keepCliSessionActive` | keep, they are provider-neutral |

### D6 — No per-service tasks

No `S3Upload@1`, `LambdaDeployFunction@1`, `CloudFormation*`. The AWS extension ships about twenty
and most add nothing over a CLI call. If one is ever justified, it will be where typed inputs beat
a command string — object ACLs, storage class, KMS key — and that is a separate decision each time.

### D7 — Every provider difference lives behind one interface

`gitprovider` switches on `kind` in **11 places** across three files. Adding a fifth git host
means finding all eleven and the compiler warns about none of them. Do not repeat that shape.

```go
type Provider interface {
    Binary() string                                   // aws | az | oci
    Env(a CloudAuth, region string) map[string]string // what the CLI reads
    SecretEnvKeys() []string                          // what the log masks
    CheckAuth(a CloudAuth) error
    Setup(dir string) (cleanup func(), err error)     // config folder, OCI key file
}

var providers = map[string]Provider{"aws": aws{}, "azure": azure{}, "oci": oci{}}
```

Adding GCP later is one new file, one registry row, one enum value in the migration and one option
in the UI — and omitting a method is a compile error.

Two rules that keep it true: **any `switch provider` outside a Provider implementation is a bug**,
greppable and enforceable in review; and `SecretEnvKeys()` lives beside the `Env()` it masks, or
the two drift and a credential reaches a build log.

The first case this earns its keep: `region` maps to `AWS_REGION` and `OCI_CLI_REGION`, but the
Azure CLI has no equivalent variable — location is per-command or a profile default. That
asymmetry belongs in `Env()`, not in the task body.

### D8 — The provider is never a YAML input

It is a column on the connection row, chosen once when the connection is made. Credentials and
provider are inseparable: an access key means nothing to `az`. If YAML could override it, a
pipeline could hand an AWS secret to the wrong binary. A connection's **name carries no meaning** —
`prod-aws` may legally be an OCI connection — so the connections list and the connection picker
must both show the provider as its own column, and a step must log which provider and binary it
resolved.

### D9 — Names in plain text, no vendor logos

Settled separately. `AWS`, `Azure`, `OCI` as plain-text labels and option values; own glyphs from
`ui/Glyph.jsx`. AWS Trademark Guidelines §13: *"Any such use should be in plain text only (no
logos)."* Task names `CloudCommand@1` / `CloudCli@1` carry no vendor name at all.

---

## 3. Milestones

Each is its own branch off `main`, committed when its tests pass. M1 is most of the work.

### M1 — The `cloud` connection kind

Migration `0045_cloud_connections.sql`:

- `ALTER TABLE connections DROP CONSTRAINT connections_kind_check, ADD CONSTRAINT ... CHECK (kind IN (…, 'cloud'))` — the 0017/0018/0019 pattern.
- `ADD COLUMN provider text` with `CHECK (provider IS NULL OR provider IN ('aws','azure','oci'))` and `CHECK ((kind = 'cloud') = (provider IS NOT NULL))`, so only a cloud row carries one and every cloud row does.
- `ADD COLUMN default_region text`.
- `SET LOCAL lock_timeout = '10s'`, house pattern.

Go:

- `CloudAuth` and `Auth.Cloud` in `gitprovider/kinds.go`.
- `CheckAuth` gains a `cloud` arm, validating **per provider**: aws needs keys, or `RoleARN`, or `Ambient`; azure needs tenant+client+secret, or `Ambient`; oci needs user+tenancy+fingerprint+key, or `Ambient`. A cloud row with no provider is a programming error, not user input — the constraint stops it.
- `authShapes["cloud"]`, phrased per provider.
- `store.Connection` gains `Provider`, `DefaultRegion`; every `Scan`/`INSERT` column list in `store/connections.go`.
- `api/connections.go`: `provider` and `defaultRegion` in the JSON both ways, validated at the boundary. **A provider cannot change after create** — it decides which auth fields mean anything.
- `InputTakes`: `connection:cloud` accepts kind `cloud` regardless of provider. Decide whether a future `connection:cloud:aws` is wanted; recommend not.

Web:

- `AUTH['cloud']` in `lib/admin.js`, `KIND_LABELS['cloud'] = 'Cloud provider'`, `KIND_NOTES`.
- A provider `Select` shown only for the cloud kind, and per-provider credential fields in `AuthFields`. This is the only real UI work.

Docs: `docs/api/rest.md` connection fields, `docs/connections` prose, `docs/security.md` credential row, `TRADEMARKS.md` if a vendor name reaches a label.

Tests: `CheckAuth` table per provider including every rejection; a migration test proving existing rows keep `provider IS NULL`; API create/edit validation; the constraint pair.

### M2 — Credentials on the agent

- `protocol.Connection` carries the cloud fields and the provider.
- `connectionEnv` gains `SCHEME: "cloud"` plus `DATA_PROVIDER`, `DATA_REGION`, and `AUTH_*` / `DATA_*` per field — **every secret field must be in the masking set**, which is the whole risk of this milestone. A field added to `CloudAuth` later and forgotten here leaks into logs.
- A `cloudEnv(provider, auth, region)` helper mapping to what each CLI reads: `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_SESSION_TOKEN` / `AWS_REGION`; `AZURE_TENANT_ID` / `AZURE_CLIENT_ID` / `AZURE_CLIENT_SECRET`; `OCI_CLI_USER` / `OCI_CLI_TENANCY` / `OCI_CLI_FINGERPRINT` / `OCI_CLI_KEY_FILE`.
- OCI needs the private key **as a file**. Follow `kubectlrun.go`: temp file, path in the env, deleted when the step ends, never on the command line.
- `Ambient` means write nothing and let the CLI find the instance identity.

Tests: one per provider asserting the exact variables; a masking test asserting no secret reaches the log; a test that the OCI key file is removed on both the pass and the fail path.

### M3 — `CloudCommand@1`

- `catalog.yaml` entry, `manifests/CloudCommand.yaml`, `docs/tasks/CloudCommand.md`, runner in `executor/cloudcommand.go`.
- Inputs: `cloudConnection` (`connection:cloud`, required), `region`, `command` (required, whole path, whitespace-split), `arguments`, `workingDirectory`, `failOnStandardError`.
- The runner resolves the binary from the provider — `aws`, `az`, `oci` — and builds argv as a slice. **No shell.** `arguments` is split with a proper argv splitter, not `strings.Split` on spaces, or quoted paths break.
- Binary missing on the agent is a clear failure naming the task that installs it.

Tests: argv construction per provider; an `arguments` string with quotes and spaces; a variable containing `;` and `$(…)` proving no shell interpretation; exit code propagation; `failOnStandardError`.

### M4 — `CloudCli@1`

- Rewrite `docs/tasks/CloudCli.md` per D5 before writing code.
- `manifests/CloudCli.yaml`, runner in `executor/cloudcli.go`, reusing M2's env and M3's binary resolution.
- Private CLI config folder per step (`AWS_CONFIG_FILE`, `AZURE_CONFIG_DIR`, `OCI_CLI_CONFIG_FILE`), deleted at the end, unless `useGlobalConfig`.
- `scriptType` / `scriptLocation` / `inlineScript` / `scriptPath` / `arguments` as today; reuse the existing script plumbing in `bash_other.go` / `scripts3.go` rather than writing new.

### M5 — Follow-up, not in this plan

The 19 `unsupported: cloud connections are not built yet` markers in 11 manifests can now be
resolved. Each is its own decision about what that task does with a cloud connection. Do not
batch them in with the above.

---

## 4. Examples the plan has to produce

```yaml
# command style — argv, no shell. The recommended form.
steps:
  - task: CloudCommand@1
    displayName: Sync the bundle
    inputs:
      cloudConnection: prod-aws
      region: ap-southeast-1
      command: s3 sync
      arguments: ./dist s3://ibe-web-prod --delete
      failOnStandardError: true

  - task: CloudCommand@1
    displayName: Deploy the web app
    inputs:
      cloudConnection: prod-azure
      command: webapp deploy
      arguments: --resource-group rg-prod --name ibe-web --src-path ./dist/app.zip

  - task: CloudCommand@1
    displayName: Upload to object storage
    inputs:
      cloudConnection: prod-oci
      command: os object bulk-upload
      arguments: --bucket-name ibe-web-prod --src-dir ./dist
```

```yaml
# script style — when one command is not enough.
steps:
  - task: CloudCli@1
    displayName: Provision
    inputs:
      cloudConnection: prod-aws
      region: ap-southeast-1
      scriptType: bash
      scriptLocation: scriptPath
      scriptPath: deploy/provision.sh
      arguments: --env prod
      exposeCredentials: true
      failOnStandardError: true
```

The YAML is identical across providers but for the connection. Only authentication is abstracted —
the commands are still each vendor's own, and always will be, because `az webapp deploy` has no AWS
equivalent.

---

## 5. Risks

1. **A forgotten secret field leaks into logs.** `connectionEnv`'s masking set is maintained by hand. Adding a `CloudAuth` field without adding it there puts a credential in build output, and build logs are widely readable. Mitigation: a test that reflects over `CloudAuth` and fails when a field is not classified secret or non-secret.
2. **`Auth` comparability.** `CheckAuth` uses `a == Auth{}`. Adding `Cloud *CloudAuth` keeps that compiling but changes its meaning — two connections with equal cloud values compare unequal. Audit every `==` on `Auth` before merging.
3. **`arguments` as one string.** Splitting it wrongly is the likeliest real bug. Use a tested splitter honouring quotes; never hand the string to a shell.
4. **The CLI is a prerequisite.** Pipelines fail on an agent without it. Needs a clear error and install tasks beside `InstallHelm` / `InstallKubectl`. Do not bundle the binaries — invoking creates no licence obligation, redistributing does, and neither `license_test.go` nor `npm_license_test.go` would catch a CLI baked into an image.
5. **OCI is the thinnest.** No vendor-published task library to learn from, unlike AWS and Azure. Budget more time and test against a real tenancy.
6. **Ambient credentials are easy to get wrong.** An `Ambient` connection on an agent with no instance identity fails at runtime with a vendor error nobody can read. Detect and say so plainly.

---

## 6. Verification

Per milestone, from `deploy/server`:

```sh
scripts/testdb.sh start
scripts/dev.sh go test ./...
scripts/dev.sh go vet ./...
gofmt -l .
scripts/web.sh build
docker run --rm -v "$PWD/web":/web -w /web node:24.21.0-trixie-slim node --test 'src/lib/*.test.js'
```

From `deploy/client`: `go test ./internal/agent/...`.

Gates that will bite: `TestNoBannedNames` (no vendor CI brand), `TestSPDXHeaders`, the
catalogue-versus-docs test, and the manifest-versus-doc rule stated at the top of every manifest
(*"Written from docs/tasks/X.md. Keep the two in step."*).

End to end, in the local stack: create one connection per provider, run `CloudCommand@1` against
each, confirm no credential appears in the job log, and confirm temp files are gone after both a
passing and a failing step.
