# ADR 0028: Later-tier tasks ship by manifest, in batches that share their infrastructure, and repository pickers read every repository at once

> Status: Accepted. Builds on [ADR 0020](0020-tier1-tasks-connections-cache-and-server-http.md) (the Tier 1 task catalogue, task connections) and the tiers in [tasks/README.md](../tasks/README.md). It amends the rule that only T1 tasks have a manifest.

**Status:** Accepted (2026-10-28)

This record answers two requests: build the Tier 2 and Tier 3 tasks one by one after v1, with the behaviour of the reference task catalogue (its source, MIT-licensed, is read for behaviour only; names stay vendor-neutral); and let the New pipeline wizard and the Templates Sync dialog list every repository of a connection without **Load more**.

## Context

- `internal/server/tasks` gave a manifest only to T1 tasks: a manifest on any other tier failed the load, and every non-T1 task was "task not implemented yet". Shipping one T2 task meant moving it to T1, which would erase the tier the docs plan by.
- The 24 T2 tasks are not independent. Seven installers need one tool-cache layout. Four feed tasks and the push or restore modes of the CLI tasks need a `package-feed` connection kind, which does not exist. Four tasks publish test results or coverage, and the server has nowhere to keep them.
- The repository list call pages 25 or 50 at a time. On a host with many projects, a user clicked **Load more** several times to reach one repository. The Sync dialog read only the first 50 repositories.

## Decision

**A task ships when it has a manifest.** `Load` accepts a manifest for a task of any tier. Every T1 task must have one. `Resolve` and `List` use `Task.Ships()` (a manifest is loaded). The tier stays as the planning bucket of the docs. A shipped task's page says "implemented after v1" in its Status line, and the README lists what was built after v1.

**Tier 2 goes in batches, in this order:**

| Batch | Tasks | Shared work |
|---|---|---|
| T2-1 | BuildArtifactPublish, BuildArtifactDownload, FileDecrypt | None: older input sets over the artifact code, and an `openssl enc` reader in Go |
| T2-2 | InstallGo, InstallNode, InstallPython, InstallJava, InstallDotNet, InstallNuGet, InstallTestPlatform | A tool cache, `<Agent.ToolsDirectory>/<tool>/<version>/<arch>/` with a `<arch>.complete` marker written last. A folder without its marker is removed and fetched again. Downloads come from the upstream URLs on each page until the externals mirror exists (TD-101) |
| T2-3 | GoCli, DotNetCli (build, test, run, publish, custom), MavenBuild, GradleBuild, MsBuildRun, SolutionBuild | Thin CLI wrappers. `capabilities.go` adds `maven`, `msbuild`, `visualstudio` and `testplatform`, so the automatic demands can be met. Test publishing warns and skips until T2-5 |
| T2-4 | NpmCli, NpmFeedAuth, NuGetCli, NuGetFeedAuth, DotNetCli restore and push | A `package-feed` connection kind (URL plus token, or user name plus password) delivered like `registry`. Credentials go into a temporary config file that is deleted at the end of the step or job, never into the user's own file |
| T2-5 | TestResultsPublish, CoveragePublish, TestPlatformRun | A test-results store. The agent parses JUnit, NUnit, TRX, xUnit and CTest and sends summaries and failed cases. The server keeps them per job and shows a **Tests** tab on the run page. Coverage keeps the summary and a report artifact |
| T2-6 | SqlDacpacDeploy | None: a Windows wrapper over `SqlPackage` and `Invoke-Sqlcmd` |

Tier 3 follows, in the same way: tasks without platform work first (CmdScript, ShScript, CMakeBuild, AntBuild, GruntRun, GulpRun, CurlUpload, FtpTransfer, SshKeySetup, ImageBuild, KubectlRun, HelmRun, K8sManifest, MySqlScriptRun, ManualPause), then the ones that need a git-host API (PullRequestComment, GitReleaseManage, ReleaseAssetDownload), then those that need a new connection kind or service. Each batch gets its own plan and ADR addendum when it adds platform work.

**Every repository at once.** `GET /api/connections/{id}/repositories?all=true` reads every host page in one request (host pages of 100, at most 20; `ms-git-repos` answers in one call), counts once against the per-user limit, and returns `truncated` past 2000. The wizard loads the list when the step opens, groups it by project in folders and filters it in the browser. The Sync dialog picks a project, then a repository. When the list is cut, the wizard offers the typed path and the Sync dialog shows the typed field.

## Options considered

| Option | For | Against |
|---|---|---|
| Move each built task to T1 | No code change | The tier column stops saying when a task was planned; T1 means "v1" in the docs |
| A `shipped:` flag in `catalog.yaml` | Explicit | Two facts that must agree: a manifest without the flag, or the flag without a manifest |
| **A manifest means shipped** | One fact; the load already checks it | A stray manifest ships a task. The agent has no runner for it, so the step fails, and the tests list every shipped task |
| Server-side search for repositories | Scales past 2000 | Each host searches differently (TD-131); a browser filter over one list is instant |

## Consequences

- One task at a time can ship with its manifest, its runner, its page and its tests, without touching other tiers.
- `GET /api/tasks` and the Guide's "available" mark grow with every task that ships. Tests count 20 T1 tasks plus those shipped since.
- The wizard and the Sync dialog make one host request burst per connection, up to 20 calls on GitHub or GitLab, instead of one per click.
- TD-147 (2000 repositories) and TD-148 (FileDecrypt key derivation) are new.

## Action items

1. [x] T2-1: BuildArtifactPublish, BuildArtifactDownload, FileDecrypt.
2. [x] T2-2: the tool cache and the installers.
3. [x] T2-3: CLI wrappers and capability detection.
4. [x] T2-4: the `package-feed` connection kind and the feed tasks.
5. [x] T2-5: the test-results store, the Tests tab and its tasks.
6. [x] T2-6: SqlDacpacDeploy.
7. [x] Tier 3, in the order above. T3-1 is built: the tasks without platform work, CmdScript,
   ShScript, CMakeBuild, AntBuild, GruntRun, GulpRun, CurlUpload, FtpTransfer, SshKeySetup,
   MySqlScriptRun and ManualPause. ImageBuild, KubectlRun, HelmRun and K8sManifest move to T3-2
   with the Docker, Helm and kubectl installers. T3-2 (those, ImageStructureTest and InstallRuby,
   over a new `kubernetes` connection kind) and T3-3 (the Maven, Gradle, pip, twine and Cargo
   feed logins and PodInstall) are built, and so is T3-4 (the git-host API tasks, see the
   addendum below), and T3-5 (the file-share, signing, code-quality and external CI server
   tasks, over the `generic` connection kind). Batch macOS built the three Apple tasks, XcodeBuild,
   InstallSigningCertificate and InstallProvisioningProfile, which are not yet run on a real Mac
   ([TD-212](../tech-debt.md#register)). The Gated tier is built too (see its
   addendum); the Cloud and Svc tiers are not planned for now.

## Addendum: how the batches were built (2026-10-28)

**Downloads (T2-2).** The installers download from the upstream sites, as the reference tool
library does, with these differences: a 4xx answer other than 408 and 429 is not tried again;
a body that does not match its `Content-Length` fails the attempt instead of warning; Go,
Node.js and .NET downloads are checked against their published sha256 or sha512 (a missing
checksum file is a warning); URLs are logged without their query; and the agent extracts
archives itself, entry by entry, instead of calling `tar`, `unzip` or 7-Zip. Proxy and
certificates come from the service's environment and the operating system's store
([agents.md](../agents.md#tool-cache)).

**Tools on PATH (T2-3).** The CLI tasks look tools up on the step's `PATH`, not the agent's, so
a tool an earlier installer step put there is found. Tool settings such as `JAVA_HOME` and
`MAVEN_OPTS` apply to the tool's process only.

**package-feed (T2-4).** A connection of URL plus token, or user name plus password,
delivered to the agent like `registry`; migration 0017 allows the kind. Every feed input of
the feed tasks takes one, so the reference's internal and external feed modes are one mode. A
connection input may name several connections separated by commas, so connection names may no
longer hold a comma. npm credentials go into a temporary user config in
`Agent.TempDirectory` passed through `NPM_CONFIG_USERCONFIG`; NuGet credentials go into
NuGet's `NuGetPackageSourceCredentials_<source>` environment variables, never a file. The
FeedAuth tasks keep them for the rest of the job, masked ([security.md](../security.md)).

**Test results (T2-5).** The agent parses JUnit, NUnit, TRX, xUnit and CTest, and Cobertura and
JaCoCo for coverage, and posts each test run's totals with at most 50 failed cases to
`POST /api/agent/v1/dispatches/{id}/tests`, under a random key so a resend is stored once
(migration 0016). The web reads `GET /api/runs/{id}/tests` and, per test run, its failed cases.
Results are deleted with the dispatch's logs. The result and coverage files themselves are
kept as run artifacts.

## Addendum: T3-2 kubernetes connections (2026-10-28)

Batch T3-2 adds platform work for `KubectlRun@1`, `HelmRun@1` and `K8sManifest@1`: they need a
cluster's credentials, and no connection kind held them.

**Kind.** A `kubernetes` connection, which migration 0018 allows. Its URL is the API server. Its
auth takes one of two shapes: `{"kubeconfig": "…"}`, a whole kubeconfig whose current context
the tools use as it is; or `{"token": "…"}` with an optional PEM `caCert` or `insecure: true`,
never both, from which the agent builds a kubeconfig. The kubeconfig shape covers client
certificates, exec plugins and several contexts without the server parsing the file; the token
shape covers a service account without a file. Every other kind refuses the three new auth
fields. The connection test answers `tested: false`, as for the other kinds without a
repository list.

**Delivery.** As for `registry` and `package-feed`: the dispatch records the names and kinds,
and the claim opens the auth into its answer only. Both masking passes hide the token and the
values of a kubeconfig's credential keys (`token`, `client-key-data`, `password`, `id-token`,
`refresh-token`, `client-secret`), not the whole file, whose every line would otherwise be
masked wherever it appears.

**On the agent.** The tasks write the connection to a kubeconfig in `Agent.TempDirectory`,
readable by the agent's user only, pass it in `KUBECONFIG`, never on the command line, and
delete it when the step ends; `KubectlRun@1`'s `login` keeps it for the rest of the job. They run
the `kubectl` and `helm` on the step's `PATH`, which `InstallKubectl@1` and `InstallHelm@1` fill,
and download nothing. A pull secret's registry login goes through a temporary docker config
file that `kubectl create secret generic --type=kubernetes.io/dockerconfigjson` reads.
`K8sManifest@1` reads manifests through `kubectl create --dry-run=client -o json` to swap images
and add pull secrets, so the agent links no YAML library.

**Not built.** Every `connection:cloud` input and the Cloud connection types are compile errors
that say "cloud connections are not built yet" ([TD-179](../tech-debt.md#register)), as are
`K8sManifest@1`'s canary strategy and its `promote` and `reject` actions
([TD-180](../tech-debt.md#register)) and the Helm 2 (Tiller) inputs of `HelmRun@1`.

**Proof.** The real kubectl 1.31 and Helm 3.16 ran the three tasks against a k3s 1.31 API server
through a kubeconfig connection, a token connection with its CA certificate, and a token
connection with `insecure`: apply, secrets and ConfigMaps, a deploy with an image swap, a pull
secret and the rollout wait, scale, patch, delete, and Helm install, upgrade, list, package and
uninstall of a local chart, and a chart baked and then deployed.

## Addendum: T3-4 git connections in task inputs (2026-10-29)

Batch T3-4 adds platform work for `PullRequestComment@1`, `GitReleaseManage@1` and
`ReleaseAssetDownload@1`: they call the git host's API, so the job needs a git token, and until
now the claim delivered no git connection.

**Input type.** A manifest input of type `connection:git` names a connection of a git kind
with a host API: `github`, `gitlab` or `ms-git-repos`. The compiler, the job start and the claim
all accept those kinds for it and refuse `generic-git`, which has no API, and still refuse a
git connection for an input of any other type.

**Delivery.** As for `registry` and `kubernetes`: the dispatch records the name with kind `git`,
and the claim opens the connection's auth into its answer only, with the connection's real kind
and URL, so the task knows which host API to call.

**Why it is safe.** Only a connection that neither polls nor reports status is delivered. The
compiler refuses any other, the scheduler checks again when the job starts, and the claim checks
a third time, because the connection can change between job start and claim; a refusal at claim
fails the dispatch with `ConnectionMissing`. The token that forges `ci/<statusName>` or reads
every pull request for polling therefore never reaches a step, as
[git-hosts.md](../git-hosts.md#71-tokens) requires. A run from a fork receives no connections at
all. Checkout itself still fetches through the job-token proxy only (ADR 0002).
The tasks call the host API from the agent with that token, and docs/git-hosts.md section 7.1
lists the scopes each task needs per host. The agent sends the token only to the connection's
own scheme and host, on GitLab only to the repository's project paths, and drops it on a
redirect that changes the scheme or the host, so a release link cannot carry it elsewhere.

## Addendum: Gated: remote-login tasks and the ssh connection kind (2026-10-29)

Batch Gated ships the six tasks that log in from the agent to another machine: `SshCommand@1`,
`SshFileCopy@1`, `RemotePowerShell@1`, `RemoteWindowsFileCopy@1`, `IISRemoteDeploy@1` and
`SqlRemoteDacpacDeploy@1`. They break the pull model of ADR 0001 on purpose, so they need a switch
and, for SSH, a place for the target's credentials.

**The switch.** `MZ_ALLOW_REMOTE_LOGIN_TASKS`, a server setting that is `false` by default. While
it is off, the task catalogue refuses to resolve a task of tier Gated, so every compile (run
creation, the wizard's and editor's pipeline check) fails the step with "task 'SshCommand@1' logs in
to another machine; an admin must set MZ_ALLOW_REMOTE_LOGIN_TASKS=true". The scheduler checks
again when a job or deployment starts, beside the connection re-check, and fails it with the same
text: a run compiled while the setting was on must not run after a restart turned it off. The
setting is read once at start, so each replica must have the same value. The tasks still appear
in the task list; their pages say they need the setting.

**Kind.** An `ssh` connection, which migration 0019 allows. Its URL is `ssh://<host>` or
`ssh://<host>:<port>` (port 22 by default) and nothing else; a host that starts with `-` is
refused, so it can never reach the ssh command line as an option. Its auth is
`{"username", "privateKey", "passphrase"?}` or `{"username", "password"}`, not both, each with
optional `knownHosts`, one or more `known_hosts` lines. Every other kind refuses the three new auth
fields. The connection test answers `tested: false`, as for the other kinds without a repository
list. WinRM gets no connection kind: its tasks take a user name and password as step inputs,
which the agent passes to PowerShell through the environment.

**Delivery.** As for `registry` and `kubernetes`: the dispatch records the name with kind `ssh`
for a `connection:ssh` input, and the claim opens the auth into its answer only. Both masking
passes hide the private key (each of its lines too), the passphrase and the password; the
`knownHosts` lines are not secret.

**On the agent.** The SSH tasks run the OpenSSH client on the step's `PATH`, never a Go SSH
library, write the key to a file readable by the agent's user only in `Agent.TempDirectory`, and
delete it when the step ends. With `knownHosts` the host key is pinned; without it the first key
seen is accepted and the step writes a warning. The task pages give the details.
