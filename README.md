<img src="docs/assets/logo.svg" width="64" alt="">

# Minzo Dev

**Self-hosted CI/CD that your build and deployment machines pull work from — no inbound ports and no
stored SSH keys or WinRM passwords on your targets.** Published under Apache-2.0.

Minzo Dev receives git webhooks, compiles YAML pipelines, enforces access control and approval
gates, schedules work across pull-based agents, keeps immutable build artifacts, and ships a web UI.
Pipelines use the stage / job / step / deployment YAML style many teams already know — the same
keywords, templates, expressions and deployment strategies — implemented independently under
vendor-neutral names ([docs/TRADEMARKS.md](docs/TRADEMARKS.md)).

## What it is

| Part | What it does |
|---|---|
| `minzo-server` (Go) | Receives git webhooks, compiles YAML pipelines, enforces access control and approval gates, schedules work, stores state in PostgreSQL and artifacts in S3-compatible storage. Serves the web UI. |
| `minzo-client` (Go) | Runs on build machines and deployment targets (Linux, Windows and macOS). Pulls jobs from the server over outbound HTTPS, runs the steps, streams logs back. |
| `minzo-migrate` (Go) | One-time converter for existing pipeline YAML. See [docs/migration/README.md](docs/migration/README.md). |

The binaries are `minzo-server`, `minzo-client` and `minzo-migrate`; the Go module path is
`minzo.dev/minzo`.

## Why

| Problem | How the platform addresses it |
|---|---|
| Deploy tools that push into servers need stored SSH keys or WinRM passwords. | Agents **pull** work over outbound HTTPS. Targets open no inbound ports, and the server stores no credentials for them. |
| Pipeline logic copied into every app repo drifts. | App repos stay thin and `extends` a central template repo through `resources.repositories`, pinned to a tag or SHA. Scripts (`.ps1`/`.sh`) live in git. |
| A YAML edit can remove a production gate. | Approvals, branch control, required templates and locks are configured on the **environment**, never in YAML. |
| Fleet deploys break everything at once. | `rolling` deployments with `maxParallel` as a count or a percentage. Rolling halts on the first failed batch and runs the `on.failure` rollback hook. |
| Rebuilding to roll back gives a different binary. | Artifacts are immutable. A redeploy of a historic run never builds or checks out app source; it deploys the stored package. |

## Features

- **Pull agents with auto-registration.** An agent boots from cloud-init or PowerShell user-data,
  registers with a pre-shared registration token, joins a named pool, and can join an
  environment as a `virtualMachine` resource with tags. See [docs/agents.md](docs/agents.md).
- **Pipelines as code.** Full YAML language: stages, jobs, deployment jobs, templates with typed
  parameters, `extends`, `${{ }}` / `$[ ]` / `$(x)` expressions, matrix and parallel jobs,
  output variables. See [docs/yaml-reference.md](docs/yaml-reference.md) and
  [docs/expressions.md](docs/expressions.md).
- **Deployment strategies.** `runOnce` (all targets at once) and `rolling` with
  `maxParallel: N` or `"x%"`, lifecycle hooks (`preDeploy`, `deploy`, `routeTraffic`,
  `postRouteTraffic`, `on.failure`, `on.success`). See
  [docs/deployment-strategies.md](docs/deployment-strategies.md).
- **Production gate.** An approval check holds the stage in **Pending Approval** until a Release
  Manager or Admin approves it from the run page. Self-approval is blocked by default. See
  [docs/environments-and-approvals.md](docs/environments-and-approvals.md).
- **RBAC.** Roles that admins define from a fixed permission catalogue, each grant scoped to all items
  or to the user's own, held globally or per project. See
  [docs/rbac.md](docs/rbac.md).
- **Immutable artifacts and redeploy.** Artifacts go to S3-compatible storage through presigned
  URLs; the database row is insert-only. Redeploy runs are flagged `isRedeploy`. See
  [docs/artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md).
- **Git hosts.** GitHub, GitLab, `ms-git-repos` and generic git, chosen per service connection.
  Git credentials stay on the server; agents fetch through a job-token proxy.
- **Container jobs** on Linux agents: `container`, `services`, `resources.containers`, step
  `target`. See [docs/agents.md](docs/agents.md#container-jobs).
- **Native task catalogue**, plus a plugin SDK for Node, PowerShell and native processes. See
  [docs/tasks/README.md](docs/tasks/README.md) and [docs/plugin-sdk.md](docs/plugin-sdk.md).
- **Database backups.** Scheduled, encrypted (public/private key) PostgreSQL backups to an S3
  bucket or a local folder on the server's host, configured in the website, with restore into a fresh container or a running server.
  See [Database backup and restore](#database-backup-and-restore).
- **Single sign-on and two-step sign-in.** OIDC providers (Entra ID, Keycloak, Okta, Google) with
  group-to-role mapping, and authenticator-app codes for local accounts. See
  [Sign-in: SSO and two-step](#sign-in-sso-and-two-step).
- **Built-in Guide, notifications, retention and audit.** Task docs in the app, email, chat
  (Slack, Teams, Discord, Google Chat, Telegram) and webhook notifications, also personal ones for the runs you queue, per-project retention, and a tamper-evident audit log with CSV export.
- **Safety.** Heartbeat watchdog fails stale jobs, secrets are masked on the agent and again on
  the server, and `on.failure` hooks roll back. See [docs/security.md](docs/security.md).

## 5-minute quick start

The steps below use the web UI; every step has an API equivalent ([docs/api/rest.md](docs/api/rest.md)).

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `minzo-server`):

The stack needs a TLS certificate in `deploy/server/tls/server.crt` and
`deploy/server/tls/server.key` (the folder is gitignored). How to make one, and the file owner
the server needs, is in [Make the TLS certificate](#1-make-the-tls-certificate):

```sh
git clone <repository-url> minzo
cd minzo/deploy/server
mkdir -p tls   # then copy server.crt and server.key into it
./setup.sh https://localhost:8443   # writes .env with random secrets and starts the stack
```

**2. Create the first admin.** `setup.sh` prints a **setup token** once, at the end. Open
`https://localhost:8443/signup` (the default `MZ_LISTEN` is `:8443`), paste the token, and choose the
first administrator's name, email and password. Lost the token, or need it again? See
[Deploy the server](#4-create-the-first-admin).

**3. Create a registration token.** In the UI, open **Tokens**, create a token with
**Auto-create** and the new pool `linux-docker-builds`, and copy it. The token (`mz_…`) is shown once. The API
equivalent is `POST /api/regtokens` (see [docs/api/rest.md](docs/api/rest.md)).

**4. Register an agent** on a Linux machine with git 2.31 or later. The machine must trust the
server's certificate (add it to the system trust store if it is self-signed):

```sh
sudo curl -fsSL https://localhost:8443/download/minzo-client-linux-amd64 -o /usr/local/bin/minzo-client
sudo chmod 0755 /usr/local/bin/minzo-client
sudo minzo-client configure --url https://localhost:8443 --token mz_xxx --pool linux-docker-builds --name dev-01
sudo minzo-client run     # foreground; use "minzo-client service install" for a service
```

The agent appears as **online** under **Pools and agents** within one heartbeat (10 s).

For a permanent service — and to run **several agents on one machine** — use the install script
instead of the manual steps, from the folder you want the agent in ([ADR 0066](docs/adr/0066-multi-agent-per-server.md)):

```sh
# download install-agent.sh from the server (or the GitHub release), then, from its folder:
sudo ./install-agent.sh https://localhost:8443 mz_xxx linux-docker-builds [agent-name]
# or run it with no arguments on a terminal and it prompts for each value (token hidden)
```

```powershell
.\install-agent.ps1 -Url https://localhost:8443 -Token mz_xxx -Pool windows   # or no params to be prompted
```

It installs self-contained: the binary, `_work` and the config all live in that folder, and the
service is named `minzo.<pool>.<name>`. Put the script in another folder for another agent. On Linux
and macOS it runs as the installing user, the way the Azure agent does. Full detail, including the
default single-agent fleet install, is in
[docs/agents.md](docs/agents.md#self-contained-install-several-agents-on-one-host).

> The agent refuses `http://` URLs unless configured with `--insecure-dev`, which is for local
> development only.

**5. Add a pipeline.**

1. Under **Projects**, create a project, and select it.
2. Under **Connections**, add a git connection (`github`, `gitlab`, `ms-git-repos` or
   `generic-git`) with its credentials and webhook secret.
3. Under **Pipelines**, create a pipeline that points at your repo. The YAML path defaults to
   `pipeline.yml`.
4. On the git host, add the webhook URL `https://<public-url>/api/hooks/<connectionId>` with the
   same secret.

**6. Push.** Commit this file as `pipeline.yml` (it is
[examples/hello-world/pipeline.yml](examples/hello-world/pipeline.yml)):

```yaml
trigger: [ main ]

pool: linux-docker-builds

steps:
  - checkout: self
  - script: echo "Hello from $(Agent.Name) building $(Build.SourceBranchName) @ $(Build.SourceVersion)"
    displayName: Say hello
```

```sh
git add pipeline.yml && git commit -m "Add pipeline" && git push
```

The push fires the webhook, the server compiles the pipeline, and the agent claims the job.
Watch the live log on the run page.

Next steps: a production deployment with a rolling strategy and an approval gate is in
[examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) and
[examples/templates-repo/](examples/templates-repo/). Environment checks are described in
[docs/environments-and-approvals.md](docs/environments-and-approvals.md).

## Deploy the server

Everything below runs on the server host, in `deploy/server`, with Docker and Compose v2. Deploy in
order: choose what runs, make the TLS certificate, start the stack, then get the first admin
password.

### 1. Choose what runs: COMPOSE_PROFILES

One `docker-compose.yml` serves every deployment. `COMPOSE_PROFILES` in `.env` decides which
built-in services run; leave a profile out to point at an external service instead. The four
combinations:

| `COMPOSE_PROFILES` | Database | Object store |
|---|---|---|
| `local-db,local-s3` | built-in PostgreSQL | built-in SeaweedFS |
| `local-db` | built-in PostgreSQL | external S3 (AWS, OCI, …) |
| `local-s3` | external PostgreSQL | built-in SeaweedFS |
| *(empty)* | external PostgreSQL | external S3 |

`setup.sh` sets this for you from the environment: `local-db` unless `MZ_DATABASE_URL` already
names an external database, plus `local-s3` when `MZ_S3_ENDPOINT=http://objects:8333`. So the
default `./setup.sh <url>` (step 3) runs everything on one host (`local-db,local-s3`).

**Database.** `MZ_DATABASE_URL` is always required. A built-in database (`local-db`) reaches the
container at `postgres:5432` with `sslmode=disable`, and the `ci` user and `POSTGRES_PASSWORD` must
match the URL. For external or managed PostgreSQL (Amazon RDS, Azure Database for PostgreSQL, Cloud
SQL, OCI, or your own server), drop `local-db`, create an empty PostgreSQL 16+ database owned by its
user, and set `MZ_DATABASE_URL=postgres://ci:<password>@<db-host>:5432/ci?sslmode=require`.
URL-encode special characters in the password (`@` is `%40`). For `sslmode=verify-full` with a
provider CA, put its bundle at `./tls/db-ca.pem` and add `&sslrootcert=/etc/minzo/tls/db-ca.pem`.
Connect directly or through session pooling; transaction pooling breaks the server.

**Object store.** With `local-s3` the built-in SeaweedFS store runs and `objects-init` creates the
bucket; set `MZ_S3_ENDPOINT=http://objects:8333`, `MZ_S3_PUBLIC_ENDPOINT` to the host agents dial,
`MZ_S3_ACCESS_KEY=ci` and `MZ_S3_SECRET`. Without `local-s3`, point `MZ_S3_ENDPOINT`/`MZ_S3_BUCKET`
at AWS S3 or OCI Object Storage; create the bucket first. See [.env.template](deploy/server/.env.template).

### 2. Make the TLS certificate

The server only serves HTTPS (or plain HTTP behind a reverse proxy that does TLS, with
`./setup.sh <url> --no-tls`). It reads two PEM files from `deploy/server/tls/`, a folder git
ignores: `server.crt` (the certificate, with any intermediate certificates after it) and
`server.key` (its private key).

**Option A: a certificate from your company CA (recommended).** Ask for a certificate whose
Subject Alternative Names list every name and IP people and agents use, for example
`ci.example.internal` and `10.91.1.104`. Save the certificate chain as `tls/server.crt` and the
key as `tls/server.key`. Agents and browsers already trust the company CA.

**Option B: a self-signed certificate** for a test server or until Option A is ready:

```sh
cd deploy/server
mkdir -p tls
openssl req -x509 -newkey rsa:3072 -sha256 -days 825 -nodes \
  -keyout tls/server.key -out tls/server.crt \
  -subj "/CN=ci.example.internal" \
  -addext "subjectAltName=DNS:ci.example.internal,DNS:localhost,IP:10.91.1.104,IP:127.0.0.1" \
  -addext "keyUsage=digitalSignature,keyEncipherment" \
  -addext "extendedKeyUsage=serverAuth"
```

Replace the names and IPs with your own: a name or IP missing from `subjectAltName` gives a
certificate error when it is used. Browsers warn about a self-signed certificate, and every agent
machine must trust it, because agents refuse a certificate they cannot check:

```sh
# Linux agent (Debian/Ubuntu)
sudo cp server.crt /usr/local/share/ca-certificates/minzo.crt && sudo update-ca-certificates
# Linux agent (RHEL/Rocky/Alma)
sudo cp server.crt /etc/pki/ca-trust/source/anchors/minzo.crt && sudo update-ca-trust
```

```powershell
# Windows agent, as Administrator
Import-Certificate -FilePath .\server.crt -CertStoreLocation Cert:\LocalMachine\Root
```

**Let the server read the key.** The server runs as user `65532` inside the container, so the key
must be readable by that user, and by no one else:

```sh
sudo chown 65532:65532 tls/server.key tls/server.crt
sudo chmod 600 tls/server.key
sudo chmod 644 tls/server.crt
```

Without this, the server stops at start with
`open /etc/minzo/tls/server.key: permission denied`.

**Renewing.** Replace both files (keep the owner and modes above), then restart the server:
`docker compose restart server`. Check what the server presents with:

```sh
openssl s_client -connect ci.example.internal:8443 -servername ci.example.internal </dev/null 2>/dev/null \
  | openssl x509 -noout -subject -ext subjectAltName -enddate
```

**TLS settings in `.env`.** Set `MZ_TLS_CERT`/`MZ_TLS_KEY` to the two files in `./tls`, or leave
both empty behind a TLS-terminating proxy (nginx, a managed/GoDaddy certificate). `./tls` is always
mounted, so it also carries the database CA as `./tls/db-ca.pem` when the URL needs it (step 1).

### 3. Start the stack

The quickest path writes `.env` with random secrets and starts everything:

```sh
cd deploy/server
./setup.sh https://ci.example.internal:8443
```

Add `--no-tls` to run plain HTTP behind a reverse proxy. `setup.sh` builds and starts the stack,
waits for the server, then prints the first-run setup token (step 4).

**By hand, or with an existing `.env`.** `setup.sh` writes `.env` only when none exists, so an
existing `.env` must already carry `COMPOSE_PROFILES` **and** `MZ_DATABASE_URL` (step 1), or the
build fails with `required variable MZ_DATABASE_URL is missing a value`. Set them and the matching
settings, then build and start. Built-in database, external S3, for example:

```sh
# .env
COMPOSE_PROFILES=local-db
MZ_DATABASE_URL=postgres://ci:<password>@postgres:5432/ci?sslmode=disable
POSTGRES_PASSWORD=<password>    # must match the password in MZ_DATABASE_URL
```

```sh
docker compose up -d --build
```

### 4. Create the first admin

An install with nobody in it prints a **setup token** when the server starts, and `/signup` turns
that token into the first global Admin. `setup.sh` prints the token as its last line; a stack you
started by hand logs it:

```
level=INFO msg="first-run setup token: mzt_… - open /signup to create the first administrator"
```

Open `<your URL>/signup`, paste the token, and fill in the username, email, display name and
password you want. You are signed in straight away: there is no one-time password to replace.

Scrolled past it, or the log is not to hand? The token is also in `setup-token` in the server's
`MZ_STATE_DIR`, and either of these prints it:

```sh
docker compose exec server /minzo-server setup-token            # the current token
docker compose exec server /minzo-server setup-token --rotate   # a new one, when the old is gone or expired
```

Use `exec`, not `run`: the file is inside the running server's container, and `run` would start a
second one that cannot see it.

The token lasts 24 hours and works once. From the first claim on, `/signup` and the setup routes
answer `404`, and `setup-token` refuses: use step 5 to recover an install instead.

**Without a browser** - an unattended install, or a server the browser cannot reach yet - make the
admin on the host as before:

```sh
docker compose run --rm server bootstrap-admin --username admin
```

It prints a one-time password, which the server makes you replace at the first sign-in, and it
refuses while an enabled global Admin exists:
`an enabled global Admin exists; sign in as that Admin, or run bootstrap-admin with --force to recover access`. Use step 5
in that case.

Then:

- Back up `.env`, above all `MZ_MASTER_KEY`: it decrypts every stored secret, and a lost key cannot
  be recovered.
- Create a named account for each person under **User management > Users**, and keep the first
  account for recovery only.

### 5. Reset a forgotten password

**One user, while an admin can still sign in:** **User management > Users**, open the user,
**Reset password**. The screen shows a new one-time password once; give it to the user, who must
choose a new one at the next sign-in. The same screen resets a user's two-step sign-in.

**Every admin is locked out (forced recovery):** run on the server host:

```sh
docker compose run --rm server bootstrap-admin --username admin --force
```

It prints a new one-time password for `admin` and makes `admin` an enabled global Admin again.
It also ends all of that user's sessions and API tokens, keeps their project roles, and writes an
`auth.bootstrap_admin` audit row with `"forced": true`. Any user name works, for example
`--username alice` to recover a named admin. Only someone with Docker access on the server
host can run this, which is the point: treat that access as admin access.

A user who has two-step sign-in on and lost the phone signs in with one of their recovery codes
and resets it on **My account**, or asks an admin to reset their two-step sign-in. Forced recovery does not turn off the admin's
own two-step sign-in: reset it from another admin account, or sign in with a recovery code. When
no admin can pass two-step sign-in, recover with a new user name, which creates a fresh Admin
without it: `bootstrap-admin --username recovery --force`. Then reset the others from **Users**
and disable `recovery`.

## Build and release the agent

The server hands machines the agent binaries it was built with, but you build those binaries
yourself and choose how to distribute them: bake them into the server image, upload them in the
dashboard, or publish them as a GitHub release for people to download by hand.

### 1. Build the binaries

Run `build-agents.sh` in the Go toolchain image from `deploy/client`. `VERSION` is stamped into the
binaries and into the file names; it defaults to `1.0.1`.

```sh
cd deploy/client
docker run --rm -e VERSION=1.2.0 -v "$PWD:/src" -w /src golang:1.27 sh build-agents.sh
```

The Windows binary embeds MinGit, so a Windows agent runs `checkout` with no separate Git install;
the build downloads MinGit and verifies its SHA-256, so the build machine needs outbound HTTPS. The
script writes two sets of files into `deploy/client`:

| Set | Files | Use |
|---|---|---|
| Unversioned | `minzo-client-linux-amd64`, `minzo-client-windows-amd64.exe`, `minzo-client-linux-amd64.tar.gz`, plus `.sha256` and `.version` sidecars | Copy into the server image's `agents/` folder, or keep as the `MZ_AGENT_DIR` fallback |
| Versioned | `minzo-client-linux-amd64-<VERSION>`, `minzo-client-windows-amd64-<VERSION>.exe`, `minzo-client-linux-amd64-<VERSION>.tar.gz`, `install-agent-<VERSION>.sh`, `install-agent-<VERSION>.ps1` | A GitHub release, or **Downloads > Versions** in the dashboard — the server parses the version out of the name |

### 2. Publish a GitHub release

Attach the versioned files to a tagged release so anyone can download them from the release page:

```sh
cd deploy/client
gh release create v1.2.0 \
  minzo-client-linux-amd64-1.2.0 \
  minzo-client-windows-amd64-1.2.0.exe \
  minzo-client-linux-amd64-1.2.0.tar.gz \
  install-agent-1.2.0.sh install-agent-1.2.0.ps1 \
  --title "Agent 1.2.0" --notes "minzo-client 1.2.0"
```

Users then download the binary for their platform from
`https://github.com/<owner>/<repo>/releases`, make it executable, and run `minzo-client configure`
([docs/agents.md](docs/agents.md#minzo-client-commands-and-configure-flags)). The `.sha256`
sidecars let them verify a download.

### 3. Or publish through the running server

To let a machine fetch the agent from the server itself (no GitHub access needed), either copy the
unversioned files into `deploy/server/agents/` and rebuild the image, or upload the versioned files
on **Downloads > Versions**, which needs no rebuild and supports rollback. See
[docs/agents.md](docs/agents.md#building-and-publishing-agent-binaries).

## Reference: every option

This section lists every command, setting and screen, with what each one does. The same tables,
with upgrade notes, are in [docs/configuration.md](docs/configuration.md).

### Server commands

Run them as `minzo-server <command>`, or in Docker as
`docker compose run --rm server <command>` from `deploy/server`.

| Command | Purpose |
|---|---|
| `minzo-server serve` | Run the server (API, webhooks, agent API, git proxy, agent downloads, UI; the git poller and the trigger queue workers on every replica; watchdog, cron runner and scheduler when leader). Applies pending migrations first, then listens. Stops gracefully on `SIGINT` or `SIGTERM`: held job polls end at once with `204`, and other requests get up to 10 s to finish. |
| `minzo-server migrate` | Apply the embedded SQL migrations from `migrations/` and exit. Each file runs once, in its own transaction, under a database lock, so replicas starting together apply it once. A failed file leaves the database at the last applied migration; the command exits 1 naming the file. A database with a migration this binary does not have is refused. |
| `minzo-server bootstrap-admin --username admin [--force]` | Create the first global Admin, or re-enable that user as one, and print a one-time password on stdout. Refused while an enabled global Admin exists, unless `--force` is given to recover access. See [rbac.md](docs/rbac.md#bootstrap-admin). |
| `minzo-server setup-token [--rotate]` | Print the first-run setup token of an install that has no administrator yet, for `/signup`; `--rotate` expires it and mints a new one. Both refused once an enabled global Admin exists. See [rbac.md](docs/rbac.md#first-run-setup). |
| `minzo-server audit verify [--anchor <seq>:<hash>]` | Walk the audit hash chain and print `verified` with the row count and head, or `broken` with the first break, then the unsealed rows. With `--anchor`, also fail when the chain no longer holds that row with that hash. Stores the result for the Audit log screen. Exits 0 when verified, 1 when broken and 2 on any error. Applies pending migrations first, like `migrate`. See [security.md](docs/security.md#audit-log-integrity). |
| `minzo-server seed-demo --i-understand-this-is-demo-data` | Fill a development database with sample data so every screen of the web UI has rows. Refuses with status 2, before it writes anything, unless every guard holds. **Development databases only; the data cannot be removed.** See [Demo data](docs/configuration.md#demo-data-seed-demo). |
| `minzo-server version` | Print the version. |
| `minzo-server backup keygen --out <file>` | Write a new database backup private key to `<file>` (mode 0600; an existing file is refused) and print its public key for a backup job. Needs no settings. See [backup-and-restore.md](docs/backup-and-restore.md#1-make-a-key-pair). |
| `minzo-server restore --key <file> (--destination-url s3://<bucket>/<key> \| --file <path>) [--endpoint <url>] [--region <name>] [--force] [--accept-master-key-mismatch]` | Replace the database with an encrypted backup, then apply pending migrations. Run it before `serve`. Reads `MZ_DATABASE_URL`, and `MZ_S3_ENDPOINT`, `MZ_S3_REGION` and the `AWS_*` credentials for `--destination-url`. Refuses a database that has tables unless `--force`, a backup from a newer server, and, when `MZ_MASTER_KEY` is set and differs from the backup's, unless `--accept-master-key-mismatch`. Needs `pg_restore` and `psql`, which the image has. See [backup-and-restore.md](docs/backup-and-restore.md#restore-into-a-fresh-container). |
| `minzo-server task import <dir\|zip>` | Import a plugin task bundle: check the folder or zip and its `task.yaml`, store the zip in the object store, record the task and write a `task.import` audit row. Reads the settings of `serve`, needs the object store (`MZ_S3_BUCKET`), and applies pending migrations first, like `migrate`. Prints `imported <name> <version> (<name>@<major>)`. Exits 1 on any error, such as a refused bundle or a version imported already. See [plugin-sdk.md](docs/plugin-sdk.md#importing-a-bundle). |

### Server settings (environment variables)

Set them in `deploy/server/.env` (written by `setup.sh`) or in your container platform.

| Variable | Default | Required | Description |
|---|---|---|---|
| `MZ_DATABASE_URL` | — | Yes | PostgreSQL connection string (`postgres://` or `postgresql://`). Put TLS options (`sslmode`) here. Commands wait up to 30 s for the database at start. |
| `MZ_LISTEN` | `:8443` | No | Listen address. |
| `MZ_PUBLIC_URL` | — | Yes, for `serve` | External base URL, for example `https://ci.example.internal`: an absolute `http` or `https` URL. A trailing `/` is ignored. Used in UI links, in URLs handed to agents (git proxy), for each connection's `webhookUrl`, and as `System.ServerUri`. |
| `MZ_TLS_CERT` | empty | No* | Path to the TLS certificate (PEM). |
| `MZ_TLS_KEY` | empty | No* | Path to the TLS private key (PEM). |
| `MZ_MASTER_KEY` | — | Yes, for `serve` | Secrets master key: 32 random bytes in standard base64. Encrypts connection auth and webhook secrets, secret runtime variables, variable group secrets and secure files with AES-256-GCM ([security.md](docs/security.md#1-at-rest)). Losing it loses all of them. No error message quotes it. |
| `MZ_S3_ENDPOINT` | empty | No | S3-compatible endpoint URL the server calls: an absolute `http` or `https` URL. Empty means the default service endpoint. Requests use path-style addressing. |
| `MZ_S3_PUBLIC_ENDPOINT` | `MZ_S3_ENDPOINT` | No | Endpoint the agents dial: an absolute `http` or `https` URL. Presigned URLs sign this host, so set it when agents reach the store under another name or port than the server, for example `http://localhost:8333` while the server uses `http://objects:8333`. |
| `MZ_S3_BUCKET` | — | Yes, for `serve` | Bucket for artifacts and `PipelineCache@1` entries. The server does not create the bucket; create it first. |
| `MZ_S3_REGION` | `us-east-1` | No | Bucket region. S3-compatible stores accept any value. |
| `MZ_ARTIFACT_RETENTION_DAYS` | `30` | No | Days to keep a finished run's artifacts. An integer from 0 to 3650; `0` never prunes. Redeploy sources, the newest `MZ_ARTIFACT_KEEP_RUNS` runs, the runs they pin, the run an environment's newest successful deployment came from, and every run a person retained with a pin are kept ([artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md#retention-leases)). A run that a rerun reopened is never pruned while it runs. |
| `MZ_ARTIFACT_KEEP_RUNS` | `10` | No | Newest `Succeeded` runs of each pipeline whose artifacts are kept whatever their age. An integer from 0 to 1000; `0` keeps none by count. Pull request runs and redeploy runs do not count. The count is per pipeline, not per branch. The leases route returns both settings ([api/rest.md](docs/api/rest.md#get-apirunsidleases)). |
| `MZ_GIT_CACHE_DIR` | `/var/lib/minzo/git` | No | Bare git mirrors, one per repository, as `<repositoryId>.git`. Per replica; keep it across restarts. Needs space for every connected repo, and mirrors never shrink. The server image creates the default folder owned by uid 65532, the server user. |
| `MZ_GIT_POLL_WORKERS` | `4` | No | Concurrent git host polls per replica, for connections with `triggerMode` `poll` or `both`. An integer from 1 to 64. See [git-hosts.md](docs/git-hosts.md#35-interval-and-rate-limits). |
| `MZ_LOG_RETENTION_DAYS` | `30` | No | Days to keep a dispatch's log lines after the dispatch finished. An integer from 0 to 3650; `0` keeps them for ever. The leader deletes them once a day, and once at start. A run with a pin keeps its logs until the pin is released; the other retention leases keep artifacts only. A dispatch's secret variables go at the same time, but only once its run is completed, so a run that waits at a manual stage keeps the secret outputs its later stages read. |
| `MZ_HEARTBEAT_TIMEOUT` | `45s` | No | An agent with no heartbeat for this long is marked offline and its running dispatches fail with `AgentLost`. Also the length of the watchdog's grace after a gap ([agents.md](docs/agents.md#heartbeat-long-poll-and-the-watchdog)). A Go duration of at least `15s`. |
| `MZ_AGENT_DIR` | `/usr/share/minzo/agents` | No | Folder holding `minzo-client-linux-amd64`, `minzo-client-windows-amd64.exe`, `minzo-client-linux-amd64.tar.gz`, `install-agent.sh` and `install-agent.ps1` (a missing one is not served), served without sign-in at `/download/<name>` with SHA-256 at `<name>.sha256`. A `<name>.version` file beside a binary sets the version offered for self-update; without it the server's own version is offered. The server re-reads a file's SHA-256 when its size or modification time changes, so a replaced file needs no restart. The server image copies in the `agents/` folder of `deploy/server` at build time ([agents.md](docs/agents.md#building-and-publishing-agent-binaries)). Since 2026-11-21 this folder is a **fallback**, consulted per file name only while nothing is uploaded under that name on Agent binaries > Versions ([ADR 0058](docs/adr/0058-uploaded-agent-versions.md)). The Agent binaries page lists the files present (`GET /api/agent-packages`). |
| `MZ_DEMO_PASSWORD` | generated | No | Password of every demo user, read by `seed-demo` only. Empty: `seed-demo` generates one and prints it once. Never applied to a demo user that already exists. |
| `MZ_SESSION_TTL` | `12h` | No | Idle timeout a session starts with: a session unused for this long ends. A positive Go duration such as `12h` or `30m`. Sessions also end 7 days after login, whatever this value. After the sign-in-policy upgrade ([ADR 0057](docs/adr/0057-sign-in-screen-and-policy.md)) the database value wins: this variable seeds the policy once, then the idle timeout is edited on **Organization preferences > Single sign-on** and this variable is ignored. |
| `MZ_MCP_ENABLED` | `true` | No | Serves the Model Context Protocol endpoint `POST /api/mcp`, so an assistant such as Claude Code can read the server and queue, cancel or rerun work ([api/mcp.md](docs/api/mcp.md), [ADR 0059](docs/adr/0059-mcp-endpoint.md)). Read as `strconv.ParseBool`; any other value stops the server at start. `false` makes the endpoint answer `404 not_found`. It takes an **API token** only and refuses a browser session. Every replica should have the same value. |
| `MZ_TRUSTED_PROXIES` | empty | No | Comma-separated CIDRs or addresses of the reverse proxies in front of the server. When the TCP peer is one of them, the client address for the login rate limit is the rightmost `X-Forwarded-For` entry that is not ([rbac.md](docs/rbac.md#login-rate-limit)). Empty means the peer is always the client. List only the proxies themselves: any host in the list can choose the address the limit counts. |
| `MZ_ALLOW_REMOTE_LOGIN_TASKS` | `false` | No | `true` lets steps use the Gated tasks, which log in to another machine over SSH or WinRM: `SshCommand@1`, `SshFileCopy@1`, `RemotePowerShell@1`, `RemoteWindowsFileCopy@1`, `IISRemoteDeploy@1` and `SqlRemoteDacpacDeploy@1` ([tasks/README.md](docs/tasks/README.md)). The value is read the way Go's `strconv.ParseBool` reads it: `true`, `True`, `TRUE`, `t`, `T` or `1` turns it on, `false`, `False`, `FALSE`, `f`, `F` or `0` leaves it off, and any other value stops the server at start. While it is `false` the compiler refuses such a step (`task 'SshCommand@1' logs in to another machine; an admin must set MZ_ALLOW_REMOTE_LOGIN_TASKS=true`), and the scheduler fails a job that holds one when it starts, so a run compiled before a restart that turned it off does not run it. These tasks break the agent's pull-only model on purpose ([security.md](docs/security.md#remote-login-tasks)). Every replica must have the same value. |
| `MZ_SMTP_HOST` | — | No | Mail server for email notification channels. Empty leaves email off: an email channel can be saved, and its test send and deliveries fail with `email is not configured on this server`. Webhook channels need no mail server. These `MZ_SMTP_*` variables are a **one-time seed**: the server imports them into the database once, while the email settings have never been saved, then reads only the database. After first start, SMTP is configured on **Organization preferences > Email** with no restart. |
| `MZ_SMTP_PORT` | `587`, or `465` with `MZ_SMTP_TLS=tls` | No | The mail server's port, 1 to 65535. Read only when `MZ_SMTP_HOST` is set. |
| `MZ_SMTP_TLS` | `starttls`, or `tls` when `MZ_SMTP_PORT` is `465` | No | `starttls`: the connection upgrades to TLS before the login or the message, and the send fails when the server does not offer STARTTLS. `tls`: the connection is encrypted from the first byte (implicit TLS, usually port 465). `none`: no encryption, for a relay on a trusted network; with `MZ_SMTP_USERNAME` set, the login is then refused unless the server is on the same host, since the password would cross the network in clear text. The server certificate is always checked against `MZ_SMTP_HOST`. |
| `MZ_SMTP_USERNAME` | — | No | Login name (SMTP `AUTH PLAIN`). Set it together with `MZ_SMTP_PASSWORD`, or neither. |
| `MZ_SMTP_PASSWORD` | — | No | Login password. Never written to a log, an error message or the audit log. |
| `MZ_SMTP_FROM` | — | When `MZ_SMTP_HOST` is set | The sender address, such as `minzo@example.internal` or `Minzo Dev <minzo@example.internal>`. |

\* TLS is required on every connection. Set both `MZ_TLS_CERT` and `MZ_TLS_KEY`, or neither and
terminate TLS at a reverse proxy in front of the server; setting only one stops the server at
start. See [TLS](docs/configuration.md#tls).

Only `serve` needs `MZ_PUBLIC_URL`, `MZ_MASTER_KEY` and `MZ_S3_BUCKET`: it refuses to start when
one is missing or invalid, while `migrate`, `bootstrap-admin` and `audit verify` run without them.
`seed-demo` needs `MZ_MASTER_KEY` and reads `MZ_PUBLIC_URL` as a guard.
Error messages never show the password in `MZ_DATABASE_URL` or the value of `MZ_MASTER_KEY`.

At start, `serve` finds `git-http-backend` through `git --exec-path` and exits when git is
missing. The server image ships git 2.47 on `debian:trixie-slim`.

Each replica holds two database connections outside its connection pool: one `LISTEN mz_dispatch`
connection that wakes held job polls, and one that holds or tries for the leader lock
(`pg_try_advisory_lock(1)`). A transaction-pooling proxy in front of PostgreSQL breaks both;
connect the server directly or use session pooling. The leader session sets
`idle_session_timeout = '15s'` and pings every 5 s, so when the leader's host dies PostgreSQL ends
its session and frees the lock within about 15 s, and another replica takes it within 5 s more. A
new leader starts its watchdog in grace for one `MZ_HEARTBEAT_TIMEOUT`, so after a leader change
an agent lost at the same time shows offline that much later than the usual 60 s.

**Object storage credentials** are not platform variables. The S3 client reads the standard SDK
environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`), the
shared credential files or an instance role. Only the server needs them; agents use presigned URLs
. The server presigns, reads object sizes
and deletes objects, so the credentials need `PutObject`, `GetObject` and `DeleteObject` on the
bucket. On a versioned bucket, add a lifecycle rule that expires noncurrent versions and delete
markers, or pruned and swept objects keep using space.

### Agent commands

| Command | Purpose |
|---|---|
| `minzo-client configure ...` | Register with the server and write the local config. Flags below. Run it as root or Administrator; on macOS as the build user. |
| `minzo-client run` | Run the heartbeat and job poll in the foreground until stopped (containers, debugging). Logs to standard error. The services run this command. |
| `minzo-client service install` | Creates or updates the agent's service and configures restart after an update handoff. With the OS default config folder it is the `minzo` service under the `minzo` account (the fleet install); with a chosen `MZ_AGENT_CONFIG_DIR` it is the self-contained per-agent service `minzo.<pool>.<name>`, run as the installing user on Linux and macOS ([ADR 0066](docs/adr/0066-multi-agent-per-server.md)). See [agents.md](docs/agents.md#self-contained-install-several-agents-on-one-host). |
| `minzo-client service uninstall` | Stop and remove the service. Nothing to remove is not an error. |
| `minzo-client version` | Print the agent version. |

Exit codes: `0` stopped or done, `1` failure, `2` usage error, `3` the server refused the agent's
secret (run `configure` again). Neither service restarts on `3`.

### Agent `configure` options

```sh
minzo-client configure --url https://ci.example --token mz_xxx --pool windows-iis-prod \
                   [--name web-01] [--work D:\ci\_work] \
                    [--environment production [--tags iis,web]] [--capability key=value ...]
                    [--env NAME ... | --no-env]
```

| Flag | Required | Description |
|---|---|---|
| `--url` | Yes | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token` | Yes | Registration token (`mz_...`). Tokens are scoped to pools and environments, expire, may have a use limit, and can be revoked. |
| `--pool` | Yes | Pool to join. The token must allow it. If the token has `autoCreate`, a missing pool is created. |
| `--name` | No | Agent name, unique within the pool ignoring case: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`. Default: the host name. |
| `--work` | No | Work folder. Default: `_work` beside the minzo-client executable. A relative path is resolved beside the executable. |
| `--environment` | No | One environment to join as a `virtualMachine` resource: a bare name, which must match exactly one of the token's environments, or `project/environment`. The token must allow it. |
| `--tags` | No | Comma-separated tags for the environment resource, for example `iis,web`. Needs `--environment`. Deployment jobs select targets by tags. |
| `--capability` | No | Capability as `key=value`, matched by job `demands`. Repeatable. Reported with the detected capabilities, replacing a detected one with the same name. Admins set user capabilities with `PATCH /api/agents/{id}`. |
| `--env` | No | Save one configure-time environment variable for service jobs. Repeatable. `PATH` is saved automatically. |
| `--no-env` | No | Remove a previously saved environment and do not save `PATH`. Cannot be combined with `--env`. |
| `--insecure-dev` | No | Allow an `http://` server URL. Local development only. |

### Agent settings and files

| Variable | Default | Required | Description |
|---|---|---|---|
| `MZ_AGENT_CONFIG_DIR` | `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows, `~/minzo` on macOS | No | Config folder holding `agent.json`, `agent.key` and `env.json`. A folder other than the OS default selects a **self-contained** install: the config, binary and `_work` live there and the service is the per-agent `minzo.<pool>.<name>`, so several agents run on one host ([ADR 0066](docs/adr/0066-multi-agent-per-server.md)). The install scripts set it for you. |

`minzo-client` reads no other `MZ_` variable.

Bootstrap scripts ([deploy/client/cloud-init.yaml](deploy/client/cloud-init.yaml),
[deploy/client/user-data.ps1](deploy/client/user-data.ps1)) use shell variables such as `MZ_URL`,
`MZ_REG_TOKEN`, `MZ_POOL`, `MZ_ENVIRONMENT` and `MZ_TAGS`. They only feed the `configure` command
line; `minzo-client` does not read them. The cloud-init example deletes its env file after
`configure`. See [agents.md](docs/agents.md).

| File or folder | Contents | Protection |
|---|---|---|
| `agent.json` | `url`, `agentId`, `poolId`, `name`, `pool`, `work`, capabilities and timing | Linux: mode `0644`, owner root. Windows: inherits the config folder's DACL. |
| `agent.key` | Ed25519 PKCS#8 private key | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `env.json` | PATH plus repeatable `--env NAME` selections | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `<work>/` | Job workspaces and the task cache | Linux: owned by `minzo`. Windows: owner Administrators, DACL `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`. |

These files live in `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows and `~/minzo` on macOS, or in `MZ_AGENT_CONFIG_DIR`.

### Website menus

A menu shows only to a user whose role holds that screen's `.view` permission ([docs/rbac.md](docs/rbac.md)). Project screens need a project chosen in the project switcher at the top. Every screen and the API it calls is in [docs/web-ui.md](docs/web-ui.md).

| Menu | Screen | What you do there |
|---|---|---|
| (top) | **Dashboard** | The current project at a glance: recent runs, failures, deployments and reviews waiting for you. **Overview** (all projects) adds stat tiles, a 7-day runs chart and agent pool health. |
| Delivery | **Pipelines** | List, star and organise pipelines in folders. Create one with the wizard (connection, repository, YAML file). Edit the YAML in the built-in editor: schema-aware completion of keys, task names and inputs; hover docs for a key or input; validation as you type and on demand; a **Visualize** graph of the stages and jobs with dependency arrows; a task assistant; an outline that jumps to a stage, job or step; full-screen; plus column selection, multi-cursor, indent guides and VS Code / Notepad++ keys. Run, rerun, cancel and redeploy. A run page shows stages, jobs, the graph, live logs, tests and artifacts. |
| Delivery | **Environments** | Deployment targets such as `production`, their agent resources and tags, deployment history, and the checks that guard them: approvals, branch control, required template, business hours, exclusive lock. An approval holds the stage in **Pending Approval** until an approver acts on the run page. |
| Agents | **Templates** | Template libraries: versioned pipeline templates synced from git, tagged, and shared with chosen projects or all of them. |
| Agents | **Pools and agents** | Agent pools and their agents: online state, version, capabilities and current job. Enable, disable and delete agents. **Update** moves an agent to the server's own build (self-update). |
| Agents | **Tokens** | Registration tokens (`mz_...`) that let a new machine join a pool or environment: scope, expiry, use limit, edit, extend, rotate, revoke. |
| Agents | **Agent binaries** | Two tabs. **Packages**: the agent binaries this server offers at `/download/...`, their SHA-256, and copy-paste install commands for Linux and Windows. **Versions**: uploaded agent versions with how many agents run each, with upload, per-file delete and rollback. The old **Downloads** paths redirect here. |
| Project settings | **Connections** | Git hosts (GitHub, GitLab, `ms-git-repos`, generic git), container registries, package feeds, Kubernetes, SSH and generic connections, with their credentials (encrypted, never shown again). Each git connection has a trigger mode: `webhook`, `poll` or `both`. **Test** checks the credentials. |
| Project settings | **Library** | Variable groups (plain and secret values) and secure files (certificates, keys) that pipelines reference. |
| Project settings | **Notifications** | Channels to email, Slack, Microsoft Teams, Discord, Google Chat, Telegram or any webhook, and the run, approval, deployment and agent events they receive. Each app gets its own message with the status, branch, who queued the run, duration and a link. URLs and bot tokens are encrypted and never shown again. Email needs the organization's SMTP settings (**Organization preferences > Email**). Set-up of each app: [docs/notifications.md](docs/notifications.md). |
| Project settings | **Retention** | How many runs and days this project keeps, and its cache limits. Inherits from Retention defaults. |
| User management | **Users** | Create users, assign roles globally or per project, disable, delete, reset a password, and manage each user's two-step sign-in (resync, reset). |
| User management | **Roles** | Define roles from the fixed permission catalogue; each grant covers **All** items or the user's **Own**. |
| Organization | **Organization preferences** | The identity and shared defaults of the whole organization, as tabs, each with its own `.view` permission: **Branding** (the selectable brandings, each with its own application name and logo), **Appearance defaults**, **Email** (the outgoing SMTP settings every notification email uses), **Single sign-on** (OpenID Connect and plain OAuth 2.0 providers and the sign-in policy), **MFA** (each user's two-step sign-in), **Security**, and **Housekeeping** (the default retention policy projects and pipelines inherit). See [Sign-in: SSO and two-step](#sign-in-sso-and-two-step). |
| Organization | **Database backups** | Three tabs. **Overview**: the database size, the PostgreSQL version, the size of every table (data, indexes, estimated rows) and each job's last and next backup. **Jobs**: scheduled backups with a destination, a 5-field cron (UTC), how many to keep and the recipient **public key**; **Run now**, a history (size, duration, status), and **Restore** from a history row. **Destinations**: a **Type** of S3 bucket (name, bucket, optional prefix, endpoint and region, using the artifact store's credentials; the artifact bucket itself is refused) or Local folder (a folder under `MZ_BACKUP_DIR`, on the database's host, so copy it off the host); **Test** writes and deletes a probe object. See [Database backup and restore](#database-backup-and-restore). |
| Organization | **Projects** | Create, rename and delete projects. |
| Organization | **Audit log** | Every security-relevant action, in a tamper-evident hash chain. Filter by actor, action, target and time, search, see before and after values, export CSV. |
| (top bar) | **Guide** | The documentation of every task this server has, and the pipeline-writing references, inside the app. Opens from the book icon in the top bar. |
| (account menu) | **My account** | The initials button at the top-right. Change your password, set up, resync, reset or turn off two-step sign-in (authenticator app and recovery codes), and preferences: theme, time zone, date and time format, animation, and **Notifications for runs I queued**: your own email, Slack, Teams, Discord, Google Chat or Telegram destinations, each with the events it gets (a run you queued failed, succeeded, or waits for approval). |

### Database backup and restore

Full guide: [docs/backup-and-restore.md](docs/backup-and-restore.md).

**What is backed up.** The whole PostgreSQL database: users, roles, projects, pipelines, runs, logs, connections, encrypted secrets and the audit log, as a `pg_dump` custom-format archive. **Not** backed up: artifacts and cache entries in the object store, and `MZ_MASTER_KEY`. Back those up separately.

**Encryption.** Each backup is encrypted for one X25519 **public key**, with AES-256-GCM in chunks, so a cut or changed file is detected. The server stores only the public key; only the holder of the **private key** can read a backup. If the private key is lost, nobody can restore those backups, the server included. Keep two offline copies.

**Set up, step by step:**

1. Make a key pair on a trusted machine and keep the private key offline:
   ```sh
   docker run --rm -v "$PWD:/k" minzo-server:local backup keygen --out /k/backup.key
   # prints the public key; backup.key is the private key (mode 0600)
   ```
2. **Organization > Database backups > Destinations > Add**: an S3 bucket other than `MZ_S3_BUCKET`, or a local folder under `MZ_BACKUP_DIR` (it sits on the same host as the database, so copy it off the host). **Test** it.
3. **Organization > Database backups > Jobs > Add**: the destination, a cron such as `0 2 * * *` (02:00 UTC every day), keep the last `14`, and paste the public key. Click **Run now** once and check that the history row says succeeded.

**Restore into a fresh container** (a new server, or disaster recovery). The database must be empty: the command refuses a database that has tables unless `--force` is given.

```sh
cd deploy/server
docker compose up -d postgres            # the database only, not the server
docker compose run --rm -v "$PWD/backup.key:/k/backup.key:ro" server \
  restore --key /k/backup.key --destination-url s3://<bucket>/<object-key>
docker compose up -d                     # start the server
```

Use `--file <path>` instead of `--destination-url` for a local file. Run the server with the same `MZ_MASTER_KEY` as when the backup was made, or the stored secrets will not decrypt; the restore refuses a different key unless `--accept-master-key-mismatch` is given. After the restore, the server applies its newer migrations. A backup from a **newer** server is refused.

**Restore on a running server** (Database backups > Jobs > history row > **Restore**; needs the `backups.restore` permission):

1. Upload the private key file (kept in memory only, never stored) and type the database name to confirm.
2. The server first takes a **safety backup** of the current database to the same destination.
3. The site enters **maintenance mode**: other requests get `503` and the website shows a banner.
4. The backup is restored in **one transaction**. If anything fails, nothing changes and the current data stays.
5. Migrations run and the server restarts itself (the compose file restarts it).

What happens to the current data: it is **replaced** by the backup's, users and sessions included, so everyone signs in again. The safety backup from step 2 lets you go back.

### Sign-in: SSO and two-step

Full guide: [docs/sso.md](docs/sso.md).

**Single sign-on** works with Microsoft Entra ID, Keycloak, Okta, Google and any OpenID Connect provider, and with a plain OAuth 2.0 provider (you type its authorization, token and userinfo endpoints instead of an issuer). Add a provider in **Organization preferences > Single sign-on > Add provider**:

| Field | Meaning |
|---|---|
| Display name, button label | The text of the button on the sign-in page. |
| Issuer URL | The provider's issuer, `https://` only. **Test** reads its discovery document. (OpenID Connect only; an OAuth 2.0 provider instead takes its authorization, token and userinfo endpoints, and the userinfo claim names.) |
| Client ID, client secret | From the app you register at the provider. The secret is encrypted and never shown again. |
| Redirect URI | Shown on the screen: `<MZ_PUBLIC_URL>/api/auth/oidc/callback`. Register exactly this at the provider. |
| Scopes | Default `openid email profile`. Add your provider's group scope to use group mappings. |
| Allowed email domains | Only these domains may sign in. Empty: any domain. |
| Group claim, group mappings | The ID-token claim that holds the groups, and which group gives which role, globally or in a project. Applied again at every sign-in. Roles you assigned by hand are never touched. |
| Auto-create users | Create the account at the first sign-in. Off: an admin must create the user first. |
| Allow private addresses | Let the server reach a provider on a private or loopback address, such as an internal Keycloak. Off by default. |

Settings on the same screen:

| Setting | Effect |
|---|---|
| Require SSO | While a provider is enabled, only global Admins may sign in with a password (break-glass access). |
| Link by verified email | An SSO user whose verified email matches an existing local user signs in as that user. |
| Require two-step sign-in | Every local account must set up an authenticator app before it can use anything else. |

**Two-step sign-in (TOTP)** for local accounts: open **My account > Two-step sign-in > Set up**, scan the QR code with an authenticator app (Microsoft Authenticator, Google Authenticator, 1Password and others), enter a code, and **save the 10 recovery codes**. They are shown once, and each works once. At sign-in, a code step follows the password. Codes refused because the phone's clock is off: **Resync** with two codes in a row, on **My account** or on the code step. Lost or replaced phone: **My account > Two-step sign-in > Reset** with your password and a code or recovery code. An admin can resync or reset a user's two-step sign-in under **Users**. SSO users skip this step because their provider enforces MFA. API tokens are not affected.

## Repository layout

The server and the agent are two Go modules that share the module path
`minzo.dev/minzo`. Each test sits next to the code it checks.

```
LICENSE  NOTICE  README.md
deploy/server/        the server module and its install folder
  cmd/minzo-server/   serve | migrate | bootstrap-admin | setup-token | audit verify | version
  internal/pipeline/      schema, template, expr, plan, cron
  internal/protocol/      agent <-> server DTOs (versioned "v1"), also in deploy/client
  internal/mask/          secret masker, also in deploy/client
  internal/httptask/      HttpRequest@1, also in deploy/client
  internal/lint/          brand-word, SPDX and licence lint tests
  internal/server/        api, auditchain, auth, checks, cli, compiler, config, cronrunner,
                          dispatcher, gitprovider, gitproxy, guide, leader, objects, rbac,
                          retention, runs, scheduler, secrets, servertasks, store, tasks, watchdog
  migrations/             SQL migrations (0001_init.sql ...)
  web/                    React SPA (Vite, Tailwind CSS), embedded in minzo-server; e2e/ holds
                          the browser tests
  test/e2e/               end-to-end scenario on real containers (run.sh)
  scripts/                dev.sh, testdb.sh, web.sh, combined.sh
  Dockerfile  docker-compose.yml  setup.sh  agents/ (agent binaries)
deploy/client/        the agent module and its install folder
  cmd/minzo-client/   configure | run | service install/uninstall | version
  internal/agent/         config, registration, heartbeat, poll, capabilities, service,
                          executor (workspace, tasks, logging commands, git)
  sdk/                    plugin task SDKs (Node, PowerShell), embedded in minzo-client
  build-agents.sh  install-agent.sh/.ps1  cloud-init.yaml  user-data.ps1  minzo.service
examples/             example pipelines, templates, scripts and a plugin
docs/                 documentation (index below)
tools/migrate/        minzo-migrate, a separate Go module
```

Component-level detail is in [docs/architecture.md](docs/architecture.md).

## Development

Every command runs in Docker, so the host needs only Docker and, on Windows, Git Bash.
`scripts/dev.sh` runs one command in the `golang:1.27` image. It copies the module folder, plus the
repository's `docs/` and `examples/`, into the container and copies back the files the command
writes, so it works even when Docker cannot mount the repository's drive.

Each module's own tests:

```sh
cd deploy/server && scripts/dev.sh go test ./...
cd deploy/client && scripts/dev.sh go test ./...
```

The server's database and object-store tests need PostgreSQL 16 and an S3-compatible store. Start
disposable ones first; they keep their data in memory, so nothing is written to the host:

```sh
deploy/server/scripts/testdb.sh start
cd deploy/server && scripts/dev.sh go test ./...
deploy/server/scripts/testdb.sh stop
```

While they run, `scripts/dev.sh` connects the toolchain container to them and makes a missing
database a test failure. Without them, those tests are skipped with a message.

Some tests need the server and the agent together. They carry the build tag `integration` and run
in a tree that `scripts/combined.sh` joins from both modules in `bin/combined/`:

```sh
cd deploy/server
scripts/combined.sh scripts/dev.sh go test -tags integration ./internal/...
```

The server image builds from its folder with `docker build -t minzo-server:local deploy/server`.
The Dockerfile builds the web UI in a Node stage first, so the image always carries it.

The web UI's JavaScript steps run in pinned Docker images through `scripts/web.sh`, so Node is
never needed on the host and `node_modules` never exists in the working tree. Run them from
`deploy/server`:

```sh
scripts/web.sh lock                                     # regenerate web/package-lock.json
scripts/web.sh build                                    # install, run the self-checks, build web/dist
scripts/combined.sh scripts/web.sh e2e                  # the browser tests
scripts/combined.sh scripts/web.sh e2e flows/smoke.spec.js  # one spec
```

A plain Go build needs no Node step: without a built bundle, the server serves a placeholder page.
Browser test reports, traces and screenshots land in `bin/combined/bin/web-e2e/`.

The end-to-end scenario of [docs/roadmap.md](docs/roadmap.md#end-to-end-scenario) runs on real
containers: the server image, PostgreSQL, the object store, a local git host and three agents.
It needs only bash and Docker, and removes what it created when it exits:

```sh
cd deploy/server && scripts/combined.sh test/e2e/run.sh
```

`minzo-migrate` is a separate Go module in `tools/migrate/`, so `make` does not build or test it.
Its tests read `docs/migration/`, and `go generate` there rewrites `tasks_gen.go` from those
tables. On a host without Go, run the same commands in `golang:1.27` with the repository mounted:

```sh
cd tools/migrate && go test ./... && go build -o minzo-migrate .
docker run --rm -v "$PWD:/w" -w /w/tools/migrate golang:1.27 go test ./...   # from the repository root
```

## Documentation

**Design & internals**

| Document | Contents |
|---|---|
| [docs/architecture.md](docs/architecture.md) | Components, end-to-end flow, storage, trade-offs, scale and failure modes |
| [docs/flowcharts.md](docs/flowcharts.md) | Flowcharts as Mermaid diagrams with PNG copies |
| [docs/security.md](docs/security.md) | Threat model, secrets, masking, transport |

**Pipeline authors**

| Document | Contents |
|---|---|
| [docs/yaml-reference.md](docs/yaml-reference.md) | Every YAML key |
| [docs/expressions.md](docs/expressions.md) | `${{ }}`, `$[ ]`, `$(x)`, functions, coercion |
| [docs/variables.md](docs/variables.md) | Predefined variables and environment mapping |
| [docs/logging-commands.md](docs/logging-commands.md) | `##mz[...]` commands and log formatting |
| [docs/deployment-strategies.md](docs/deployment-strategies.md) | `runOnce`, `rolling`, the halt rule, hooks |
| [docs/environments-and-approvals.md](docs/environments-and-approvals.md) | Checks, Pending Approval, locks |
| [docs/artifacts-and-redeploy.md](docs/artifacts-and-redeploy.md) | Immutable artifacts, redeploy guard |
| [docs/tasks/README.md](docs/tasks/README.md) | Task catalogue and tiers, one page per task |
| [docs/migration/README.md](docs/migration/README.md) | Converting existing pipeline YAML with `minzo-migrate` |

**Operators and integrators**

| Document | Contents |
|---|---|
| [docs/agents.md](docs/agents.md) | Pools, environments, auto-registration, install, heartbeat |
| [docs/rbac.md](docs/rbac.md) | Roles and permissions |
| [docs/configuration.md](docs/configuration.md) | Server environment variables, agent flags, file locations, TLS |
| [docs/backup-and-restore.md](docs/backup-and-restore.md) | Database backups: keys, destinations, jobs, restore into a fresh or running server |
| [docs/sso.md](docs/sso.md) | Single sign-on (OIDC) set-up per provider, and two-step sign-in |
| [docs/git-hosts.md](docs/git-hosts.md) | Webhook and polling triggers, run status as a required check, host tokens, DMZ proxy |
| [docs/runbooks/](docs/runbooks/) | Operational runbooks |
| [docs/web-ui.md](docs/web-ui.md) | Web UI screens, the Dashboard, and the API each screen calls |
| [docs/api/rest.md](docs/api/rest.md) | REST API used by the UI and scripts |
| [docs/api/agent-protocol.md](docs/api/agent-protocol.md) | Agent ⇄ server protocol (`/api/agent/v1`) |
| [docs/plugin-sdk.md](docs/plugin-sdk.md) | Writing task plugins (`task.yaml`, Node and PowerShell SDKs) |

**Examples**

| Path | Shows |
|---|---|
| [examples/hello-world/](examples/hello-world/pipeline.yml) | Smallest pipeline (`steps:` root) |
| [examples/dotnet-iis-app/](examples/dotnet-iis-app/pipeline.yml) | Thin app repo that `extends` a central template; .NET to an IIS fleet, rolling, production gate |
| [examples/templates-repo/](examples/templates-repo/) | Central template repo: `pipelines/`, `stages/`, `steps/`, `variables/`, `scripts/` |
| [examples/docker-api-app/](examples/docker-api-app/pipeline.yml) | Linux Docker fleet, stage templates, `runOnce` and percentage `rolling` |
| [examples/library-ci/](examples/library-ci/pipeline.yml) | Matrix, dependencies, output variables, conditions |
| [examples/nightly-db-maintenance/](examples/nightly-db-maintenance/pipeline.yml) | Agentless job, `ManualApproval@1`, schedules, pipeline resource trigger |
| [examples/plugins/webhook-notify/](examples/plugins/webhook-notify/) | Plugin task bundle |
| [examples/environment-checks/](examples/environment-checks/production.json) | A production environment's check list |
| [deploy/client/](deploy/client/) | Agent build and bootstrap: `build-agents.sh`, `cloud-init.yaml`, `user-data.ps1`, `minzo.service` |

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Product names used for
interoperability belong to their owners; see [docs/TRADEMARKS.md](docs/TRADEMARKS.md).

## Contributing

Issues and pull requests are welcome. Before you send code:

- Follow the naming rules in [docs/TRADEMARKS.md](docs/TRADEMARKS.md). The brand lint test
  enforces them.
- Put an SPDX header (`SPDX-License-Identifier: Apache-2.0`) on every source file.
- Use only dependencies under Apache-2.0, MIT, BSD or ISC licenses.

Design decisions are recorded as ADRs under [docs/adr/](docs/adr/).
