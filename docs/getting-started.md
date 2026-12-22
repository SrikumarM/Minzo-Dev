# Getting started

Install the server, register an agent and run a first pipeline, then harden the install for
daily use. Every step in the web UI also has an API call ([REST API](api/rest.md)).

## Quick start

A `pipeline.yml` that runs six jobs at once on six agents. Jobs in a stage run in parallel unless
`dependsOn` orders them:

```yaml
trigger: [ main ]

pool: linux-docker-builds

jobs:
  - job: Test
    strategy:
      parallel: 4                     # four copies, each on its own free agent
    steps:
      - checkout: self
      - bash: ./run-tests.sh --shard $(System.JobPositionInPhase) --of $(System.TotalJobsInPhase)

  - job: Build
    strategy:
      matrix:
        linux:   { poolName: linux-docker-builds }
        windows: { poolName: windows-builds }
    pool: $(poolName)                 # each leg runs on its own pool
    steps:
      - checkout: self
      - script: echo "Building on $(Agent.Name) ($(Agent.OS))"
```

The steps below use the web UI. Every step also has an API call ([api/rest.md](api/rest.md)).

**1. Start the server stack** (PostgreSQL, S3-compatible storage, `minzo-server`). It needs a
TLS certificate in `deploy/server/tls/server.crt` and `deploy/server/tls/server.key`; that folder
is gitignored. See [Make the TLS certificate](#2-make-the-tls-certificate). The three `MZ_S3_` values
turn on the built-in object store; to use an external bucket, see
[Choose what runs](#1-choose-what-runs-compose_profiles).

```sh
# clone this repository into ./minzo first (the README shows the command)
cd minzo/deploy/server
mkdir -p tls                          # then copy server.crt and server.key into it
# writes .env with random secrets and starts the stack
MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://localhost:8333 MZ_S3_ACCESS_KEY=ci \
  ./setup.sh https://localhost:8443
```

**2. Create the first admin.** At the end, `setup.sh` prints a **setup token** once. Open
`https://localhost:8443/signup`, paste the token, and choose the first administrator's name, email
and password. If you lost the token, see [Create the first admin](#4-create-the-first-admin).

**3. Create a registration token.** In the UI, open **Tokens** and create a token with
**Auto-create** and the new pool `linux-docker-builds`. Copy the token (`mz_…`); it is shown only
once. API: `POST /api/regtokens`.

**4. Register an agent** on a Linux machine with git 2.31 or later. The server carries no agent
binaries, so first build and import one ([Build and release the agent](development.md#build-and-release-the-agent));
until then the download answers `404`. The machine must trust the server's certificate; if it is self-signed, add it to the system trust store:

```sh
sudo curl -fsSL https://localhost:8443/download/minzo-client -o /usr/local/bin/minzo-client
sudo chmod 0755 /usr/local/bin/minzo-client
sudo minzo-client configure --url https://localhost:8443 --token mz_xxx --pool linux-docker-builds --name dev-01
sudo minzo-client run                 # foreground; "minzo-client service install" for a service
```

Within one heartbeat (10 s), the agent shows as **online** under **Pools and agents**. For a
permanent service, and to run several agents on one machine, use `install-agent.sh` or
`install-agent.ps1` instead (see [Pull agents and pools](features.md#pull-agents-and-pools)). Register more
agents the same way to run more jobs at once.

> The agent refuses `http://` URLs unless configured with `--insecure-dev`. Use that for local
> development only.

**5. Add a pipeline.**
- Under **Projects**, create and select a project.
- Under **Connections**, add a git connection with its credentials and webhook secret.
- Under **Pipelines**, create a pipeline that points at your repo. The YAML path defaults to
  `pipeline.yml`.
- On the git host, add the webhook `https://<public-url>/api/hooks/<connectionId>` with the same
  secret.

**6. Push** the file above as `pipeline.yml`, or start with the smallest example,
[examples/hello-world/pipeline.yml](../examples/hello-world/pipeline.yml):

```sh
git add pipeline.yml && git commit -m "Add pipeline" && git push
```

The push fires the webhook, the server compiles the pipeline, and the agents claim its jobs. Watch
the live logs on the run page. For a rolling production deployment with an approval gate, see
[examples/dotnet-iis-app/](../examples/dotnet-iis-app/pipeline.yml) and
[examples/templates-repo/](../examples/templates-repo/).

**Coming from another YAML pipeline service?** Convert each file once, then review the report of
what could not be converted ([migration/README.md](migration/README.md)):

```sh
minzo-migrate convert -i old-pipeline.yml -o pipeline.yml
```

## Deploy and operate the server

Everything here runs on the server host, in `deploy/server`, with Docker and Compose v2. The
step-by-step reference — every variable, the leader lock, pooling and proxy notes — is in
[configuration.md](configuration.md).

### 1. Choose what runs: COMPOSE_PROFILES

One `docker-compose.yml` serves every deployment; `COMPOSE_PROFILES` in `.env` decides which built-in
services run. Leave a profile out to point at an external service instead.

| `COMPOSE_PROFILES` | Database | Object store |
|---|---|---|
| `local-db,local-s3` | built-in PostgreSQL | built-in SeaweedFS |
| `local-db` | built-in PostgreSQL | external S3 (AWS, OCI, …) |
| `local-s3` | external PostgreSQL | built-in SeaweedFS |
| *(empty)* | external PostgreSQL | external S3 |

`setup.sh` sets this from the environment (`local-db` unless `MZ_DATABASE_URL` names an external
database, plus `local-s3` when `MZ_S3_ENDPOINT=http://objects:8333`). A plain `./setup.sh <url>` runs
the server and PostgreSQL and expects an external bucket. To run everything on one host, also set
`MZ_S3_PUBLIC_ENDPOINT` (the address agents reach, port 8333) and `MZ_S3_ACCESS_KEY=ci`. For external PostgreSQL, create an empty 16+ database
and set `MZ_DATABASE_URL=postgres://ci:<password>@<host>:5432/ci?sslmode=require`; connect directly or
with session pooling, never transaction pooling. For external S3, create the bucket and set
`MZ_S3_ENDPOINT`/`MZ_S3_BUCKET`. Details and managed-provider notes:
[configuration.md](configuration.md).

### 2. Make the TLS certificate

The server serves HTTPS only (or plain HTTP behind a TLS-terminating proxy, with
`./setup.sh <url> --no-tls`). It reads `server.crt` and `server.key` from `deploy/server/tls/`.
Use a certificate from your company CA whose Subject Alternative Names list every name and IP people
and agents use, or a self-signed certificate for testing — the `openssl` recipe, the agent
trust-store commands, and the key file owner (`65532`) the server needs are in
[configuration.md#tls](configuration.md#tls).

### 3. Start the stack

```sh
cd deploy/server
# the MZ_S3_ values run the built-in object store; add --no-tls behind a reverse proxy
MZ_S3_ENDPOINT=http://objects:8333 MZ_S3_PUBLIC_ENDPOINT=http://ci.example.internal:8333 \
  MZ_S3_ACCESS_KEY=ci ./setup.sh https://ci.example.internal:8443
```

`setup.sh` writes `.env` with random secrets only when none exists, builds and starts the stack,
waits for the server, then prints the first-run setup token. An existing `.env` must already carry
`COMPOSE_PROFILES` and `MZ_DATABASE_URL`, or the build fails.

### 4. Create the first admin

An install with nobody in it prints a **setup token** at start; `/signup` turns it into the first
global Admin. `setup.sh` prints it last; a hand-started stack logs it. Scrolled past it?

```sh
docker compose exec server /minzo-server setup-token            # the current token
docker compose exec server /minzo-server setup-token --rotate   # a new one
```

Use `exec`, not `run`. The token lasts 24 hours and works once; after the first claim, `/signup`
answers `404` and `setup-token` is refused — use forced recovery below instead. Without a browser:
`docker compose run --rm server bootstrap-admin --username admin` prints a one-time password.

Afterwards: back up `.env`, above all `MZ_MASTER_KEY` (it decrypts every stored secret and cannot be
recovered), and create a named account per person under **Users**, keeping the first for recovery.

### 5. Reset a forgotten password

- **One user, an admin can still sign in:** **Users** > the user > **Reset password** (shows a
  one-time password once; the same screen resets two-step sign-in).
- **Every admin locked out (forced recovery):**
  ```sh
  docker compose run --rm server bootstrap-admin --username admin --force
  ```
  It prints a new one-time password, re-enables that user as a global Admin, ends their sessions and
  API tokens, keeps their other roles, and writes an `auth.bootstrap_admin` audit row. Any name
  works. Only someone with Docker access on the host can run it — treat that as admin access. If
  two-step sign-in blocks every admin, recover with a new name: `bootstrap-admin --username recovery
  --force` creates a fresh Admin without it.

Full operational detail (recovery, two-step edge cases): [configuration.md](configuration.md)
and [sso.md](sso.md).

## Settings most installs touch

The full list is in [configuration.md](configuration.md). These are the settings most
installs touch.

### Server (`deploy/server/.env`)

| Setting | Required | What it does |
|---|---|---|
| `MZ_DATABASE_URL` | Yes | PostgreSQL 16+ connection string. Connect directly or with session pooling, never transaction pooling. |
| `MZ_PUBLIC_URL` | Yes, for `serve` | The URL people and agents use, for example `https://ci.example.internal:8443`. |
| `MZ_MASTER_KEY` | Yes, for `serve` | Encrypts every stored secret. Back it up: it cannot be recovered. |
| `MZ_S3_BUCKET` | Yes, for `serve` | Bucket for artifacts and cache. |
| `MZ_S3_ENDPOINT` | No | S3-compatible endpoint. `http://objects:8333` is the built-in SeaweedFS. |
| `COMPOSE_PROFILES` | No | `local-db`, `local-s3`, both, or empty for an external database and store ([table](#1-choose-what-runs-compose_profiles)). |
| `MZ_ALLOW_REMOTE_LOGIN_TASKS` | No | `true` enables the SSH and WinRM tasks, which break the pull-only model. Off by default. |
| `MZ_GIT_POLL_WORKERS` | No | Concurrent git host polls per replica, 1 to 64. Default `4`. |

`docker-compose.yml` gives the server only the variables listed under its `environment:`. The last two
rows, and every other variable not listed there, have no effect from `.env` alone: add them under
`environment:` too, for example in a `docker-compose.override.yml`
([example](configuration.md#environment-variables)).

### Agent (`minzo-client configure`)

| Flag | What it does |
|---|---|
| `--url` | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token`, `--token-file` | Registration token (`mz_…`). `MINZO_TOKEN` keeps it off the command line. |
| `--pool` | Pool to join. A token with **Auto-create** creates a missing pool. |
| `--name` | Agent name, unique in the pool. |
| `--work` | Work folder. Default: `_work` beside the executable. |
| `--capability key=value` | Extra capability that job `demands` match. Repeatable. |
| `--tags` | Tags by which deployments select this agent. |
| `--environment` | Join an environment as a deployment target of its own, with the same tags. |

### Pipeline concurrency (YAML)

| Key | Where | What it does |
|---|---|---|
| `dependsOn` | stage, job | Orders work. Jobs with no dependency between them run in parallel. |
| `strategy.parallel: N` | job | Runs N copies of the job, each on its own agent. |
| `strategy.matrix` | job | One copy per leg, each with its own variables, pool included. |
| `strategy.maxParallel` | job | The most legs or copies running at the same time. |
| `pool.demands` | job | Capabilities an agent must report to take the job. |
| `strategy.rolling.maxParallel` | deployment job | Batch size, as a count or `"x%"`. Halts on the first failed batch. |

Full syntax: [yaml-reference.md](yaml-reference.md).

The required server settings are `MZ_DATABASE_URL`, `MZ_PUBLIC_URL`, `MZ_MASTER_KEY` and
`MZ_S3_BUCKET` (the last three for `serve`); `migrate`, `bootstrap-admin` and `audit verify` run
without them. A transaction-pooling proxy in front of PostgreSQL breaks the server — connect directly
or use session pooling. Error messages never show the `MZ_DATABASE_URL` password or `MZ_MASTER_KEY`.
