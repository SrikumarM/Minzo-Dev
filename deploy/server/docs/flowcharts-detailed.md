# Detailed flowcharts

Detailed diagrams, each drawn from the code. The overview with nine small charts is in
[flowcharts.md](flowcharts.md). Every diagram is Mermaid, so it renders on the repository host and in
most editors. Each one also has a PNG under [diagrams/](diagrams/README.md).

Each diagram has a short intro that says what it shows and which files it follows. Paths are
relative to the repository root. Table, route, function and package names are the real ones. When a
diagram is too big for one picture it is split into parts with a letter (2a, 2b, 2c).

Two things to know before reading:

- Agents connect out only. Nothing connects to an agent.
- There is no `deployments` table. A deployment is a `run_jobs` row of kind `deployment` and its
  `dispatches` rows with hook `lifecycle`. The environment screens read them from there
  (`internal/server/store/deployments.go`).

## Contents

1. [Component and data-flow map](#1-component-and-data-flow-map)
2. Trigger intake: [2a webhook and poller](#2a-trigger-intake-webhook-and-poller), [2b queue worker matching](#2b-trigger-queue-worker-matching), [2c schedules](#2c-schedules), [2d finished runs](#2d-finished-runs-and-resource-triggers), [2e manual runs](#2e-manual-runs)
3. [Compile pipeline](#3-compile-pipeline)
4. Scheduler: [4a leader and reconcile loop](#4a-scheduler-leader-and-reconcile-loop), [4b stages, jobs and dispatches](#4b-scheduler-stages-jobs-and-dispatches), [4c run states](#4c-run-states), [4d stage states](#4d-stage-states), [4e dispatch states](#4e-dispatch-states)
5. Agent protocol: [5a register, heartbeat and claim](#5a-agent-protocol-register-heartbeat-and-claim), [5b running a job](#5b-agent-protocol-running-a-job), [5c artifacts and cache](#5c-agent-protocol-artifacts-and-cache)
6. Job execution: [6a the job](#6a-job-execution-inside-the-agent), [6b steps and logging commands](#6b-steps-logging-commands-and-masking)
7. Deployment: [7a the stage gate](#7a-deployment-the-stage-gate), [7b batches, loss and redeploy](#7b-deployment-batches-agent-loss-and-redeploy)
8. [Attempts and rerun](#8-attempts-and-rerun)
9. Retention: [9a leases and the pruner](#9a-retention-leases-and-the-pruner), [9b artifact publish](#9b-artifacts-publish), [9c artifact resolve](#9c-artifacts-resolve)
10. Authorization: [10a gates of a request](#10a-authorization-gates-of-a-request), [10b item access and guards](#10b-authorization-item-access-and-guards), [10c role matrix across replicas](#10c-authorization-role-matrix-across-replicas)
11. [Registration tokens](#11-registration-tokens)
12. [Audit chain](#12-audit-chain)
13. [Status reporting](#13-status-reporting)
14. Web UI: [14a route map](#14a-web-ui-route-map), [14b screens and API calls](#14b-web-ui-screens-and-api-calls), [14c polling and log stream](#14c-web-ui-polling-and-log-stream), [14d new pipeline wizard](#14d-web-ui-new-pipeline-wizard)
15. Data model: [15a runs](#15a-data-model-pipelines-and-runs), [15b agents and environments](#15b-data-model-agents-environments-and-gates), [15c access, library and audit](#15c-data-model-access-library-and-audit)
16. Deployment topologies: [16a single host](#16a-topology-single-host), [16b several replicas](#16b-topology-several-replicas)

## 1. Component and data-flow map

PNG: [flowcharts-detailed-01-component-map.png](diagrams/flowcharts-detailed-01-component-map.png)

Shows the processes, the stores and every network arrow with its protocol and direction. The
arrow points from the side that opens the connection. Every arrow to the git host and the object
store starts inside our side: agents and servers dial out, the git host dials only the webhook
path. Follows `internal/server/cli/serve.go` (what starts where), `internal/server/leader/leader.go`
and `internal/server/store` (the lock keys).

```mermaid
flowchart LR
    subgraph Out["Outside the server"]
        Browser(["Browser"])
        Agent["minzo-client on each target<br/>(dials out only)"]
        Host(["Git host"])
    end

    subgraph Replica["Every minzo-server replica"]
        Listen["HTTP listener<br/>/api, /download, git proxy, SPA"]
        Hook["Webhook receiver<br/>POST /api/hooks/id"]
        Poll["Poller<br/>MZ_GIT_POLL_WORKERS loops"]
        QW["Trigger queue workers<br/>2 loops"]
        SW["Status workers<br/>2 loops"]
        Mir["Git mirror cache<br/>MZ_GIT_CACHE_DIR"]
        Hub["Wake-up hubs<br/>LISTEN mz_dispatch, mz_run_view"]
    end

    subgraph Lead["Leader only (advisory lock 1)"]
        Sch["Scheduler<br/>LISTEN mz_run, 2 s tick"]
        WD["Watchdog 15 s"]
        Cron["Cron runner 15 s"]
        Seal["Audit sealer 1 s"]
        Ret["Log and artifact retention 24 h,<br/>run retention 1 h"]
        Bak["Database and audit log backups"]
    end

    DB[("PostgreSQL 16")]
    Obj[("Object store")]

    Browser -- "HTTPS: JSON API, SSE" --> Listen
    Agent -- "HTTPS out: register, heartbeat, long-poll, reports, git fetch with job token" --> Listen
    Host -- "HTTPS: webhook delivery" --> Hook
    Poll -- "HTTPS out: ls-remote, host API" --> Host
    Mir -- "HTTPS out: git fetch" --> Host
    SW -- "HTTPS out: POST commit status" --> Host
    QW -- "git fetch" --> Mir
    Listen -- "reads mirror" --> Mir

    Replica -- "SQL: tables, claims with SKIP LOCKED" --> DB
    Lead -- "SQL, lock connection" --> DB
    DB -- "NOTIFY mz_dispatch, mz_run_view" --> Hub
    DB -- "NOTIFY mz_run" --> Sch

    Agent -- "HTTPS out: presigned PUT and GET" --> Obj
    Listen -- "presign only, no artifact bytes" --> Obj
    Ret -- "delete objects" --> Obj
    Bak -- "HTTPS out: encrypted backup files<br/>(or a folder under MZ_BACKUP_DIR)" --> Obj
```

## 2a. Trigger intake: webhook and poller

PNG: [flowcharts-detailed-02a-trigger-intake.png](diagrams/flowcharts-detailed-02a-trigger-intake.png)

Shows how a change reaches the `trigger_events` queue. A webhook and a poll end in the same
function, `gitprovider.Record`, which compares the sighting with `repo_refs` under a row lock. A
change seen by both paths is queued once. The dedupe key for a push is the stored ref state, not
the event row: `trigger_events.dedup_key` is for schedule events (see 2c).
Follows `internal/server/api/hooks.go`, `internal/server/gitprovider/record.go`,
`internal/server/gitprovider/poller.go`, `internal/server/store/repositories.go` and
`internal/server/store/events.go`.

```mermaid
flowchart TD
    subgraph WH["Webhook path (any replica)"]
        W1["POST /api/hooks/id"] --> W2{"Connection exists, is a git kind,<br/>triggerMode is not poll, secret set?"}
        W2 -- "no" --> E401(["401 unauthorized"])
        W2 -- "yes" --> W3{"Kind verifies by header only?"}
        W3 -- "yes" --> W4["Verify header token or Basic password<br/>(constant time) before reading the body"]
        W3 -- "no" --> W5["Read body, at most 25 MiB<br/>(413 if larger)"]
        W5 --> W6["Verify HMAC-SHA256 of the body"]
        W4 --> W7["Read body, at most 25 MiB"]
        W6 --> W8
        W7 --> W8["Parse the delivery into changes"]
        W4 -. "bad" .-> E401
        W6 -. "bad" .-> E401
        W8 -- "cannot parse" --> Ign(["202, ignored, logged"])
        W8 --> W9["One transaction"]
        W9 --> W10{"RecordDelivery: delivery id new?<br/>(webhook_deliveries, 10 min)"}
        W10 -- "seen before" --> Dup202(["202, nothing recorded"])
        W10 -- "new" --> W11["For each change: RepositoryByPath<br/>among this connection's repositories only"]
    end

    subgraph PL["Poller path (any replica)"]
        P1["repo_poll_state is due:<br/>next_poll_at past, claimed_until free,<br/>connection not rate limited"] --> P2["ClaimPoll: FOR UPDATE SKIP LOCKED,<br/>lease 2 min"]
        P2 --> P3["ls-remote through the mirror<br/>and ListPulls with ETag"]
        P3 --> P4["readings: diff against repo_refs<br/>(new SHA, deleted ref, PR head or draft or target)"]
        P4 --> P5["Sighting with Since = database time<br/>Baseline on the first poll"]
        P5 --> P6["FinishPoll: next_poll_at = pollIntervalSeconds<br/>times 0.9 to 1.1, result, etag"]
        P6 --> P7["SyncPollSet keeps repo_poll_state in step<br/>with poll and both connections"]
    end

    W11 --> R
    P5 --> R
    R["Record: lock repo_refs row (LockRef)"] --> R1{"Outcome"}
    R1 -- "reading older than the row" --> R2["Stale: dropped<br/>(a check re-queues a check event)"]
    R1 -- "same SHA, flags and target" --> R3["Duplicate: nothing"]
    R1 -- "webhook not in order:<br/>before is not the stored SHA" --> R4["Ambiguous: queue a check event"]
    R1 -- "new state" --> R5["Recorded: SetRef,<br/>drop undelivered PR statuses of older heads"]
    R5 --> R6{"Baseline?"}
    R6 -- "yes" --> R7["State stored, no event"]
    R6 -- "no" --> Q["QueueEvent kind ref in trigger_events"]
    R4 --> Q2["QueueEvent kind check"]
    Q --> Wake["Wake local queue workers, 202"]
    Q2 --> Wake
```

## 2b. Trigger queue worker matching

PNG: [flowcharts-detailed-02b-trigger-matching.png](diagrams/flowcharts-detailed-02b-trigger-matching.png)

Shows what a queue worker does with a `ref` event: which pipelines it concerns, the branch,
path and pull request filters, the fork rule, and how a run is created exactly once. Any replica
can claim an event. Follows `internal/server/runs/worker.go` and
`internal/server/store/events.go`.

```mermaid
flowchart TD
    C0["ClaimEvent: oldest unprocessed event,<br/>FOR UPDATE SKIP LOCKED, lease 2 min<br/>(renewed every lease / 3)"] --> K{"kind"}
    K -- "check" --> K1["Re-read the host head<br/>and Record it"]
    K -- "refresh" --> K2["Read the default-branch rules<br/>into pipeline_rules"]
    K -- "schedule" --> S2c(["see 2c"])
    K -- "run_finished or run_waiting" --> F2c(["see 2d"])
    K -- "ref" --> A1{"Closed PR, or deleted ref?"}
    A1 -- "closed or merged PR" --> A2["cancelPullRuns for pipelines<br/>whose pr.autoCancel is on"]
    A1 -- "deleted branch or tag" --> A3(["no run"])
    A1 -- "no" --> B1["PipelinesForRepository"]
    B1 --> B2["EnsureCommit: fetch the SHA<br/>(PR head ref for a pull request)"]
    B2 -- "host unreachable" --> B3["Event fails, retry with backoff<br/>10 s doubling to 5 min.<br/>After 10 attempts: a Failed run<br/>that names the error"]
    B2 --> B4{"Pipeline's own repository?"}

    B4 -- "yes" --> O1{"Push to the default branch?"}
    O1 -- "yes" --> O2["Refresh the rules first"]
    O1 -- "no" --> O3
    O2 --> O3["readTriggers: pipeline file at the SHA<br/>(no file: no run)"]
    O3 --> O4{"Pull request?"}
    O4 -- "no" --> O5{"Branch or tag filter matches?<br/>(trigger: include, exclude)"}
    O5 -- "no" --> O6(["no run"])
    O4 -- "yes" --> O7{"pullStarts: target branch filter,<br/>drafts, new head, reopen"}
    O7 -- "no" --> O6
    O5 -- "yes" --> P1
    O7 -- "yes" --> P1{"Path filter matches?<br/>(diff from push before, or merge base)"}
    P1 -- "yes" --> P4
    P1 -- "no, push" --> O6
    P1 -- "no, same-repository PR" --> P2["Neutral pass:<br/>pull_neutral_passes, status recomputed"]
    P1 -- "no, fork PR" --> P4
    P4{"trigger batch: true and the branch<br/>has an unfinished CI run?"} -- "yes" --> P5(["held, released when that run finishes"])
    P4 -- "no" --> P6["Prepare: compile (see 3)"]

    B4 -- "no, a resource repository" --> X1{"Pull request?"}
    X1 -- "yes" --> X2(["ignored: resource triggers skip PRs"])
    X1 -- "no" --> X3["repoTriggers from pipeline_rules,<br/>branch, tag and path filters"]
    X3 --> X4["Pin that alias to the change"]
    X4 --> P6

    P6 --> P7["create: one transaction, LockPipeline,<br/>skip callback, CreateRun"]
    P7 --> P8{"Unique (trigger_event_id,<br/>pipeline_id, source_branch)"}
    P8 -- "already made" --> P9(["nothing: event replayed"])
    P8 -- "new" --> P10["Run row queued, or Failed with diagnostics.<br/>Fork PR: waiting_reason fork until authorized.<br/>Status recomputed in a savepoint"]
    P10 --> P11["CompleteEvent: processed_at set"]
```

## 2c. Schedules

PNG: [flowcharts-detailed-02c-schedules.png](diagrams/flowcharts-detailed-02c-schedules.png)

Shows how a schedule starts a run. The cron runner on the leader queues one `schedule` event per
matching minute. The event carries a `dedup_key` built from pipeline, schedule and minute, with
`ON CONFLICT DO NOTHING`, so a new leader never fires a minute twice. Follows
`internal/server/cronrunner/runner.go` and `internal/server/runs/worker.go`.

```mermaid
flowchart TD
    C1["Cron runner on the leader<br/>every 15 s, database clock"] --> C2["pipeline_rules.rules.schedules<br/>(read from the default branch)"]
    C2 --> C3["For each minute since the last pass<br/>that a cron matches<br/>(only the current minute on a term's first pass)"]
    C3 --> C4["QueueEvent kind schedule<br/>dedup_key: pipeline, schedule, minute<br/>ON CONFLICT DO NOTHING"]
    C4 --> C5["Worker: Fetch the mirror, list branches,<br/>filter (default: the default branch)"]
    C5 --> C6{"For each branch:<br/>always is false and the head<br/>was already built by this schedule?"}
    C6 -- "yes" --> C7(["skipped"])
    C6 -- "no" --> C8{"batch is true and the schedule's<br/>last run is unfinished?"}
    C8 -- "yes" --> C7
    C8 -- "no" --> C10{"Pipeline file exists at that head?"}
    C10 -- "no" --> C7
    C10 -- "yes" --> C9["Under the pipeline lock, check again,<br/>then start the run, Reason Schedule,<br/>and SetScheduleState (schedule_state)"]
```

## 2d. Finished runs and resource triggers

PNG: [flowcharts-detailed-02d-finished-runs.png](diagrams/flowcharts-detailed-02d-finished-runs.png)

Shows what a run's end starts. The scheduler queues an event in the same transaction that gives
the run its final status. The event releases a batched CI run and starts downstream pipelines. A
rerun queues `run_waiting` instead, so no downstream run starts twice. Follows
`internal/server/runs/finished.go`, `internal/server/scheduler/reconcile.go` (`finish`) and
`internal/server/runs/worker.go`.

```mermaid
flowchart TD
    F1["Run reaches its final status<br/>(finish in the same transaction)"] --> F2{"Run attempt above 1?"}
    F2 -- "no" --> F3["QueueEvent run_finished"]
    F2 -- "yes (a rerun)" --> F4["QueueEvent run_waiting<br/>(only releases a batch,<br/>no downstream run twice)"]
    S1["Scheduler: the run's only unfinished work<br/>waits for a person (manual or approval)"] --> F4
    F3 --> F5{"Reason IndividualCI or BatchedCI?"}
    F4 --> F5
    F5 -- "yes" --> F6["release: newest commit in repo_refs has no run<br/>and no CI run is unfinished<br/>and the file still batches and matches?<br/>start one BatchedCI run"]
    F3 --> F7{"Not a pull request run,<br/>not a redeploy?"}
    F7 -- "no" --> F13(["no downstream run"])
    F7 -- "yes" --> F8["downstream: scan pipeline_rules for a<br/>pipeline trigger on this pipeline and branch<br/>(enabled, no tags filter)"]
    F8 --> F9{"stages filter?"}
    F9 -- "none" --> F10["Run result must be Succeeded"]
    F9 -- "listed" --> F11["Each listed stage ended<br/>Succeeded or SucceededWithIssues"]
    F10 --> F12["Start ResourceTrigger run,<br/>pipeline alias pinned to the run id.<br/>Same repository: same branch and commit,<br/>else the default-branch head"]
    F11 --> F12
```

## 2e. Manual runs

PNG: [flowcharts-detailed-02e-manual-runs.png](diagrams/flowcharts-detailed-02e-manual-runs.png)

Shows a manual run. It makes no trigger event: the request compiles the pipeline and creates the
run itself. Parameters come from the pipeline file; the UI reads them first. A fork pull request
run is authorized with its own route, and a manual stage is started with another. Follows
`internal/server/api/runs.go` and `internal/server/api/pipelines.go`.

```mermaid
flowchart TD
    M0["Before it, the UI asks<br/>GET /api/projects/p/pipelines/id/parameters<br/>(also runs.queue: it reads the git host)"] --> M1
    M1["POST /api/projects/p/pipelines/id/runs<br/>needs runs.queue"] --> M2["Body: branch, parameters, variables<br/>(a string parameter is its text,<br/>any other JSON value is its JSON)"]
    M2 --> M2b["checkQueueBranch, then access check on the pipeline"]
    M2b --> M3["Prepare with Reason Manual and the user<br/>(requestedFor is the user's name)"]
    M3 --> M4{"Result"}
    M4 -- "git host cannot give the commit" --> M5(["502"])
    M4 -- "does not compile" --> M6(["422 with diagnostics"])
    M4 -- "compiled" --> M7["Create in one transaction,<br/>audit run.queue, 201"]
    M7 --> M8["Scheduler wakes by NOTIFY mz_run"]
    M8 --> M9["Fork run: POST /api/runs/id/authorize<br/>Manual stage: POST /api/runs/id/stages/name/start"]
```

## 3. Compile pipeline

PNG: [flowcharts-detailed-03-compile-pipeline.png](diagrams/flowcharts-detailed-03-compile-pipeline.png)

Shows how a commit becomes a Plan. The server reads the file from its git mirror at one SHA,
pins every repository, expands templates and expressions, validates against the schema and the task
catalogue, and stores the Plan on the run. An error at any step gives a run that is Failed at
once, with the diagnostics, and the commit status says "Compile failed". Follows
`internal/server/runs/create.go`, `internal/server/runs/resolver.go`,
`internal/server/compiler/compiler.go`, `internal/pipeline/template/expand.go`,
`internal/pipeline/schema/` and `internal/pipeline/plan/plan.go`.

```mermaid
flowchart TD
    R0["Request: pipeline, Reason, branch, SHA,<br/>parameters, variables"] --> R1["withBranch: full ref.<br/>A pull request builds refs/pull/N/head"]
    R1 --> R2{"SHA given?"}
    R2 -- "yes" --> R3["Mirror.EnsureCommit"]
    R2 -- "no" --> R4["Mirror.Fetch, then RevParse the branch"]
    R3 -- "fails" --> H1(["ErrHost: manual run 502,<br/>queue worker retries"])
    R4 -- "fetch fails" --> H1
    R4 -- "no such branch" --> FAIL
    R3 --> R5["Commit subject and author<br/>for the run name and requestedFor"]
    R4 --> R5
    R5 --> R6["Predefined variables: Build.*, System.*.<br/>A request variable cannot override one"]
    R6 --> C1["Compile: ReadFile self at SHA"]
    C1 -- "file missing" --> FAIL
    C1 --> C2["ytree.Parse with a node and text budget"]
    C2 -- "syntax error" --> FAIL
    C2 --> C3["ReadTriggers: trigger, pr, schedules,<br/>resources.repositories and pipelines"]
    C3 --> T1["template.Expand: bind typed parameters"]
    T1 --> T2["Pin each resources.repositories entry:<br/>a SHA is fetched, a branch or tag is read<br/>from the mirror (UpsertRepository).<br/>A fork PR pins none"]
    T2 --> T3["Expand template, extends, @alias,<br/>if, elseif, else, each, insert"]
    T3 --> T4["Evaluate expressions in double braces"]
    T4 --> T5{"Limits: 100 templates, depth 100,<br/>100000 nodes, 20 MB text, 1000000 steps"}
    T5 -- "passed" --> FAIL
    T5 --> S1["schema.Build: decode, normalize shorthands to tasks"]
    S1 --> S2["Per task step: tasks.Resolve Name@Major"]
    S2 --> S3["AllowsPool: server pool runs only<br/>ManualApproval, ManualPause,<br/>Wait, HttpRequest"]
    S3 --> S4["CheckInputs: types, enums, requiredWhen"]
    S4 --> S5["Connection inputs: kind must match,<br/>literal names must exist"]
    S5 --> S6["Graph checks: unique names,<br/>dependsOn exists, no cycle"]
    S6 --> S7["fill: parameters, resources.self,<br/>repositories with SHA, templatesUsed"]
    S7 --> F1["finish: expand run name, pin pipeline resources<br/>to run ids, canonicalNames for pools and environments,<br/>every variable group must exist"]
    F1 -- "any error" --> FAIL
    F1 --> OK["Plan stored on the run (plan jsonb, resources jsonb).<br/>Demands of tasks are added later by the scheduler"]
    FAIL(["Plan is nil. Create stores the run completed,<br/>result Failed, diagnostics on the run,<br/>status Compile failed"])
    S2 -- "unknown task" --> FAIL
    S3 -- "wrong pool" --> FAIL
    S4 -- "invalid input" --> FAIL
    S5 -- "bad connection" --> FAIL
    S6 -- "bad graph" --> FAIL
```

## 4a. Scheduler leader and reconcile loop

PNG: [flowcharts-detailed-04a-scheduler-leader.png](diagrams/flowcharts-detailed-04a-scheduler-leader.png)

Shows how one replica becomes the leader, what runs only there, and what one reconcile does. A
reconcile reads the rows of one run under a row lock, decides the next actions as a pure function
of those rows and the database clock, writes them, and repeats up to 32 passes. Follows
`internal/server/leader/leader.go`, `internal/server/cli/serve.go`,
`internal/server/scheduler/scheduler.go`, `internal/server/scheduler/reconcile.go` and
`internal/server/scheduler/listen.go`.

```mermaid
flowchart TD
    subgraph Term["Leader election"]
        L1["Every replica retries every 5 s:<br/>pg_try_advisory_lock 1<br/>on a dedicated connection"] --> L2{"Got the lock?"}
        L2 -- "no" --> L1
        L2 -- "yes" --> L3["Start the term:<br/>watchdog, scheduler, cron runner,<br/>log, artifact and run retention,<br/>audit sealer, backups"]
        L3 --> L4["Ping every 5 s.<br/>idle_session_timeout 15 s frees the lock<br/>if the host dies"]
        L4 -- "ping fails" --> L5["Term ends, all leader loops stop"]
        L5 --> L1
    end

    subgraph Wake["What wakes the scheduler"]
        N1["NOTIFY mz_run<br/>(dispatch finished, run created,<br/>cancel or authorize written,<br/>stage started, attempt raised)"] --> N4
        N2["After each LISTEN connect or reconnect:<br/>sweep every active run"] --> N4
        N3["Tick every 2 s: TickRunIDs<br/>(runs not waiting for a person,<br/>and runs whose status is stale)"] --> N4
        N4["Reconcile run id, one run at a time"]
    end

    subgraph Rec["One reconcile (one transaction)"]
        R1["Now() from the database"] --> R2["LockRun: SELECT FOR UPDATE"]
        R2 --> R3{"Run completed?"}
        R3 -- "yes" --> R4["Recompute status if stale, end"]
        R3 -- "no" --> R5["load: stages, jobs, dispatches<br/>(current rows only)"]
        R5 --> R6["decide(snapshot): pure function<br/>of rows and the clock"]
        R6 --> R7{"Any actions?"}
        R7 -- "no" --> R9
        R7 -- "yes" --> R8["apply, reload, compare"]
        R8 --> R8b{"Changed, and fewer than 32 passes?"}
        R8b -- "yes" --> R6
        R8b -- "no" --> R9["Recompute git status in a savepoint<br/>if the status, waiting reason or first start changed"]
        R9 --> R10["Reset failure count, commit"]
        R10 --> R11["After commit: hand HttpRequest attempts<br/>to the 16 server workers"]
    end

    N4 --> R1
    L3 -. "starts" .-> N4
    R10 -- "error" --> E1["Failure counted unless context canceled,<br/>deadlock, serialization or unique violation.<br/>After 10 in a row: run Failed,<br/>queued dispatches canceled, running ones flagged"]
```

## 4b. Scheduler stages, jobs and dispatches

PNG: [flowcharts-detailed-04b-scheduler-stages-jobs.png](diagrams/flowcharts-detailed-04b-scheduler-stages-jobs.png)

Shows what `decide` does inside a run: the stage graph with its conditions, the stage gate, the
job expander that makes one `run_jobs` row per leg or slot, and the three job kinds. A job of kind
`job` and a deployment create `dispatches` rows for agents. A job of kind `server` never has a
dispatch: the leader runs its steps. Follows `internal/server/scheduler/decide.go`,
`gate.go`, `jobs.go`, `deploy.go`, `server.go`, `httpworker.go` and
`internal/server/store/jobs.go`.

```mermaid
flowchart TD
    Q0["Run queued"] --> Q1{"Plan readable?"}
    Q1 -- "no" --> QF(["opFailRun: Failed with diagnostic"])
    Q1 -- "yes" --> Q2{"Cancel requested before start?"}
    Q2 -- "yes" --> QS(["opSkipRun: all stages Skipped, run Canceled"])
    Q2 -- "no" --> Q3{"Fork PR and not authorized?"}
    Q3 -- "yes" --> QW(["opWait: waiting_reason fork"])
    Q3 -- "no" --> SR["opStartRun: a pending run_stages row per stage,<br/>PlanJobs: a run_jobs row per instance, run running"]

    SR --> X["Job expander (PlanJobs)"]
    X --> X1["single job: one instance"]
    X --> X2["matrix: one instance per leg (leg name)"]
    X --> X3["parallel N: instances 1 to N"]
    X --> X4["deployment: one instance, kind deployment"]
    X --> X5["pool server: one instance, kind server"]

    SR --> G1["Stage pending: dependsOn all completed?"]
    G1 -- "no" --> G1
    G1 -- "yes" --> G2{"Manual trigger and not started by a user?"}
    G2 -- "yes" --> GW(["waiting (manual)"])
    G2 -- "no" --> G3["Evaluate stage condition<br/>(default succeeded)"]
    G3 -- "false" --> GS(["Stage Skipped"])
    G3 -- "error" --> GF(["Stage Failed with issue"])
    G3 -- "true" --> GA["Stage gate (environment and secure file checks, see 7a)"]
    GA --> GR["Stage running"]

    GR --> J1["Job instance pending: job dependsOn final?"]
    J1 --> J2["Evaluate job condition"]
    J2 -- "false" --> JS(["Instance Skipped"])
    J2 -- "true" --> J3{"kind"}

    J3 -- "job" --> JA["throttled by maxParallel?<br/>variables, pool exists, fork agent rule,<br/>connections re-checked"]
    JA --> JB["Insert dispatch: pool, demands = job demands + task manifest demands,<br/>timeouts, job message"]
    J3 -- "deployment" --> JD["runOnce or rolling, targets and batches (see 7b)"]
    J3 -- "server" --> JV["Leader runs the steps each reconcile:<br/>Wait@1, ManualApproval@1, ManualPause@1,<br/>HttpRequest@1 via the 16-worker pool"]
    JV --> JV2["HttpRequest result stored in run_server_results,<br/>a later reconcile reads it. ManualApproval and<br/>ManualPause write approvals rows of kind manual"]

    JB --> JC["advanceJob: instance completes when its dispatch is finished"]
    JD --> JC2["advanceDeployment: halt, next batch,<br/>on_failure or on_success hooks"]
    JC --> ST["All instances completed: opCompleteStage,<br/>worst result, release approvals and locks"]
    JC2 --> ST
    JV2 --> ST
    ST --> RUN["All stages final: opFinishRun,<br/>worst result, run_finished event queued"]
```

## 4c. Run states

PNG: [flowcharts-detailed-04c-run-states.png](diagrams/flowcharts-detailed-04c-run-states.png)

Shows the lifecycle of a run as the code defines it. `runs.status` is `queued`, `running` or
`completed`. A completed run always has a `result`; the other two never do (a table check). The
waiting reason is a column on a running or queued run (`fork`, `manual`, `approval`). Results are
`Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled`. Follows
`migrations/0003_git.sql`, `migrations/0004_scheduler.sql`, `migrations/0007_checks.sql`,
`internal/protocol/protocol.go`, `internal/server/scheduler/decide.go` and
`internal/server/store/attempts.go`.

```mermaid
stateDiagram-v2
    [*] --> queued : run row created
    queued --> completed : compile failed, result Failed
    queued --> completed : canceled before start, result Canceled
    queued --> queued : waiting_reason fork until runs.authorize
    queued --> running : opStartRun
    running --> running : waiting_reason manual or approval
    running --> completed : every stage final, worst result
    running --> completed : cancel requested, result Canceled
    running --> completed : 10 failed reconciles, result Failed
    completed --> running : rerun of a stage, attempt plus 1
    completed --> [*]
```

## 4d. Stage states

PNG: [flowcharts-detailed-04d-stage-states.png](diagrams/flowcharts-detailed-04d-stage-states.png)

Shows `run_stages.status`: `pending`, `waiting`, `running`, `completed`. A stage waits for a
person (`manual`), for an approval (`approval`) or for an environment lock (`lock`). A completed
stage has a result, including `Skipped`. A rerun adds a new row with a higher `attempt` and marks
the old row `superseded_at`. Follows `migrations/0004_scheduler.sql`, `migrations/0007_checks.sql`,
`migrations/0013_attempts_leases_favourites_logs.sql`, `internal/server/scheduler/decide.go` and
`internal/server/scheduler/gate.go`.

```mermaid
stateDiagram-v2
    [*] --> pending : opStartRun makes the rows
    pending --> waiting : manual trigger, waiting_reason manual
    pending --> completed : condition false, result Skipped
    pending --> completed : condition error, result Failed
    pending --> waiting : gate needs approval or lock
    pending --> running : gate passed
    waiting --> waiting : tick re-runs the gate
    waiting --> running : user started it, or approved, or lock free
    waiting --> completed : approval expired, result Skipped
    waiting --> completed : approval rejected, result Failed
    waiting --> completed : run canceled, result Skipped
    running --> completed : all instances final, worst result
    completed --> [*]
    completed --> superseded : rerun sets superseded_at
    superseded --> [*]
```

## 4e. Dispatch states

PNG: [flowcharts-detailed-04e-dispatch-states.png](diagrams/flowcharts-detailed-04e-dispatch-states.png)

Shows `dispatches.status`: `queued`, `running`, `finished`. A finished dispatch has a result
(`Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled`, `Skipped`) and may carry an issue code
the server sets: `AgentLost`, `TimedOut`, `AgentDisabled`, `TargetRemoved`, `SecretMissing`,
`ConnectionMissing`, `PoolNotAllowed`. A claim that never started goes back to `queued` up to three times. Follows
`migrations/0002_agents.sql`, `internal/server/store/dispatches.go`, `internal/server/store/agents.go`
(Heartbeat), `internal/server/watchdog/watchdog.go` and `internal/protocol/protocol.go`.

```mermaid
stateDiagram-v2
    [*] --> queued : scheduler inserts the row
    [*] --> finished : inserted already final (Skipped batch, TargetRemoved)
    queued --> running : agent claim, FOR UPDATE SKIP LOCKED, job token set
    queued --> finished : run canceled or approval hook expired
    queued --> finished : AgentDisabled, TargetRemoved or PoolNotAllowed
    queued --> finished : pinned agent offline 5 min, AgentLost
    queued --> finished : claim cannot open a secret or connection
    running --> running : first heartbeat sets started_at
    running --> queued : claimed but never started within 30 s, requeues plus 1
    running --> finished : requeued 3 times, AgentLost
    running --> finished : agent posts complete
    running --> finished : agent offline or stopped reporting, AgentLost
    running --> finished : past timeout_at and the cancel grace, TimedOut
    running --> finished : run canceled before start, Canceled
    finished --> [*]
```

## 5a. Agent protocol: register, heartbeat and claim

PNG: [flowcharts-detailed-05a-agent-register-claim.png](diagrams/flowcharts-detailed-05a-agent-register-claim.png)

Shows the first half of the agent protocol. All paths are under `/api/agent/v1`. Every call is
made by the agent. Registration carries the registration token and a new Ed25519 public key in its body.
The agent signs an assertion to obtain a one-hour access token (`mza_`) for later calls, and every
call about a dispatch also carries the job token (`mzj_`).
Secrets and connections are opened at claim time and exist only in that one reply. Follows
`internal/server/api/agentapi.go`, `internal/server/dispatcher/claim.go`,
`internal/server/store/agents.go`, `internal/agent/run.go` and `internal/protocol/protocol.go`.

```mermaid
sequenceDiagram
    autonumber
    participant A as minzo-client
    participant S as minzo-server (any replica)
    participant DB as PostgreSQL

    Note over A,S: Base path /api/agent/v1. The agent always dials out.
    A->>S: register (token mz_, public key, name, pool, environments, OS, capabilities)
    S->>DB: lock token row, check expiry, uses and allowed pools
    S->>DB: upsert agent by pool and name, join environments, audit agent.register
    S-->>A: agentId, poolId, heartbeatSeconds 10, pollWaitSeconds 30
    Note over A: Private key is stored in agent.key, PATH and selected variables in env.json
    A->>S: token (agentId, issued/expiry times, Ed25519 signature)
    S-->>A: one-hour access token mza_

    loop every 10 s while running
        A->>S: heartbeat (status idle or busy, dispatchId, capabilities until accepted)
        S->>DB: online = true, start the reported dispatch
        S->>DB: requeue or fail claims the agent does not report
        S-->>A: cancel list and drain flag
    end

    Note over A: Polling starts after the first accepted heartbeat
    loop long-poll
        A->>S: jobs/next?wait=30
        S->>DB: QueuedCandidates for the pool (oldest 100)
        S->>S: match demands against capabilities in Go
        S->>DB: claim one: FOR UPDATE SKIP LOCKED, status running, job token hash
        alt secrets or connections named by the job
            S->>DB: open variable group and run secrets, open connection auth
            Note over S,DB: A fork run's dispatch gets neither
        end
        alt nothing queued for this agent
            S-->>A: 204 after 30 s, or when LISTEN mz_dispatch wakes the poll
        else claimed
            S-->>A: job message with jobToken, steps, variables, secrets, connections
        end
    end
```

## 5b. Agent protocol: running a job

PNG: [flowcharts-detailed-05b-agent-running-a-job.png](diagrams/flowcharts-detailed-05b-agent-running-a-job.png)

Shows what the agent sends while a job runs and when it ends. Records for `Initialize job`
(seq 0) and `Finalize job` (the last seq) are sent in a post of their own. If an older server
rejects the new `kind` and `inputs` fields, or rejects the two standard records, the agent drops
them and goes on; it warns once. Log lines go to a spool file first, so a server outage loses
none. Follows `internal/agent/executor/report.go`, `internal/agent/executor/spool.go`,
`internal/agent/executor/checkout.go`, `internal/agent/client.go` and
`internal/server/gitproxy/proxy.go`.

```mermaid
sequenceDiagram
    autonumber
    participant X as Executor
    participant R as Job reporter and spool
    participant S as minzo-server
    participant G as Git proxy and mirror

    X->>R: record seq 0 Initialize job (kind init), running
    R->>S: dispatches/id/timeline (standard records in their own post)
    alt old server rejects standard records
        R->>R: noStd: stop sending them, warn once
    end
    X->>G: checkout: git fetch /api/agent/v1/git/dispatchId/alias.git, X-Job-Token
    Note over G: protocol v2 fetch only, wants must be the SHA the run pinned
    G-->>X: pack from the mirror

    loop for each step
        X->>R: record running (kind, resolved inputs)
        R->>S: timeline records
        alt old server rejects kind and inputs
            R->>S: same records again without kind and inputs
            R->>R: noKind: later records go without them, warn once
        end
        X->>R: masked output lines (spool _spool/dispatchId.jsonl)
        R->>S: dispatches/id/logs (batches, up to 1000 lines, idempotent by line number)
        X->>R: secret variable set by a step
        R->>S: dispatches/id/variables
        X->>R: record completed with result and issues
    end

    X->>R: post-job steps, then record Finalize job (kind finalize)
    R->>S: flush records, variables, spooled lines
    X->>S: dispatches/id/complete (result, outputs, issues)
    S->>S: mask outputs and issues, clear the job token
    S-->>X: 204
    Note over S: A 401 on any job call (token revoked) kills the job on the agent
    Note over R,S: 404, 405, 408, 429, 5xx and network errors retry with backoff
```

## 5c. Agent protocol: artifacts and cache

PNG: [flowcharts-detailed-05c-agent-artifacts-cache.png](diagrams/flowcharts-detailed-05c-agent-artifacts-cache.png)

Shows the two flows that move bytes. The agent asks the server for a presigned URL and then talks
to the object store directly, so the server never carries artifact bytes. The server checks the
stored size on commit and keeps the sha256. The cache works the same way and is refused for a fork
run. Follows `internal/server/api/artifacts.go`, `internal/server/api/cache.go`,
`internal/server/objects/` and `internal/agent/executor/artifacts.go`, `cache.go`.

```mermaid
sequenceDiagram
    autonumber
    participant A as minzo-client
    participant S as minzo-server
    participant O as Object store
    participant DB as PostgreSQL

    Note over A,S: Publish
    A->>A: tar.gz the files, compute sha256 and size
    A->>S: artifacts/presign (op put, artifact name, size)
    S->>DB: MarkUpload (limits: 100 uploads per dispatch, name rules)
    S-->>A: presigned PUT URL, valid 15 min
    A->>O: PUT archive
    A->>S: artifacts/commit (artifact, sha256, size, properties)
    S->>O: stat the object, size must match
    S->>DB: insert artifacts row (insert-only, one name per run and attempt)

    Note over A,S: Download
    A->>S: artifacts/resolve (buildType, project, definition, version, artifact)
    S->>DB: pick the run by the rules, check project, fork and redeploy rules
    S-->>A: runId, buildNumber, artifacts not pruned
    A->>S: artifacts/presign (op get, artifact, runId)
    S-->>A: presigned GET URL
    A->>O: GET archive
    A->>A: verify sha256, then extract

    Note over A,S: Cache (PipelineCache@1)
    A->>S: cache/restore (key, restoreKeys)
    S->>DB: cache_entries by pipeline and scope (branch)
    S-->>A: URL and key, or none
    A->>O: GET entry
    A->>S: cache/save (key, size) in the post-job step
    S-->>A: presigned PUT URL (first save of a key wins)
    A->>O: PUT entry
    A->>S: cache/commit
    S->>DB: insert cache_entries row
```

## 6a. Job execution inside the agent

PNG: [flowcharts-detailed-06a-agent-job-execution.png](diagrams/flowcharts-detailed-06a-agent-job-execution.png)

Shows what `executor.Run` does for one claimed job: the workspace, the standard records, the step
loop with conditions, retries and timeouts, and how cancel, stop and kill are handled. The job
result is the worst step result, `Canceled` after a cancel, and `Failed` when the agent was
stopped. Follows `internal/agent/executor/executor.go`, `control.go` and `joblog.go`.

```mermaid
flowchart TD
    J0["Job message decoded.<br/>Masker built from secrets, job token, agent access,<br/>connection auth"] --> J1["Reporter and spool created"]
    J1 --> J2["Record 0: Initialize job"]
    J2 --> J3["prepare: variables, secrets, read-only names,<br/>empty _temp, folders _work/definitionId/s, a, b,<br/>TestResults, _tool, workspace.clean"]
    J3 -- "fails" --> JF["Result Failed, issue added"]
    J3 --> J4["Step loop"]
    J4 --> S0{"Cancel seen?"}
    S0 -- "yes, first time" --> S1["Kill running processes,<br/>wait for records within the cancel budget"]
    S0 -- "no" --> S2
    S1 --> S2{"Stop or kill signal?"}
    S2 -- "yes" --> S3["Job is cut: result Failed, 'agent stopped'"]
    S2 -- "no" --> S4["Evaluate step condition<br/>(default succeeded)"]
    S4 -- "false" --> S5["Record Skipped"]
    S4 -- "true" --> S6["Record running, Starting block in the log"]
    S6 --> S7["runStep: up to retryCountOnTaskFailure + 1 attempts"]
    S7 --> S8{"Attempt ended by"}
    S8 -- "runner returned" --> S9["Result Succeeded, SucceededWithIssues or Failed"]
    S8 -- "step timeout" --> S10["Failed, 'timed out after N minutes'"]
    S8 -- "cancel, budget end or kill" --> S11["Canceled"]
    S9 --> S12["continueOnError turns Failed into SucceededWithIssues"]
    S10 --> S12
    S11 --> S12
    S12 --> S13["apply effects: variables, outputs, secrets (masker grows),<br/>prependpath, issues"]
    S13 --> S14["Record completed, Finishing block"]
    S14 --> J4
    J4 -- "no more steps" --> P0["Post-job steps run as ordinary steps<br/>(PipelineCache save: kind post)"]
    P0 --> P1["Kill leftover processes"]
    P1 --> P2["Record Finalize job: empty _temp, list outputs,<br/>count errors and warnings"]
    P2 --> P3["Flush the reporter"]
    P3 --> P4{"Server answered 401?"}
    P4 -- "yes" --> P5(["Send nothing more, including complete"])
    P4 -- "no" --> P6["complete: result, masked outputs (64 KiB),<br/>masked issues"]
    S3 --> P1
    JF --> P1

    subgraph Ctl["Signals (Control)"]
        C1["Cancel: heartbeat lists the dispatch,<br/>or the job timeout elapsed"]
        C2["Stop: first stop signal, 4 min grace"]
        C3["Kill: second stop signal, Windows shutdown,<br/>or a 401 on a job call"]
    end
```

## 6b. Steps, logging commands and masking

PNG: [flowcharts-detailed-06b-agent-steps-logging.png](diagrams/flowcharts-detailed-06b-agent-steps-logging.png)

Shows which runner a step uses and what happens to every output line. The runner is chosen from a
map keyed `Name@Major`; a checkout step has its own runner. Each line a script prints goes through
the parser and then the masker. A secret set by a command is added to the masker before the line
that carries it is written. Follows `internal/agent/executor/tasks.go`, `checkout.go`,
`logcmd.go`, `stdlog.go`, `proc.go` and `internal/mask/`.

```mermaid
flowchart LR
    ST["Step in the job message<br/>(kind, task name and version)"] --> K{"taskKey"}
    K -- "checkout" --> CO["checkout: init, fetch the pinned SHA<br/>through the git proxy, depth, sparse,<br/>clean, job token in git env"]
    K -- "CommandLine@1, BashScript@1,<br/>PowerShellScript@1, PythonRun@1" --> SC["Script runners: write the script to _temp,<br/>start a process in its own group<br/>(Job Object on Windows)"]
    K -- "ArtifactPublish@1, ArtifactDownload@1,<br/>SecureFileDownload@1" --> AR["Artifact and secure file runners<br/>(presign, archive, sha256 check)"]
    K -- "FileCopy@1, FileDelete@1,<br/>FileArchive@1, FileExtract@1" --> FI["File runners (in process)"]
    K -- "PipelineCache@1, ConfigTransform@1" --> CF["Cache and config transform<br/>(XDT engine in Go)"]
    K -- "Docker@1, ComposeServices@1" --> DK["Container runners, per-job<br/>container config, Linux agents"]
    K -- "IISSiteDeploy@1, IISSiteManage@1" --> IS["IIS runners over appcmd, Windows only"]
    K -- "HttpRequest@1" --> HT["HTTP runner (internal/httptask)"]
    K -- "unknown" --> NA["Failed: not available on this agent"]

    SC --> LN
    CO --> LN
    DK --> LN
    IS --> LN
    LN["Each stdout or stderr line"] --> PA["parseLogCmd"]
    PA --> P1{"Line starts with"}
    P1 -- "ci logging command<br/>task.setvariable, setsecret, logissue,<br/>complete, prependpath, setprogress" --> P2["Command recorded as an effect"]
    P1 -- "formatting line<br/>group, endgroup, section, warning,<br/>error, debug, command" --> P3["Kept for the viewer.<br/>debug lines only if System.Debug"]
    P1 -- "other ci commands (upload, build.*)" --> P4["Ignored with a warning"]
    P1 -- "plain text" --> P5["Text line"]
    P2 --> M0
    P3 --> M0
    P5 --> M0
    M0["setsecret or isSecret: add the value<br/>to the masker first"] --> M1["Masker.MaskLine: one replacer over each secret,<br/>its base64 and URL-escaped form, longest first"]
    M1 --> M2["Spool line: _spool/dispatchId.jsonl,<br/>line cut at 32 KiB"]
    M2 --> M3["Uploader: batches to dispatches/id/logs"]
    M3 --> M4["Server masks again with the same package<br/>before it stores log_lines"]
    P2 --> E1["Effects applied after the attempt:<br/>variable (output needs a step name),<br/>read-only names refused, issue added,<br/>task.complete sets the result"]
```

## 7a. Deployment: the stage gate

PNG: [flowcharts-detailed-07a-deployment-gate.png](diagrams/flowcharts-detailed-07a-deployment-gate.png)

Shows the checks a stage passes before its deployment jobs start. The checks belong to the
environment and run in their stored order (`environment_checks.ordinal`); the order here is the
usual one. The lock is always taken last. An approval is a row in `approvals`; a decision is a row
in `approval_decisions`. Follows `internal/server/scheduler/gate.go`, `internal/server/checks/checks.go`,
`internal/server/api/approvals.go`, `internal/server/store/approvals.go` and
`internal/server/scheduler/jobs.go` (fork rule).

Since migration 0082 the gate then checks each secure file the stage's enabled task steps name,
deployment or not: the file must permit the pipeline, then its own checks run in their stored order
(`secure_file_checks.ordinal`). Approvals are asked one at a time, so a stage waits for an
environment's approval before a file's. The agent's fetch judges the file again (`api/jobroutes.go`).

```mermaid
flowchart TD
    G0["Stage is ready (opStartStage)"] --> G1["ChecksOf each environment the stage's<br/>deployment jobs name, first-named order"]
    G1 --> C1["branch_control: source branch<br/>in allowedBranches?"]
    C1 -- "no" --> FAIL
    C1 --> C2["required_template: Plan uses a template<br/>from repository, paths and refs allowed?"]
    C2 -- "no" --> FAIL
    C2 --> C3{"approval: row for this stage and environment?"}
    C3 -- "none" --> C4["CreateApproval (pending,<br/>expires_at = now + timeoutMinutes)"]
    C4 --> WAITA(["Stage waiting, reason approval.<br/>Run waiting_reason approval"])
    C3 -- "pending, not expired" --> WAITA
    C3 -- "pending but past expires_at,<br/>or expired" --> EXP(["ExpireApproval, audit approval.expire.<br/>Stage Skipped with a warning"])
    C3 -- "rejected" --> FAIL
    C3 -- "approved" --> C5["Release pending approvals of removed checks"]
    C5 --> S1["FileRulesOf each secure file the stage's enabled<br/>task steps name (a $(var) name is left to the fetch)"]
    S1 --> S2{"Pipeline permitted on the file?"}
    S2 -- "no" --> FAIL
    S2 -- "yes" --> S3["branch_control of the file"]
    S3 -- "no" --> FAIL
    S3 --> S4{"approval: row for this stage and file?"}
    S4 -- "none" --> S5["CreateApproval, kind secureFile"]
    S5 --> WAITA
    S4 -- "pending, not expired" --> WAITA
    S4 -- "past expires_at, or expired" --> EXP
    S4 -- "rejected" --> FAIL
    S4 -- "approved, or no approval check" --> C6["exclusive_lock: LockAvailable<br/>(environment_locks, one row per environment)"]
    C6 -- "taken by another run" --> LB{"lockBehavior runLatest?"}
    LB -- "yes" --> LC["CancelLockWaiters: older waiting runs"]
    LB -- "no" --> WAITL
    LC --> WAITL(["Stage waiting, reason lock.<br/>Re-checked on every 2 s tick"])
    C6 -- "free" --> TL["TakeLocks"]
    TL --> RUN(["Stage running"])
    FAIL(["Stage completed Failed or Skipped<br/>with the check's message"])

    subgraph DEC["A person decides (POST /api/approvals/id/approve or reject)"]
        D1["Gate: approvals.view (and approvals.decide for an environment or secure file approval)"] --> D2["Under the run lock, then the approval lock"]
        D2 --> D3{"Pending, not due, run not canceling?"}
        D3 -- "no" --> D4(["409 not_pending"])
        D3 -- "yes" --> D5{"Listed approver by approverRoles or approverUsers?"}
        D5 -- "no" --> D6(["403 approver"])
        D5 -- "yes" --> D7{"Requester and allowRequester is false?"}
        D7 -- "yes" --> D8(["409 requester: self-approval refused"])
        D7 -- "no" --> D9{"Already decided?"}
        D9 -- "yes" --> D10(["409"])
        D9 -- "no" --> D11["Insert approval_decisions.<br/>Reject needs a comment and ends it.<br/>minApprovals approves end it approved"]
    end
    D11 -. "next 2 s tick" .-> C3

    subgraph FORK["Fork pull request runs"]
        F1["Run waits for runs.authorize"] --> F2["Dispatch gets no secrets or connections"]
        F2 --> F3["Claim only by an agent that is a resource of no<br/>environment outside the stage's own (fork_environments),<br/>itself or through its pool"]
    end
```

## 7b. Deployment: batches, agent loss and redeploy

PNG: [flowcharts-detailed-07b-deployment-batches-loss-redeploy.png](diagrams/flowcharts-detailed-07b-deployment-batches-loss-redeploy.png)

Shows how a deployment job rolls out. A deployment without a resource type runs one lifecycle
dispatch in its pool. A VM or pool deployment snapshots its targets, then creates dispatches batch
by batch, each pinned to a target's agent. A VM target is an agent that joined the environment. A
pool target is an enabled agent of a pool resource, with the tags it registered with. A
failed batch halts the rollout, and the watchdog turns a lost agent into the same failure. Follows
`internal/server/scheduler/deploy.go`, `internal/server/watchdog/watchdog.go`,
`internal/server/store/agents.go` and `internal/server/api/artifacts.go`.

Redeploy was removed on 2026-12-09, and `internal/server/runs/redeploy.go` no longer exists, so
the chart no longer has its redeploy part. To deploy an earlier build again, rerun its deploy stage
([8. Attempts and rerun](#8-attempts-and-rerun)). The PNG still shows the redeploy part, and lacks
the pool branch and `offlineTargets`, until it is made again from this source.

```mermaid
flowchart TD
    D0["Deployment instance starts"] --> D1{"Environment resource type"}
    D1 -- "none" --> D2["One lifecycle dispatch in the job's pool"]
    D1 -- "virtualMachine" --> D3["snapshotTargets: agent resources<br/>matching tags, resourceName, resourceId,<br/>sorted by name"]
    D1 -- "pool" --> P1["snapshotTargets: each agent of the pool resources.<br/>resourceName, resourceId pick the pool resource.<br/>Tags: the ones each agent registered with.<br/>Sorted by agent name"]
    D3 --> D4{"Targets"}
    P1 --> D4
    D4 -- "none left, or one offline with offlineTargets fail,<br/>or every target offline" --> DF(["Instance Failed before any dispatch"])
    D4 -- "agent disabled" --> D5["Left out with a warning"]
    D4 -- "offline, offlineTargets skip" --> D7["Skipped row in batch 1, warning target offline.<br/>Not counted in batchSize"]
    D4 --> D6["batchSize: runOnce = all targets,<br/>rolling = maxParallel number or percent,<br/>1 to N"]
    D6 --> B1["createBatch k: a dispatch per target,<br/>pinned to its agent and resource, hook lifecycle,<br/>batch_no k, steps preDeploy, deploy,<br/>routeTraffic, postRouteTraffic"]
    B1 --> B2{"Target still the agent's resource,<br/>or its pool's?"}
    B2 -- "no" --> B3["Row inserted Failed, TargetRemoved"]
    B2 -- "yes" --> B4["Agent claims and runs"]
    B4 --> B5{"Every dispatch of batch k final?"}
    B3 --> B5
    B5 -- "all passed, more targets" --> B1
    B5 -- "any failed" --> HALT["HaltedBatch = k.<br/>Later targets inserted Skipped (batch k failed)"]
    B5 -- "all passed, last batch" --> OK["on_success hook dispatches<br/>on each target's agent"]
    HALT --> OF["on_failure hook for the failed targets,<br/>waits up to one job timeout for its agent"]
    OK --> END
    OF --> END(["Instance completes with the worst result.<br/>SucceededWithIssues at best if a target was skipped"])
    B4 -. "agent dies" .-> WD

    subgraph WDG["Watchdog (leader, every 15 s)"]
        WD["Agent heartbeat older than 45 s: online = false<br/>(not during the grace after a gap)"] --> W2["FailOrphaned: running dispatches Failed, AgentLost"]
        W2 --> W3["FailPinnedToOffline: queued pinned dispatches<br/>after 5 min offline, AgentLost"]
        W3 --> W4["FailPinnedToDisabled: AgentDisabled.<br/>FailTargetRemoved: TargetRemoved.<br/>FailPoolNotAllowed: PoolNotAllowed"]
        W4 --> W5["FlagTimedOut: past timeout_at, cancel flagged.<br/>FailCancelTimedOut: past the cancel grace, TimedOut"]
    end
    W2 -. "same failure, so the halt rule applies" .-> B5
```

## 8. Attempts and rerun

PNG: [flowcharts-detailed-08-attempts-rerun.png](diagrams/flowcharts-detailed-08-attempts-rerun.png)

Shows what a rerun of a stage writes. The old stage row and its job rows get `superseded_at`.
New rows are made with a higher `attempt`. In mode `failed`, job instances that passed are
copied across as completed rows with `carried_from_job_id`. Skipped dependents are re-attempted
too. The scheduler, the status outbox, locks and every list read only rows with
`superseded_at IS NULL`, so the reconcile loop is unchanged. One partial unique index,
`run_stages_current_key (run_id, name) WHERE superseded_at IS NULL`, keeps one current stage per
name; artifacts are unique per run, name and attempt. Follows
`migrations/0013_attempts_leases_favourites_logs.sql`, `internal/server/api/rerun.go`,
`internal/server/store/attempts.go` and `internal/server/runs/finished.go`.

```mermaid
flowchart TD
    U0["POST /api/runs/id/stages/name/rerun<br/>body mode: stage, failed or all<br/>needs runs.rerun"] --> U1["changeRun: access check, one transaction"]
    U1 --> U2["RerunStage: LockRun"]
    U2 --> U3{"Rules"}
    U3 -- "fork PR not authorized" --> RF1(["409 fork_not_authorized"])
    U3 -- "run still open and attempt above 1" --> RF2(["409 rerun_in_progress"])
    U3 -- "run not completed" --> RF3(["409 run_not_finished"])
    U3 -- "Plan unreadable" --> RF4(["409 plan_unavailable"])
    U3 -- "stage not completed or Skipped" --> RF5(["409 stage_not_rerunnable"])
    U3 -- "mode failed and no Failed or Canceled job" --> RF6(["409 no_failed_jobs"])
    U3 --> U4["RerunBlocks: does a stage this one reads from,<br/>outside the redo set, have a dispatch with purged logs<br/>or a pruned artifact?"]
    U4 -- "yes" --> RF7(["409 inputs_gone:<br/>Retention removed the logs, variables or artifacts"])
    U4 -- "no" --> U5["redoSet: the stage and every transitive<br/>dependent that ended Skipped"]
    U5 --> U6["For each stage in the set:<br/>UPDATE run_stages SET superseded_at,<br/>UPDATE run_jobs SET superseded_at,<br/>INSERT run_stages with attempt + 1"]
    U6 --> U7["CreateJobs from the Plan (PlanJobs)<br/>with the attempt of the new stage row"]
    U7 --> U8{"mode"}
    U8 -- "failed" --> U9["Copy each passed instance as completed,<br/>carried_from_job_id = the row that really ran it"]
    U8 -- "stage or all" --> U10["Full new attempt"]
    U9 --> U11
    U10 --> U11["Reopen the run: status running, result NULL,<br/>finished_at NULL, cancel cleared,<br/>status_stale true, attempt + 1,<br/>first_finished_at kept"]
    U11 --> U12["Audit run.rerun (stage, mode, attempt, cascaded)"]
    U12 --> U13["202 with the run and the new attempt"]

    U11 -. "trigger runs_ci_run_attempt:<br/>NOTIFY mz_run" .-> E1["Scheduler reconciles the run again.<br/>New approvals, new lock pass"]
    E1 --> E2["Run finishes again: result may change.<br/>queue run_waiting, not run_finished,<br/>so downstream pipelines do not start twice"]
    E2 --> E3["status_stale makes the next reconcile<br/>post the new state to the git host"]
```

## 9a. Retention: leases and the pruner

PNG: [flowcharts-detailed-09a-retention-leases-pruner.png](diagrams/flowcharts-detailed-09a-retention-leases-pruner.png)

Shows why a run keeps its artifacts and logs, and what the leader deletes. A pin is a row in
`run_leases`. The other leases are derived by one SQL fragment, `derivedLeases`, shared by the
pruner and the leases screen, so the two cannot disagree. The artifact pruner runs at each term
start and then daily, the run pruner hourly. The windows are settings in the database
(`retention_settings`, `retention_policies`). Follows `internal/server/store/leases.go`, `internal/server/store/prune.go`,
`internal/server/store/logs.go`, `internal/server/retention/retention.go`,
`internal/server/retention/artifacts.go`, `internal/server/retention/runs.go`,
`internal/server/store/retention.go` and `internal/server/api/leases.go`.

```mermaid
flowchart TD
    subgraph Lease["Why a run is kept"]
        L1["pin: row in run_leases<br/>POST /api/runs/id/leases (runs.retain),<br/>one per user, 100 per pipeline,<br/>run must be completed"]
        L2["recent: the newest Succeeded runs of the pipeline,<br/>as many as artifact_keep_runs (10 by default)"]
        L3["environment: the newest run whose deployments<br/>to an environment all passed, and the run of each<br/>resource's newest passed lifecycle dispatch"]
        L6["environment_keep: the next newest such runs,<br/>up to the environment's keep releases"]
        L4["redeploy_source: a redeploy run points to it"]
        L5["pinned_resource: a kept, redeploy-source<br/>or unfinished run pins it as a pipeline resource"]
    end

    L1 --> HELD
    L2 --> HELD
    L3 --> HELD
    L6 --> HELD
    L4 --> HELD
    L5 --> HELD["Run is held"]

    subgraph ArtPass["Artifact pruner (leader, daily)"]
        A1["PruneCandidates: runs finished more than<br/>artifact_days ago (30 by default) with unpruned artifacts,<br/>not held, no pin, run completed"] --> A2["Per run: transaction, LockRun"]
        A2 --> A3{"Pin, redeploy source, or pinned by an<br/>unfinished or redeploy-source run? (read again under the lock)"}
        A3 -- "yes" --> A4(["skip"])
        A3 -- "no" --> A5["PruneRun: admin_prune sets pruned_at<br/>(the only update the trigger allows),<br/>object_deletions rows due now"]
        A5 --> A6["ExpireCache: cache_entries older than cacheDays (7 by default).<br/>EvictCache: least recently used beyond cacheMaxMb.<br/>Objects queued"]
        A6 --> A7["DueDeletions: delete each object from the store,<br/>failed ones stay due for the next pass"]
    end

    HELD -. "blocks" .-> A1

    subgraph RunPass["Run pruner (leader, hourly, needs a policy with keepRuns or keepDays)"]
        V1["RetentionCandidates: completed runs outside<br/>every limit that is set, not held, no pin"] --> V2["Per batch of 20: LockRun, run delete guard again"]
        V2 --> V3["DeleteRuns, one run.delete audit row each,<br/>one retention.pass row for the pass"]
        V3 --> V4["Sweep the due object deletions"]
    end

    HELD -. "blocks" .-> V1

    subgraph LogPass["Log purge (leader, daily). Window: the admin setting,<br/>else MZ_LOG_RETENTION_DAYS. 0 = never"]
        P1["PurgeCandidates: dispatches finished before the cutoff,<br/>logs_purged_at NULL, run has no pin"] --> P2["DeleteLogChunk: 10000 lines per statement"]
        P2 --> P3["FinishPurge: if the run is completed,<br/>delete run_variables and set logs_purged_at"]
    end
```

## 9b. Artifacts: publish

PNG: [flowcharts-detailed-09b-artifacts-publish.png](diagrams/flowcharts-detailed-09b-artifacts-publish.png)

Shows how an artifact row comes to exist. The `artifacts` table is insert-only: a trigger rejects
every update and delete, except `admin_prune` setting `pruned_at` once. Follows
`migrations/0006_artifacts.sql`, `internal/server/api/artifacts.go` and
`internal/server/store/artifacts.go`.

```mermaid
flowchart TD
    P1["presign put: name rules, size up to 5 GiB,<br/>100 uploads per dispatch"] --> P2["Key: project, pipeline, run id, artifact, dispatch id (tar.gz).<br/>MarkUpload records the intent"]
    P2 --> P3{"Name already committed in this run and attempt?"}
    P3 -- "yes" --> P4(["409 conflict with committedBy and sha256"])
    P3 -- "no" --> P5["Agent PUTs to the object store"]
    P5 --> P6["commit: stat object, size must match,<br/>insert artifacts row with sha256, properties"]
    P6 --> P7["Unique (run_id, lower name, attempt)"]
    P5 -. "never committed" .-> P8["Object removed later via object_deletions"]
```

## 9c. Artifacts: resolve

PNG: [flowcharts-detailed-09c-artifacts-resolve.png](diagrams/flowcharts-detailed-09c-artifacts-resolve.png)

Shows how a download step picks the run it reads. A redeploy run, made before redeploy was removed
on 2026-12-09, may only read pinned bytes: its source run, a pipeline resource, or a run id. Follows
`internal/server/api/artifacts.go` (`resolveArtifacts`, `pickRun`).

```mermaid
flowchart TD
    R1["resolve: buildType"] --> R2{"buildType"}
    R2 -- "current (default)" --> R3["The run itself, or for a redeploy run,<br/>its source run"]
    R2 -- "specific" --> R4["definition is required, same project.<br/>buildVersionToDownload decides"]
    R2 -- "other value" --> R5["pinnedRun: a pipeline resource of the run"]
    R4 --> R6{"Version"}
    R6 -- "specific" --> R7["pipelineId is a run id of that pipeline"]
    R6 -- "specificBuildWithTriggering and the run pinned one" --> R8["The run pinned in resources"]
    R6 -- "latest or latestFromBranch" --> R9{"This run a redeploy?"}
    R9 -- "yes" --> R10(["403: a redeploy deploys only pinned bytes"])
    R9 -- "no" --> R11["Newest run with an allowed result<br/>(Succeeded, optionally with issues or Failed)"]
    R3 --> R12
    R5 --> R12
    R7 --> R12
    R8 --> R12
    R11 --> R12["readableRun: same project, fork rules"]
    R12 --> R13["RunArtifacts, drop pruned ones"]
    R13 --> R14{"Named artifact pruned?"}
    R14 -- "yes" --> R15(["error: pruned by retention"])
    R14 -- "no" --> R16["Reply: runId, buildNumber, artifacts.<br/>Then presign get and download"]
```

## 10a. Authorization: gates of a request

PNG: [flowcharts-detailed-10a-authorization-gates.png](diagrams/flowcharts-detailed-10a-authorization-gates.png)

Shows the gates every `/api/*` request passes, in order. Authentication is a session cookie or an
API token (`mzt_`). The agent API is separate and accepts only agent credentials. Follows
`internal/server/api/server.go` (`gates`), `internal/server/auth/authenticator.go`,
`internal/server/rbac/route.go`, `internal/server/rbac/principal.go` and
`internal/server/rbac/catalogue.go`.

```mermaid
flowchart TD
    Q0["Request to /api/..."] --> Q1{"Route kind"}
    Q1 -- "public: login, sign-in steps,<br/>setup, org identity and logos" --> Q2["Needs header X-Requested-With: minzo<br/>(a logo image does not)"]
    Q1 -- "agent route under /api/agent/v1" --> AG["Agent gate: Authorization Bearer mza_<br/>(or mzs_ of an agent registered without a key).<br/>No cookie, no CSRF, no role"]
    Q1 -- "POST /api/hooks/id" --> HK["No session: the signature is the credential"]
    Q1 -- "other user route" --> A1["Authenticate"]
    A1 --> A2{"Credential"}
    A2 -- "Bearer mzt_ token" --> A3["Token hash lookup, ViaToken"]
    A2 -- "cookie __Host-mz_session" --> A4["Session hash lookup, idle and absolute limits<br/>of the sign-in policy (12 h, 7 days), ViaSession"]
    A2 -- "none or invalid" --> E401(["401"])
    A3 --> P1
    A4 --> P1["Principal: user with role assignments,<br/>judged by the cached role matrix"]
    P1 --> G1{"Session and a mutation without X-Requested-With: minzo?"}
    G1 -- "yes" --> E403a(["403 csrf"])
    G1 -- "no" --> G2{"must_change_password and the route is not pending-safe?"}
    G2 -- "yes" --> E403b(["password change due"])
    G2 -- "no" --> G2b{"MFA required, not set up yet,<br/>and the route is not pending-safe?"}
    G2b -- "yes" --> E403e(["403 mfa_enrolment_required"])
    G2b -- "no" --> G3{"SessionOnly route and the caller used a token?"}
    G3 -- "yes" --> E403c(["403 session_only"])
    G3 -- "no" --> G4["Project name in the path: resolve any case<br/>to the stored name (store.ProjectName)"]
    G4 --> G5["rbac.Require"]
    G5 --> G6{"Route permission"}
    G6 -- "Public or Authenticated" --> H
    G6 -- "Global judged" --> G7{"A global role holds it?"}
    G6 -- "path has p" --> G8{"A global role or a role in that project holds it?"}
    G6 -- "object route" --> G9{"Holds it globally or in some project?"}
    G7 -- "no" --> E403d(["403 missing permission"])
    G8 -- "no" --> E403d
    G9 -- "no" --> E403d
    G7 -- "yes" --> H
    G8 -- "yes" --> H
    G9 -- "yes" --> H["Handler (loads the item, then access: see 10b)"]
    H --> R1{"Refused with 403 or 409 by a signed-in caller?"}
    R1 -- "yes, a mutation" --> R2["access.denied audit row in its own transaction"]
```

## 10b. Authorization: item access and guards

PNG: [flowcharts-detailed-10b-authorization-access-guards.png](diagrams/flowcharts-detailed-10b-authorization-access-guards.png)

Shows the check a handler makes on one item, and the guards on role and user changes. A grant has
a scope, `all` or `own`. A caller who cannot see an item gets 404, so its existence is not leaked.
A caller who sees it but lacks the permission gets 403. Follows `internal/server/api/access.go`,
`internal/server/api/roles.go`, `internal/server/api/users.go` and `internal/server/rbac/principal.go`.

```mermaid
flowchart TD
    I0["Handler loaded an item of a project"] --> I1["Scope of the area's view permission<br/>in that project"]
    I1 --> I2{"None, or Own and the caller does not own it?"}
    I2 -- "yes" --> I3(["404 not found: the item does not exist for the caller"])
    I2 -- "no" --> I4["Scope of the action permission"]
    I4 --> I5{"Scope"}
    I5 -- "None" --> I6(["403 missing permission"])
    I5 -- "Own and not the owner" --> I7(["403 own_scope"])
    I5 -- "All, or Own and owner" --> I8(["Allowed"])

    I2 -.- O1["Owner = creator (created_by_user_id),<br/>or requester of a run,<br/>or a listed approver of an approval"]
    I8 ~~~ G0

    subgraph Guards["Guards on roles and users"]
        G0["Create, edit or delete a role,<br/>or assign roles to a user"] --> G1{"Caller holds every permission it gives,<br/>at the same or wider scope?"}
        G1 -- "no" --> G2(["403 escalation, missing ids listed"])
        G1 -- "yes" --> G3{"Change would leave no enabled user<br/>with a global Admin assignment?<br/>(disable, delete, role change)"}
        G3 -- "yes" --> G4(["409 last_admin"])
        G3 -- "no" --> G5["Applied, audited, rbac_state.version + 1"]
    end
    G5 ~~~ N1

    subgraph Names["Names at the edge"]
        N1["Project in a path: any case"] --> N2["store.ProjectName gives the stored spelling"]
        N3["Pool and environment names in a Plan"] --> N4["canonicalNames at compile time"]
        N5["Unique indexes use lower(name):<br/>projects, pools, environments, connections,<br/>pipelines, variable groups, secure files, folders"]
    end
```

## 10c. Authorization: role matrix across replicas

PNG: [flowcharts-detailed-10c-authorization-rbac-version.png](diagrams/flowcharts-detailed-10c-authorization-rbac-version.png)

Shows how a role change reaches every replica without a message bus. A role create, update or
delete raises `rbac_state.version` in its own transaction. Each request reads the user together
with that version. A replica whose cached matrix is older reloads it before it judges the
request. Follows `internal/server/rbac/cache.go`, `internal/server/store/roles.go` and
`migrations/0011_access.sql`.

```mermaid
sequenceDiagram
    autonumber
    participant Adm as Admin browser
    participant R1 as Replica 1
    participant DB as PostgreSQL
    participant R2 as Replica 2
    participant U as User browser

    Adm->>R1: edit a role (roles.edit)
    R1->>DB: update role_grants, rbac_state.version + 1, audit role.update
    R1-->>Adm: 200
    Note over R1: Replica 1 reloads at its next request
    U->>R2: any API call
    R2->>DB: read the user, with rbac_state.version
    DB-->>R2: user, version N+1
    alt cached matrix older than N+1
        R2->>R2: one reload at a time (mutex)
        R2->>DB: LoadMatrix: roles, role_grants
        R2->>R2: store the new matrix atomically
    end
    R2->>R2: judge the request with a matrix at least as new as the user's version
    R2-->>U: response
    Note over R2: admin has no role_grants rows: it holds every catalogue permission at all
```

## 11. Registration tokens

PNG: [flowcharts-detailed-11-registration-tokens-robots.png](diagrams/flowcharts-detailed-11-registration-tokens-robots.png)
(the image still shows the two kinds the token merge removed; it is regenerated with the next
diagram pass)

Shows the life of a registration token and what registration checks. Every token has an expiry
within 365 days, which an extension moves and a rotation resets; a token marked `own_agents_only`
can re-register only agents it registered itself. The value is shown once; only its SHA-256 is
stored. Follows `internal/server/api/regtokens.go`,
`internal/server/api/regtokens_renew.go`, `internal/server/store/regtokens.go`,
`internal/server/store/agents.go` (Register), `migrations/0011_access.sql` and
`migrations/0035_tokens_merge_robots.sql` (ADR 0056).

```mermaid
flowchart TD
    subgraph Life["Token life"]
        T1["POST /api/regtokens (regtokens.create)<br/>name, allowedPools, allowedEnvironments,<br/>autoCreate, startDisabled, ownAgentsOnly,<br/>maxUses, expiresAt within 365 days"] --> T2["Value mz_ shown once, hash stored"]
        T2 --> T3["POST /api/regtokens/id/renew (regtokens.renew)<br/>days 1 to 365, must extend, not revoked"]
        T2 --> T5["PUT /api/regtokens/id (regtokens.create, session only)<br/>pools, environments, hold, ownAgentsOnly, maxUses;<br/>no expiresAt, no autoCreate"]
        T2 --> T6["POST /api/regtokens/id/rotate (regtokens.rotate, session only):<br/>new hash and a fresh 365-day expiry,<br/>old value stops at once"]
        T2 --> T4["POST /api/regtokens/id/revoke (regtokens.revoke)"]
        T4 --> T7["DELETE /api/regtokens/id (regtokens.revoke):<br/>only a revoked token whose agents are all gone"]
    end

    subgraph Reg["Registration (POST /api/agent/v1/register)"]
        G1["Row locked: hash match, not revoked,<br/>not expired, uses below maxUses"] --> G2{"Found?"}
        G2 -- "no" --> E1(["401 unknown, revoked, expired or used up"])
        G2 -- "yes" --> G3{"Pool in allowedPools (any case)?"}
        G3 -- "no" --> E2(["403 pool not allowed"])
        G3 -- "yes" --> G4{"Pool exists?"}
        G4 -- "no, autoCreate on" --> G5["Create pool, auto_created, audit pool.create"]
        G4 -- "no, autoCreate off" --> E3(["404 pool does not exist"])
        G4 -- "yes" --> G6
        G5 --> G6["Each environment: project/environment,<br/>must be in allowedEnvironments and exist"]
        G6 --> G7["Upsert agent on (pool, lower name)"]
        G7 --> G8{"Agent name already exists?"}
        G8 -- "no" --> G9["Insert, enabled = not startDisabled"]
        G8 -- "yes, ownAgentsOnly off" --> G10["Takes over: new secret, offline,<br/>old running dispatches fail with AgentLost"]
        G8 -- "yes, ownAgentsOnly on" --> G11{"registration_token_id is this token?"}
        G11 -- "no" --> E4(["401 as unknown token: takeover refused"])
        G11 -- "yes" --> G10
        G9 --> G12["Replace environment_resources:<br/>delete the others, upsert named ones.<br/>None where the agent's pool is already a resource"]
        G10 --> G12
        G12 --> G13["uses + 1, last_used_at, audit agent.register<br/>or agent.reregister"]
    end

    T4 -. "stops new registrations only;<br/>registered agents keep their own secret" .-> G1
```

## 12. Audit chain

PNG: [flowcharts-detailed-12-audit-chain.png](diagrams/flowcharts-detailed-12-audit-chain.png)

Shows how audit rows are written, sealed into a SHA-256 chain, protected, and verified. Handlers
write a row in the same transaction as the change. The sealer on the leader gives sequence
numbers to committed rows in id order. The table has triggers that refuse every other update,
delete and truncate. Follows `internal/server/store/audit.go`, `internal/server/auditchain/chain.go`,
`sealer.go`, `verify.go`, `internal/server/api/audit.go`, `internal/server/cli/cli.go` and
`migrations/0011_access.sql`.

```mermaid
flowchart TD
    W0["A handler changes something"] --> W1["store.Audit in the same transaction:<br/>INSERT audit_log (actor, action, target_type,<br/>target_id, data), seq NULL"]
    W1 --> W2["Commit: the row exists exactly when the change does"]

    subgraph Seal["Sealer (leader, every 1 s)"]
        S1["Pass: transaction with the transaction lock 4<br/>(LockAuditChain)"] --> S2["AuditHead: highest seq and hash.<br/>Sequence 1 uses 32 zero bytes as previous hash"]
        S2 --> S3["UnsealedAudit: up to 1000 rows by id"]
        S3 --> S4["For each row: seq = head + i + 1,<br/>prev_hash = previous row's hash"]
        S4 --> S5["hash = SHA-256( prev_hash + Canonical(row) )"]
        S5 --> S6["SealAudit: set seq, prev_hash, hash"]
        S6 --> S7{"1000 rows sealed?"}
        S7 -- "yes" --> S1
        S7 -- "no" --> S8["Every hour and at term start:<br/>log the head: seq and hex hash (the anchor)"]
    end

    W2 --> S1

    subgraph Canon["Canonical bytes"]
        C1["Compact JSON, fixed field order:<br/>seq, id, at (UTC, microseconds),<br/>actor (null for none), action,<br/>targetType, targetId, data"]
        C2["data re-encoded with object keys sorted,<br/>numbers as stored"]
    end
    S5 -.-> C1
    C1 --- C2

    subgraph Guard["Table triggers"]
        T1["audit_log_append_only: UPDATE and DELETE raise,<br/>except the sealer setting seq, prev_hash, hash<br/>on an unsealed row and nothing else"]
        T2["audit_log_no_truncate: TRUNCATE raises"]
        T3["audit_log_chain_check: seq, prev_hash, hash all set or all null"]
    end

    subgraph Ver["Verify"]
        V1["minzo-server audit verify [--anchor seq:hash],<br/>POST /api/audit/verify (audit.verify)"] --> V2["Walk the chain in sequence order"]
        V2 --> V3{"Gap, previous-hash mismatch,<br/>hash mismatch, or anchor missing or different?"}
        V3 -- "yes" --> V4(["Break with kind, seq and row id"])
        V3 -- "no" --> V5(["Intact: head seq, hash, time, unsealed row count"])
        V4 --> V6["Without an anchor: result stored in audit_chain_state.<br/>GET /api/audit/chain reads it"]
        V5 --> V6
    end
```

## 13. Status reporting

PNG: [flowcharts-detailed-13-status-reporting.png](diagrams/flowcharts-detailed-13-status-reporting.png)

Shows how the state of a run reaches the commit on the git host. Writing a run's state never
waits for the host. A recompute inside the transaction that changes the run upserts one row in
`git_status_outbox`. Workers on any replica claim due rows and post them. Posting only happens for
git connections that report status and whose kind has a status API. Follows
`internal/server/gitprovider/statuses.go`, `statusworker.go`, `internal/server/store/outbox.go`
and `internal/server/runs/create.go`.

```mermaid
flowchart TD
    subgraph Rec["Recompute (inside the transaction that changes a run)"]
        R0["Run created, started, waiting reason changed,<br/>first job started, completed, or status_stale"] --> R1{"Connection reportStatus on<br/>and kind has a status API?"}
        R1 -- "no" --> R2(["nothing written"])
        R1 -- "yes" --> R3["LockStatus: advisory lock per<br/>connection, repository, SHA, status name"]
        R3 --> R4["StatusRuns on the commit and open PRs:<br/>choose the owner of the status"]
        R4 --> R5["owner: worst pull request result, else the newest run;<br/>an unauthorized fork run comes last"]
        R5 --> R6["describe: state and fixed description"]
        R6 --> R7["UpsertStatus: git_status_outbox row;<br/>state_version + 1 only when state or description changed"]
        R7 --> R8["A failed recompute rolls back to a savepoint<br/>and marks the run status_stale. The tick retries"]
    end

    subgraph Map["What is posted per run state"]
        M1["queued, or running and nothing started: pending, Queued"]
        M2["running, waiting for approval: pending, Waiting for approval: env"]
        M3["running, waiting for a lock: pending, Waiting for lock: env"]
        M4["running with a manual stage held: pending, Running"]
        M5["running: running, Running"]
        M6["Succeeded: succeeded. SucceededWithIssues: succeeded, Succeeded with issues"]
        M7["Failed: failed, Failed: first failed stage.<br/>Not compiled: failed, Compile failed.<br/>PR approval expired: failed, Approval expired"]
        M8["Canceled: canceled, Canceled"]
        M9["PR whose paths the filters exclude: neutral,<br/>No changed path matched the filters"]
    end

    subgraph Del["Delivery (2 loops per replica)"]
        D1["ClaimStatus: due row, SKIP LOCKED, lease 60 s"] --> D2["Open connection auth, post with a 20 s timeout"]
        D2 --> D3{"Answer"}
        D3 -- "ok" --> D4["DeliveredStatus: delivered_version = state_version"]
        D3 -- "429, 409 or 5xx" --> D5["retry: 10 s doubling to 10 min;<br/>a rate limit holds the whole connection"]
        D3 -- "network error or timeout" --> D6["connection waits for the backoff"]
        D3 -- "other 4xx" --> D7["stop the row: stopped_at, last_error"]
        D5 --> D8["After 24 h of failures the row stops"]
        D4 --> D9["State changed meanwhile?<br/>delivered_version below state_version: due again"]
    end
    R7 -- "wake local workers" --> D1
```

## 14a. Web UI: route map

PNG: [flowcharts-detailed-14a-web-route-map.png](diagrams/flowcharts-detailed-14a-web-route-map.png)

Shows the routes of the single-page app and the sidebar that links them. There is no router
library: `web/src/lib/router.js` matches the path against a table, and `web/src/hooks.js` moves
with the history API. `/approvals` and `/account` have no screen: the first redirects to the
project dashboard's reviews tab, the second to `/`. My account opens as a dialog. The old
`/admin/*` paths redirect too. Follows
`web/src/app.jsx`, `web/src/lib/router.js` and `web/src/lib/nav.js`.

```mermaid
flowchart LR
    Shell["App shell: sidebar, project switcher,<br/>account menu, approvals badge"]
    Shell --> Home["/ (no project: empty page)"]
    Shell --> Login["/login, /signup"]
    Shell --> Ovw["/overview : all projects"]
    Shell --> Guide["/guide and /guide/page"]
    Shell --> Appr["/approvals: redirect to the dashboard"]

    Shell --> Dash["/p/project : Dashboard"]
    Dash --> Pls["/p/project/pipelines : Pipelines<br/>tabs Recent, All, Runs"]
    Pls --> New["/p/project/pipelines/new : wizard"]
    Pls --> Pl["/p/project/pipelines/id : Pipeline<br/>tabs Runs, Stages, Branches"]
    Pl --> PEd["/p/project/pipelines/id/edit : YAML editor"]
    Dash --> Envs["/p/project/environments : Environments"]
    Envs --> Env["/p/project/environments/id : Environment<br/>tabs Deployments, Approvals and checks,<br/>Resources, Settings"]
    Dash --> Conn["/p/project/connections : Connections"]
    Dash --> Lib["/p/project/library : Library<br/>variable groups, secure files"]
    Dash --> Ntf["/p/project/notifications : Notifications"]
    Dash --> Rtn["/p/project/retention : Retention"]

    Shell --> Run["/runs/id : Run<br/>tabs Summary, Tests, Environments,<br/>views Stages, Jobs"]
    Pl --> Run
    Pls --> Run

    Shell --> Ag["/agents : Pools and agents"]
    Shell --> Po["/pools"]
    Shell --> Tpl["/templates and /templates/id : Templates"]
    Shell --> Tk["/agents/tokens : Tokens"]
    Shell --> Bin["/agents/binaries : Agent binaries"]
    Shell --> Us["/user-management/users : Users"]
    Shell --> Ro["/user-management/roles : Roles"]
    Shell --> Org["/organization : Organization preferences"]
    Shell --> Pr["/organization/projects : Projects"]
    Shell --> Dr["/approval-requests : Approval requests"]
    Shell --> Ds["/approval-requests/settings : Approval settings"]
    Shell --> Au["/organization/audit : Audit log"]
    Shell --> Bk["/backups/database and /backups/audit-log"]

    subgraph SB["Sidebar groups (lib/nav.js), each item shown by its view permission"]
        N0["top: Dashboard"]
        N1["Delivery: Pipelines, Environments"]
        N2["Agents: Templates, Pools and agents, Tokens, Agent binaries"]
        N3["Project settings: Connections, Library, Notifications, Retention"]
        N4["User management: Users, Roles"]
        N8["Approvals: Approval requests, Approval settings"]
        N6["Organization: Organization preferences, Projects, Audit log"]
        N7["Backups: Database backups, Audit log backups"]
        N5["top bar, not the sidebar: Guide, account menu<br/>(My account, Sign out)"]
    end
```

## 14b. Web UI: screens and API calls

PNG: [flowcharts-detailed-14b-web-screens-api.png](diagrams/flowcharts-detailed-14b-web-screens-api.png)

Shows which API calls each main screen makes. Calls are read from the `api(...)` and `usePoll`
calls in the screen files. The Templates, Notifications, Retention, Organization and Backups
screens are not drawn. The shell itself reads `/api/me`, `/api/me/preferences`,
`/api/permissions`, `/api/roles` and `/api/projects` at start, and `/api/approvals?decidable=true` every 15 s for the badge. Follows
`web/src/screens/*.jsx`, `web/src/screens/run/*.jsx` and `web/src/app.jsx`.

```mermaid
flowchart LR
    subgraph Screens
        Pls["Pipelines"]
        Pl["Pipeline"]
        Ped["Pipeline editor"]
        Run["Run"]
        Jobs["Run: Jobs view and step log"]
        Rev["Run: Review panel (approvals)"]
        Envs["Environments and Environment"]
        Tok["Tokens"]
        Rol["Roles"]
        Aud["Audit log"]
        Gd["Guide"]
    end

    Pls --> A1["GET /api/projects/p/pipelines<br/>GET, POST and PATCH /api/projects/p/folders<br/>PATCH /api/projects/p/pipelines/id (move)<br/>PUT and DELETE .../pipelines/id/favourite<br/>GET /api/runs and GET /api/runs/facets<br/>POST /api/runs/id/leases<br/>DELETE /api/runs/id/leases/leaseId"]
    Pl --> A2["GET /api/projects/p/pipelines/id/stages<br/>GET .../branches<br/>GET /api/runs?pipelineId=<br/>POST .../pipelines/id/runs<br/>GET .../pipelines/id/parameters and .../ref-branches"]
    Ped --> A12["GET and PUT .../pipelines/id/yaml<br/>PUT and DELETE .../pipelines/id/draft<br/>POST /api/projects/p/pipeline-checks<br/>GET /api/pipeline-schema and /api/tasks"]
    Run --> A3["GET /api/runs/id/events (EventSource)<br/>GET /api/runs/id (again on each event)<br/>GET /api/runs/id/timeline<br/>GET /api/approvals?runId=<br/>GET /api/runs/id/leases<br/>GET /api/runs/id/change<br/>GET /api/projects/p/deployments/current<br/>POST /api/runs/id/cancel<br/>POST /api/runs/id/stages/name/rerun"]
    Jobs --> A4["GET /api/dispatches/id/logs<br/>(EventSource with stream=1, paged, search with q)"]
    Rev --> A5["POST /api/approvals/id/approve<br/>POST /api/approvals/id/reject"]
    Envs --> A6["GET /api/environments and .../resources<br/>PATCH /api/environments/id<br/>GET /api/environments/id/current and .../deployments<br/>GET and POST /api/environments/id/checks<br/>POST .../resources (add a pool)<br/>PATCH and DELETE .../resources/resourceId<br/>GET .../resources/resourceId/agents"]
    Tok --> A7["GET and POST /api/regtokens<br/>PUT /api/regtokens/id<br/>POST /api/regtokens/id/renew, rotate and revoke<br/>DELETE /api/regtokens/id"]
    Rol --> A9["GET /api/roles and /api/permissions<br/>POST /api/roles, PATCH and DELETE /api/roles/id"]
    Aud --> A10["GET /api/audit (cursor)<br/>GET /api/audit/chain<br/>POST /api/audit/verify<br/>GET /api/audit/exports, POST .../id/load and .../upload"]
    Gd --> A11["GET /api/guide and /api/guide/page"]
```

## 14c. Web UI: polling and log stream

PNG: [flowcharts-detailed-14c-web-polling-sse.png](diagrams/flowcharts-detailed-14c-web-polling-sse.png)

Shows how the UI keeps a screen fresh. Most screens poll every 15 s with `usePoll`. Polling stops
while the tab is hidden. The Run page opens an event stream, `GET /api/runs/{id}/events`, and reads
the run again when the server says it changed. While that stream is open it polls only as a
backstop, every 60 s, or every 10 s while a job waits for an agent. Without the stream it polls
every 3 s, or every 15 s while the run waits for a person. A final run is read again every 30 s at
most, unless an event says it changed. A live log uses Server-Sent Events too. For a log, the server polls the database once a second per
open stream, ends each stream after 5 minutes, sends a keepalive after 15 s of quiet, and the
browser resumes after the last line it saw. Follows `web/src/hooks.js`, `web/src/logstream.jsx`,
`web/src/screens/Run.jsx`, `internal/server/api/runevents.go` and
`internal/server/api/logstream.go`.

```mermaid
sequenceDiagram
    autonumber
    participant B as Browser (Run page)
    participant S as minzo-server
    participant DB as PostgreSQL

    B->>S: GET run, timeline, approvals, leases
    S->>DB: read rows
    S-->>B: JSON
    B->>S: runs/id/events (EventSource), same stream cap
    S-->>B: text/event-stream, retry 2000
    loop while the page is open
        DB-->>S: NOTIFY mz_run_view with the run id
        S-->>B: event changed, at most one a second
        B->>S: GET run, timeline, approvals, leases
        S-->>B: JSON
    end
    Note over B,S: The stream ends after 5 minutes. The browser reconnects and reads the run again
    Note over B,S: Backstop poll every 60 s, or 3 s while the stream is down
    Note over B: usePoll stops while the tab is hidden and calls once when it is visible again

    B->>S: dispatches/id/logs?stream=1 (EventSource, Last-Event-ID or after=step:line)
    S->>S: gates, stream cap 1000 per replica (else 503)
    S-->>B: text/event-stream, retry 2000, X-Accel-Buffering no
    loop every 1 s
        S->>DB: DispatchStream state, then LogPage after the cursor
        S-->>B: event log (id step:line), event step when a record changed
        opt quiet for 15 s
            S-->>B: keepalive comment
        end
    end
    alt dispatch final
        S-->>B: event end (status completed, result)
    else 5 minutes passed or a proxy cut it
        S-->>B: stream closes
        B->>S: reconnect with Last-Event-ID, no line lost or repeated
    end
    Note over B,S: Paged fallback: GET dispatches/id/logs with step, limit, cursor and q
```

## 14d. Web UI: new pipeline wizard

PNG: [flowcharts-detailed-14d-web-new-pipeline-wizard.png](diagrams/flowcharts-detailed-14d-web-new-pipeline-wizard.png)

Shows the four steps of the New pipeline wizard and the call each makes. The address holds the
state (step, connection, repo, branch, template, path), so Back and reload work and a state that
asks for more than is chosen is corrected. Follows `web/src/screens/NewPipeline.jsx`,
`web/src/screens/wizard/*.jsx`, `web/src/lib/wizard.js` and `internal/server/api/wizard.go`.

```mermaid
sequenceDiagram
    autonumber
    participant U as User
    participant W as Wizard (SPA)
    participant S as minzo-server

    U->>W: open /p/project/pipelines/new
    W->>S: GET /api/connection-kinds, GET /api/connections?project=, GET /api/projects/p/pipelines
    Note over W: Connect: only git connections of the project are offered
    U->>W: pick a connection
    W->>S: GET /api/connections/id/repositories?all=true
    Note over W: Select: every repository, grouped by project, filtered in the browser
    U->>W: pick a repository
    W->>S: POST /api/projects/p/pipeline-checks (connection, repo)
    S-->>W: default branch and files found
    W->>S: GET /api/starters
    Note over W: Configure: a starter or an existing YAML file, and the branch
    U->>W: choose
    W->>S: POST /api/projects/p/pipeline-checks (connection, repo, branch, yamlPath)
    S-->>W: the file reads or not, with diagnostics
    W->>S: GET /api/starters/id (for a starter)
    Note over W: Review: YAML shown, a name, a folder (GET /api/projects/p/folders)
    W->>S: POST /api/projects/p/pipeline-checks (yaml text)
    U->>W: Save
    W->>S: POST /api/projects/p/pipelines (name, connection, repo, defaultBranch, yamlPath, folder)
    S-->>W: pipeline
    opt Save and run
        W->>S: POST /api/projects/p/pipelines/id/runs (branch)
        S-->>W: run, then the SPA opens /runs/id
    end
```

## 15a. Data model: pipelines and runs

PNG: [flowcharts-detailed-15a-data-model-runs.png](diagrams/flowcharts-detailed-15a-data-model-runs.png)

Shows the tables behind a pipeline and its runs. Only keys and the columns that matter are
listed. Names and keys come from `migrations/0003_git.sql`, `0004_scheduler.sql`,
`0005_executor.sql`, `0006_artifacts.sql`, `0012_names_folders_renew.sql` and
`0013_attempts_leases_favourites_logs.sql`. `run_stages` and `run_jobs` rows with a non-null
`superseded_at` are old attempts.

```mermaid
erDiagram
    projects ||--o{ connections : "has"
    projects ||--o{ pipelines : "has"
    projects ||--o{ pipeline_folders : "has"
    connections ||--o{ repositories : "has"
    repositories ||--o{ pipelines : "built by"
    repositories ||--o| repo_poll_state : "polled by"
    repositories ||--o{ repo_refs : "last seen"
    pipelines ||--o| pipeline_rules : "default-branch rules"
    pipelines ||--o{ runs : "has"
    pipelines ||--o{ pipeline_favourites : "starred"
    pipelines ||--o{ pipeline_drafts : "edited in"
    pipelines ||--o{ cache_entries : "owns"
    trigger_events |o--o{ runs : "started"
    repositories ||--o{ trigger_events : "queued for"
    runs ||--o{ run_stages : "has"
    run_stages ||--o{ run_jobs : "has"
    run_jobs ||--o{ run_jobs : "carried_from_job_id"
    run_jobs ||--o{ dispatches : "queued as"
    runs ||--o{ dispatches : "has"
    dispatches ||--o{ timeline : "step records"
    dispatches ||--o{ log_lines : "log"
    dispatches ||--o{ run_variables : "outputs"
    runs ||--o{ artifacts : "publishes"
    dispatches ||--o{ artifacts : "uploads"
    runs ||--o{ run_leases : "pinned by"
    runs |o--o{ runs : "redeploy_of_run_id"
    run_jobs ||--o{ run_server_results : "HttpRequest attempts"

    pipelines {
        bigint id PK
        bigint project_id FK
        bigint repository_id FK
        text name UK
        text yaml_path
        text default_branch
        text folder
        text status_name
        bigint created_by_user_id FK
    }
    runs {
        bigint id PK
        bigint pipeline_id FK
        bigint number UK
        text status "queued, running, completed"
        text result "set only when completed"
        text reason
        text source_branch
        text source_sha
        jsonb plan
        jsonb resources
        text waiting_reason "fork, manual, approval"
        int attempt
        bigint redeploy_of_run_id FK
        bigint trigger_event_id FK
    }
    run_stages {
        bigint id PK
        bigint run_id FK
        text name UK
        int attempt UK
        text status "pending, waiting, running, completed"
        text waiting_reason "manual, approval, lock"
        timestamptz superseded_at "NULL for the current row"
    }
    run_jobs {
        bigint id PK
        bigint stage_id FK
        text name UK
        text instance UK
        text kind "job, deployment, server"
        text status "pending, running, completed"
        jsonb targets
        int halted_batch
        bigint carried_from_job_id FK
        timestamptz superseded_at
    }
    dispatches {
        bigint id PK
        bigint run_id FK
        bigint job_id FK
        bigint pool_id FK
        bigint pinned_agent_id FK
        bigint agent_id FK
        text status "queued, running, finished"
        text result
        text hook "job, lifecycle, on_failure, on_success"
        int batch_no
        bytea job_token_hash
        timestamptz logs_purged_at
    }
    timeline {
        bigint dispatch_id PK
        int seq PK
        text kind "init, checkout, task, post, finalize"
        text result
        jsonb inputs
    }
    log_lines {
        bigint dispatch_id PK
        int step_seq PK
        int line_no PK
        text text
    }
    artifacts {
        bigint id PK
        bigint run_id FK
        bigint dispatch_id FK
        text name UK
        int attempt UK
        text object_key UK
        text sha256
        timestamptz pruned_at
    }
    run_leases {
        bigint id PK
        bigint run_id FK
        bigint created_by_user_id FK
        text kind "pin"
    }
    trigger_events {
        bigint id PK
        text kind "ref, check, refresh, schedule, run_finished, run_waiting"
        text dedup_key UK
        timestamptz claimed_until
        timestamptz processed_at
    }
    repo_refs {
        bigint repository_id PK
        text kind PK
        text name PK
        text sha
    }
```

## 15b. Data model: agents, environments and gates

PNG: [flowcharts-detailed-15b-data-model-agents-envs.png](diagrams/flowcharts-detailed-15b-data-model-agents-envs.png)

Shows the tables behind pools, agents, registration, environments, checks, approvals and locks.
Locks are the table `environment_locks`, with one row per environment. A resource row names an
agent or a pool, exactly one of them; a pool's agents carry their own tags. Names and keys come
from `migrations/0002_agents.sql`, `0007_checks.sql`, `0011_access.sql`,
`0039_environment_order.sql`, `0046_environment_release_retention.sql`,
`0067_environment_pool_resources.sql` and `0068_agent_tags.sql`. The PNG lacks the pool resource until it is made again from
this source.

```mermaid
erDiagram
    pools ||--o{ agents : "has"
    registration_tokens ||--o{ agents : "last registered"
    agents ||--o{ environment_resources : "is a resource of"
    pools ||--o{ environment_resources : "is a resource of"
    projects ||--o{ environments : "has"
    environments ||--o{ environment_resources : "has"
    environments ||--o{ environment_checks : "has ordered"
    environments ||--o| environment_locks : "held by one stage"
    environments ||--o{ approvals : "asks"
    run_stages ||--o{ approvals : "waits on"
    run_jobs ||--o{ approvals : "ManualApproval step"
    approvals ||--o{ approval_decisions : "decided by"
    users ||--o{ approval_decisions : "makes"
    run_stages ||--o| environment_locks : "holds"
    runs ||--o{ environment_locks : "holds"
    pools ||--o{ dispatches : "queue"
    agents ||--o{ dispatches : "runs"
    environment_resources ||--o{ dispatches : "target"

    pools {
        bigint id PK
        text name UK
        boolean auto_created
    }
    registration_tokens {
        bigint id PK
        bytea token_hash UK
        timestamptz expires_at "NOT NULL, at most 365 days ahead"
        boolean own_agents_only "re-registers only its own agent names"
        int max_uses
        int uses
        timestamptz revoked_at
        timestamptz rotated_at
        bigint created_by FK
    }
    agents {
        bigint id PK
        bigint pool_id FK
        text name UK
        bytea secret_hash UK
        boolean enabled
        boolean online
        timestamptz last_heartbeat_at
        jsonb system_capabilities
        text tags "array, set by its registration"
        bigint registration_token_id FK
    }
    environments {
        bigint id PK
        bigint project_id FK
        text name UK
        int position "place in the delivery path"
        boolean production
        int keep_releases "null inherits"
        bigint created_by_user_id FK
    }
    environment_resources {
        bigint id PK
        bigint environment_id FK
        bigint agent_id FK "or pool_id, exactly one"
        bigint pool_id FK "ON DELETE RESTRICT"
        text name UK
        text tags "array, of an agent resource"
    }
    environment_checks {
        bigint id PK
        bigint environment_id FK
        int ordinal UK
        text kind UK "branch_control, required_template, approval, exclusive_lock"
        jsonb config
    }
    approvals {
        bigint id PK
        bigint run_id FK
        bigint stage_id FK
        text kind "environment, manual, secureFile"
        bigint environment_id FK
        bigint secure_file_id FK
        bigint job_id FK
        text status "pending, approved, rejected, expired, canceled"
        timestamptz expires_at
    }
    approval_decisions {
        bigint approval_id PK
        bigint user_id PK
        text decision "approve, reject"
        text comment
    }
    environment_locks {
        bigint environment_id PK
        bigint stage_id FK
        bigint run_id FK
    }
```

## 15c. Data model: access, library and audit

PNG: [flowcharts-detailed-15c-data-model-access-audit.png](diagrams/flowcharts-detailed-15c-data-model-access-audit.png)

Shows the tables for users, roles, sessions, tokens, the library, connections and the audit log.
The `admin` role has no `role_grants` rows; the checker gives it every permission. Connection
credentials and library secrets are stored sealed (AES-256-GCM). Names and keys come from
`migrations/0001_init.sql`, `0003_git.sql`, `0008_library.sql`, `0011_access.sql` and
`0012_names_folders_renew.sql`.

```mermaid
erDiagram
    users ||--o{ user_roles : "assigned"
    roles ||--o{ user_roles : "granted"
    projects |o--o{ user_roles : "scope, NULL is global"
    roles ||--o{ role_grants : "holds"
    users ||--o{ sessions : "signs in"
    users ||--o{ api_tokens : "owns"
    users ||--o{ audit_log : "acts"
    projects ||--o{ variable_groups : "has"
    projects ||--o{ secure_files : "has"
    secure_files ||--o{ secure_file_checks : "has ordered"
    secure_files ||--o{ secure_file_pipelines : "permits"
    projects ||--o{ connections : "has"
    users ||--o{ pipeline_favourites : "stars"
    users ||--o{ pipeline_drafts : "saves"
    users ||--o{ template_drafts : "saves"

    users {
        bigint id PK
        text username UK
        text password_hash
        boolean must_change_password
        boolean disabled
    }
    roles {
        text id PK
        text name
        text description
    }
    role_grants {
        text role_id PK
        text permission PK
        text scope "all, own"
    }
    user_roles {
        bigint id PK
        bigint user_id FK
        text role_id FK
        bigint project_id FK
    }
    sessions {
        bytea id_hash PK
        bigint user_id FK
        timestamptz expires_at
        timestamptz last_seen_at
    }
    api_tokens {
        bigint id PK
        bigint user_id FK
        bytea token_hash UK
        timestamptz expires_at
    }
    rbac_state {
        boolean one PK
        bigint version
    }
    audit_log {
        bigint id PK
        bigint seq UK
        timestamptz at
        bigint actor_user_id FK
        text action
        text target_type
        text target_id
        jsonb data
        bytea prev_hash
        bytea hash
    }
    audit_chain_state {
        boolean one PK
        boolean ok
        bigint count
        bigint head_seq
        text break_kind
    }
    connections {
        bigint id PK
        bigint project_id FK
        text name UK
        text kind
        text trigger_mode "webhook, poll, both"
        int poll_interval_seconds
        boolean report_status
        bytea auth_enc
        bytea webhook_secret_enc
    }
    variable_groups {
        bigint id PK
        bigint project_id FK
        text name UK
        jsonb variables
        bytea secrets
    }
    secure_files {
        bigint id PK
        bigint project_id FK
        text name UK
        bytea content
        jsonb properties
        boolean all_pipelines
    }
    secure_file_checks {
        bigint id PK
        bigint secure_file_id FK
        int ordinal UK
        text kind UK "branch_control, approval"
        jsonb config
    }
    secure_file_pipelines {
        bigint secure_file_id PK
        bigint pipeline_id PK
    }
    pipeline_favourites {
        bigint user_id PK
        bigint pipeline_id PK
    }
    pipeline_drafts {
        bigint user_id PK
        bigint pipeline_id PK
        text branch
        text base
        text yaml
    }
    template_drafts {
        bigint user_id PK
        bigint library_id PK
        text base
        jsonb changes
    }
```

## 16a. Topology: single host

PNG: [flowcharts-detailed-16a-topology-single-host.png](diagrams/flowcharts-detailed-16a-topology-single-host.png)

Shows the smallest deployment, the one in `deploy/server/docker-compose.yml`: one server, PostgreSQL 16
and an object store on one host. The server can terminate TLS itself with `MZ_TLS_CERT` and
`MZ_TLS_KEY`. With one replica, that replica is always the leader. Agents run on other machines and
dial the server's address and the object store's public address.

```mermaid
flowchart LR
    User(["Browsers"])
    Hosts(["Git host"])

    subgraph One["One host"]
        Srv["minzo-server<br/>:8443 (MZ_LISTEN), TLS in the process<br/>leader and every other role"]
        PG[("PostgreSQL 16")]
        Obj[("Object store")]
        Cache[("Git mirror cache volume<br/>MZ_GIT_CACHE_DIR")]
    end

    subgraph Targets["Target machines (no inbound ports)"]
        A1["minzo-client"]
        A2["minzo-client"]
    end

    User -- "HTTPS" --> Srv
    Hosts -- "HTTPS webhook to MZ_PUBLIC_URL" --> Srv
    Srv -- "HTTPS out: mirror fetch, poll, status" --> Hosts
    Srv --> PG
    Srv --> Cache
    Srv -- "presign (MZ_S3_ENDPOINT, internal)" --> Obj
    A1 -- "HTTPS out" --> Srv
    A2 -- "HTTPS out" --> Srv
    A1 -- "presigned URL to MZ_S3_PUBLIC_ENDPOINT" --> Obj
    A2 -- "presigned URL to MZ_S3_PUBLIC_ENDPOINT" --> Obj
```

## 16b. Topology: several replicas

PNG: [flowcharts-detailed-16b-topology-replicas.png](diagrams/flowcharts-detailed-16b-topology-replicas.png)

Shows N identical replicas behind a reverse proxy. Every replica serves the API, held long-polls,
the git proxy and log streams, and runs the poller, the queue workers and the status workers.
One replica holds the advisory lock and also runs the leader-only loops. Each replica keeps its
own git mirror. Agents may reach any replica. The proxy must keep a request open for more than
the 30 s long-poll (use 60 s or more), must not buffer the log stream or the run page's event
stream, and must allow large
bodies on `/api/agent/v1/git/`. The database must be reached by session or direct connections:
a transaction-pooling pooler breaks the session lock and `LISTEN`. Follows `docs/architecture.md`
(scale and reliability) and `docs/configuration.md` (TLS and reverse proxy).

```mermaid
flowchart TD
    User(["Browsers"])
    Hosts(["Git host"])

    subgraph Agents["Target machines"]
        AG["minzo-client x N<br/>dial the public URL, outbound only"]
    end

    LB["Reverse proxy or load balancer<br/>TLS, idle and read timeout 60 s or more,<br/>no buffering of text/event-stream,<br/>large bodies on /api/agent/v1/git/<br/>MZ_TRUSTED_PROXIES for client addresses"]

    subgraph Rep["minzo-server replicas"]
        R1["Replica 1 (leader)<br/>API, polls, git proxy, SSE<br/>poller, queue, status workers<br/>scheduler, watchdog, cron, retention, sealer, backups"]
        R2["Replica 2<br/>API, polls, git proxy, SSE<br/>poller, queue, status workers"]
        R3["Replica 3<br/>same as replica 2"]
        M1[("Mirror 1")]
        M2[("Mirror 2")]
        M3[("Mirror 3")]
    end

    PG[("PostgreSQL 16<br/>direct or session connections only:<br/>advisory locks 1 to 6 and LISTEN")]
    Obj[("Object store<br/>reachable from agents at MZ_S3_PUBLIC_ENDPOINT")]

    User -- "HTTPS" --> LB
    Hosts -- "HTTPS webhook" --> LB
    AG -- "HTTPS long-poll 30 s, heartbeat, reports, git fetch" --> LB
    LB --> R1
    LB --> R2
    LB --> R3
    R1 --- M1
    R2 --- M2
    R3 --- M3
    R1 --> PG
    R2 --> PG
    R3 --> PG
    PG -. "NOTIFY mz_dispatch and mz_run_view to every replica,<br/>NOTIFY mz_run to the leader" .-> Rep
    AG -- "presigned PUT and GET" --> Obj
    R1 -- "presign, delete" --> Obj
    R2 -- "presign" --> Obj
    R3 -- "presign" --> Obj
    R1 -- "HTTPS out" --> Hosts
    R2 -- "HTTPS out" --> Hosts
    R3 -- "HTTPS out" --> Hosts
```
