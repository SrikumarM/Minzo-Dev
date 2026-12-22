# Flowcharts

How the system works, as pictures. Each chart is a Mermaid diagram, so it renders on the repository
host and in most editors. The words behind each chart are in [architecture.md](architecture.md),
[agents.md](agents.md), [environments-and-approvals.md](environments-and-approvals.md),
[rbac.md](rbac.md) and [web-ui.md](web-ui.md). Detailed diagrams that follow the code, with real
table, route and function names, are in [flowcharts-detailed.md](flowcharts-detailed.md). Every
diagram also has a PNG in [diagrams/](diagrams/README.md).

## 1. The big picture

PNG: [flowcharts-01-big-picture.png](diagrams/flowcharts-01-big-picture.png)

Three kinds of program, one database and one object store. Agents only connect out.

```mermaid
flowchart LR
    subgraph Host["Git host"]
        Repo[("Repository")]
    end

    subgraph Server["minzo-server (Go, one or more replicas)"]
        Hook["Webhook and poller"]
        Compiler["Compiler"]
        Sched["Scheduler (leader)"]
        API["User and agent API"]
        Web["Web UI (embedded)"]
        Status["Status reporter"]
        Sealer["Audit sealer"]
    end

    DB[("PostgreSQL")]
    Store[("Object store")]
    Agent["minzo-client (on each target)"]
    User(["Person in a browser"])

    Repo -- "webhook delivery" --> Hook
    Hook --> Compiler --> DB
    Poller["Poller (ls-remote and pull request list)"] -- "outbound" --> Repo
    Poller --> Compiler
    Sched <--> DB
    API <--> DB
    Web --> API
    User --> Web
    Agent -- "register, heartbeat, long-poll, logs (outbound only)" --> API
    Agent -- "presigned upload and download" --> Store
    Agent -- "git fetch through the server's git proxy" --> API
    API -- "mirror fetch, host API (outbound)" --> Repo
    Status -- "post pass or fail on the commit" --> Repo
    Status <--> DB
    Sealer <--> DB
```

## 2. From a push to a finished run

PNG: [flowcharts-02-push-to-run.png](diagrams/flowcharts-02-push-to-run.png)

```mermaid
flowchart TD
    A["Push or pull request, a schedule, a manual run, or an upstream run finishes"] --> B{"How does the server hear?"}
    B -- "webhook" --> C["Check the signature"]
    B -- "poll" --> D["Poller finds a new commit"]
    B -- "schedule or upstream run finished" --> E
    B -- "manual run from the UI or API" --> G
    C --> E["Record the event once (dedupe)"]
    D --> E
    E --> F{"Does a trigger, branch or path filter match?"}
    F -- "no" --> Z1(["Ignore"])
    F -- "yes" --> G["Read the pipeline file at that commit"]
    G --> H["Pin every repository resource to a commit"]
    H --> I["Expand templates, parameters and expressions"]
    I --> J{"Valid? (schema and task catalogue)"}
    J -- "no" --> Z2(["Run fails with the exact error"])
    J -- "yes" --> K["Store the Plan on a new run"]
    K --> L["Scheduler walks the stage graph"]
    L --> M["Stage ready: checks, then jobs"]
    M --> N["Expand jobs: single, matrix, parallel, deployment"]
    N --> O["Queue a dispatch per agent or batch"]
    O --> P["Agent claims it and runs the steps"]
    P --> Q{"Stage result"}
    Q -- "succeeded" --> R{"More stages?"}
    R -- "yes" --> L
    R -- "no" --> S["Run succeeded"]
    Q -- "failed or canceled" --> T["Later stages skip, unless their condition says always"]
    T --> U["Run failed or canceled"]
    S --> V["Post pass or fail on the commit"]
    U --> V
    V --> W["Run pages, logs and artifacts stay until retention removes them"]
```

## 3. The agent's life

PNG: [flowcharts-03-agent-life.png](diagrams/flowcharts-03-agent-life.png)

```mermaid
flowchart TD
    A["minzo-client configure with a registration token"] --> B{"Token valid? (not expired, not revoked, pool allowed)"}
    B -- "no" --> X(["Refused"])
    B -- "yes" --> C["Server stores the agent and gives it its own secret"]
    C --> D{"Hold until enabled?"}
    D -- "yes" --> E["Agent waits, disabled, until an admin enables it"]
    D -- "no" --> F
    E --> F["minzo-client run"]
    F --> G["Heartbeat every 10 s"]
    F --> H["Long-poll for a job, up to 30 s"]
    H --> I{"Job for this agent?"}
    I -- "no" --> H
    I -- "yes" --> J["Initialize job: workspace folders, timeouts, demands, parameters"]
    J --> K["Checkout through the server's git proxy"]
    K --> L["Run each step natively and mask secrets"]
    L --> M["Send log lines in batches and step records"]
    M --> N{"More steps?"}
    N -- "yes" --> L
    N -- "no" --> O["Post-job steps, then Finalize job"]
    O --> P["Report the result"]
    P --> H
    G --> Q{"Heartbeat missed?"}
    Q -- "yes" --> R["Watchdog marks the job AgentLost and halts a rolling deploy"]
```

## 4. Gates before a deployment

PNG: [flowcharts-04-deployment-gates.png](diagrams/flowcharts-04-deployment-gates.png)

A stage that deploys to an environment passes its checks first. Any stage that uses a secure file
then passes that file's checks too. Rolling deployments then go in batches.

```mermaid
flowchart TD
    A["Deployment stage is ready. Checks run in the order stored on the environment, shown here in the usual order"] --> B["Branch control: is this branch allowed?"]
    B -- "no" --> F1(["Stage fails"])
    B -- "yes" --> C["Required template: does the pipeline extend it?"]
    C -- "no" --> F1
    C -- "yes" --> D["Approval check"]
    D --> E{"Approvers decide"}
    E -- "reject" --> F1
    E -- "time out" --> F2(["Stage skipped with a warning"])
    E -- "approve (not the requester, unless the check allows it)" --> S["Each secure file the stage uses: pipeline permitted, branch allowed, approved the same way"]
    S -- "no" --> F1
    S -- "yes" --> G["Exclusive lock on the environment"]
    G --> H{"Lock free?"}
    H -- "no" --> I["Wait in the queue"]
    I --> H
    H -- "yes" --> J{"Strategy"}
    J -- "run once" --> K["One dispatch, or one per target, all at once"]
    J -- "rolling" --> L["Batch of up to maxParallel targets"]
    L --> M{"Batch ok?"}
    M -- "yes, more targets" --> L
    M -- "failed or agent lost" --> N["Halt the rollout"]
    K --> O["Deployment recorded on the environment"]
    M -- "yes, last batch" --> O
    N --> F1
    O --> P["Release the lock"]
```

## 5. Rerun and retention

PNG: [flowcharts-05-rerun-retention.png](diagrams/flowcharts-05-rerun-retention.png)

```mermaid
flowchart TD
    A["Person opens a finished stage on the run page"] --> B{"Which button?"}
    B -- "Rerun failed jobs" --> C
    B -- "Rerun all jobs" --> C
    B -- "Rerun Stage or<br/>Rerun just this stage" --> C
    C{"Earlier stages' logs, variables and artifacts still there?"}
    C -- "no" --> X(["Refused: inputs gone"])
    C -- "yes" --> D["Mark the old attempt superseded"]
    D --> E["Create a new attempt of the stage"]
    E --> F["Carry over jobs that already passed (failed-only)"]
    F --> G["New approval and lock pass, artifacts named by attempt"]
    G --> H["Run reopens, the scheduler runs the new attempt"]
    H --> I["Run finishes again, status is posted again"]

    R1["Retain on a run"] --> R2["Pin lease held by that person"]
    R3["Newest runs of a pipeline"] --> R4["Derived lease"]
    R5["Newest successful runs on each environment, as many as its keep releases"] --> R4
    R6["Source of an old redeploy run, or pinned as a resource"] --> R4
    R2 --> R7["Pruner skips any run with a lease"]
    R4 --> R7
    R7 --> R8["Everything else is deleted when retention says so"]
```

## 6. Who may do what

PNG: [flowcharts-06-who-may-do-what.png](diagrams/flowcharts-06-who-may-do-what.png)

```mermaid
flowchart TD
    A["Request to the API"] --> B{"Signed in? (session cookie or API token)"}
    B -- "no" --> X1(["401"])
    B -- "yes" --> C["Take the user's global roles and their roles in this project"]
    C --> D{"One of them holds the permission?"}
    D -- "no" --> X2(["404 if the item is hidden, else 403"])
    D -- "yes" --> E{"Widest scope they give"}
    E -- "All" --> G["Allow"]
    E -- "Own" --> F{"Created or requested by this user?"}
    F -- "yes" --> G
    F -- "no and visible" --> X3(["403 own_scope"])
    F -- "no and not visible" --> X2
    G --> H["Do it and write an audit row"]
```

Built-in roles: Admin (locked, holds everything), User, Viewer and Own. Release Manager and
Developer survive as ordinary editable roles. Administrators create more roles from the permission
catalogue. A person can grant only what they hold themselves (403 escalation), and the last enabled
global Admin cannot be removed (409 last_admin).

## 7. The audit log's hash chain

PNG: [flowcharts-07-audit-chain.png](diagrams/flowcharts-07-audit-chain.png)

```mermaid
flowchart LR
    A["Action happens"] --> B["Audit row written (not yet sealed)"]
    B --> C["Sealer on the leader, about once a second"]
    C --> D["Number it, take the previous row's hash"]
    D --> E["hash = SHA-256 of previous hash plus the row's canonical bytes"]
    E --> F["Store sequence, previous hash and hash"]
    F --> G["Database refuses later UPDATE or DELETE"]
    H["Verify (CLI, API or the Audit screen)"] --> I["Walk the chain and recompute"]
    I --> J{"Every link matches?"}
    J -- "yes" --> K(["Chain intact"])
    J -- "no" --> L(["Broken at row N"])
```

## 8. Where things are in the web UI

PNG: [flowcharts-08-web-ui-map.png](diagrams/flowcharts-08-web-ui-map.png)

```mermaid
flowchart TD
    Login["Sign in"] --> Shell["App shell: sidebar, and a top bar with the project switcher"]
    Shell --> Dash["Dashboard"]
    Shell --> Delivery
    Shell --> Agents
    Shell --> Settings
    Shell --> Admin
    Shell --> Appr
    Shell --> Org
    Shell --> Bak
    Shell --> Guide["Guide (top bar): every task and the authoring references"]
    Shell --> Acct["Account menu (top bar): My account, Sign out"]

    subgraph Delivery["Delivery"]
        Pipes["Pipelines: Recent, All (folders), Runs"] --> Pipe["Pipeline: Runs, Stages, Branches"]
        Pipe --> Run["Run: Summary (Stages, Jobs), Tests, Environments"]
        Pipe --> Edit["YAML editor"]
        Run --> Jobs["Jobs view: step list and log"]
        Run --> Review["Review panel: approve or reject"]
        Pipes --> Wiz["New pipeline wizard"]
        Envs["Environments"] --> Env["Environment: Deployments, Approvals and checks, Resources, Settings"]
    end

    subgraph Agents["Agents"]
        Tpl["Templates"]
        Pools["Pools and agents (tabs)"]
        Tokens["Tokens (expire; extend or rotate)"]
        Bin["Agent binaries"]
    end

    subgraph Settings["Project settings"]
        Conns["Connections"]
        Lib["Library: variable groups, secure files"]
        Notif["Notifications"]
        Keep["Retention"]
    end

    subgraph Admin["User management"]
        Users["Users"]
        Roles["Roles"]
    end

    subgraph Appr["Approvals"]
        Requests["Approval requests: approve, reject, withdraw"]
        ReqSettings["Approval settings"]
    end

    subgraph Org["Organization"]
        Prefs["Organization preferences: branding, email, MCP, single sign-on, MFA, security, housekeeping"]
        Projects["Projects"]
        Audit["Audit log with chain check"]
    end

    subgraph Bak["Backups"]
        DbBak["Database backups"]
        AudBak["Audit log backups"]
    end
```

## 9. Creating a pipeline

PNG: [flowcharts-09-creating-a-pipeline.png](diagrams/flowcharts-09-creating-a-pipeline.png)

```mermaid
flowchart LR
    A["Connect: pick a git connection"] --> B["Select: pick a repository"]
    B --> C["Configure: pick a starter or an existing YAML file"]
    C --> D["Review: see the YAML, pick a folder"]
    D --> E["Save, or Save and run"]
    C -. "starter chosen" .-> F["Copy the YAML and commit it to the repository"]
    F -.-> D
```
