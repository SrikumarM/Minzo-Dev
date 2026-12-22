# FAQ and limitations

## FAQ and troubleshooting

### Can I run multiple CI/CD jobs in parallel without paying for extra hosted agents?

Yes. Minzo Dev runs on your own machines and has no parallel-job license. Register one agent per
job you want to run at the same time. Jobs that do not depend on each other, matrix legs and
`parallel` copies then run together.

### How do I fix "No hosted parallelism has been purchased or granted"?

That error comes from a hosted CI service whose plan grants your organization no parallel job.
On that service, request the free grant or buy parallel jobs. Or run the pipeline on Minzo Dev on
your own agents, where there is no parallel-job quota.

### Do self-hosted agents need a paid parallel job slot here?

No. Every registered agent can run a job. The limit is the number of agents that are online,
free, and match the job's pool and demands.

### Is Minzo Dev a drop-in replacement for my existing YAML pipelines?

Close, but not drop-in. The YAML style, templates, expressions and deployment strategies are the
same. File names, task names, variables and logging commands use Minzo Dev's own names, so
convert each file once with `minzo-migrate` and fix what its report lists.
See [migration/README.md](migration/README.md).

### How many agents can I run on one server?

As many as the machine can carry. `install-agent.sh` and `install-agent.ps1` install a
self-contained agent in the folder you run them from, with its own service. Run the script in
another folder for another agent.

### Does the agent need inbound firewall ports?

No. The agent only makes outbound HTTPS calls to the server. Deployment targets open no ports, and
the server stores no login for them.

### Why is my job stuck in "Queued"?

Open the job on the run page. It says why it waits: the pool has no enabled or online agent, every
online agent is busy (and with which run), no idle agent meets the job's `demands`, or other jobs
are ahead in the queue. Add an agent to the pool, or remove the demand the agents lack.

### The agent says the server certificate is not trusted

The agent checks the server's TLS certificate. Add a self-signed or company CA certificate to the
machine's trust store ([configuration.md#tls](configuration.md#tls)).

### Is it free for commercial use?

Yes. Minzo Dev is licensed under Apache-2.0. You can run it, change it and use it at work.

## Limitations and trade-offs

- **You run the machines.** Minzo Dev does not provide hosted build VMs. Your agents' CPU, disk
  and network are your capacity. An autoscaling group can add agents
  ([tokens for an autoscaler](agents.md#tokens-for-an-autoscaler)).
- **One job per agent at a time.** To run more jobs on one host, install more agents on it.
- **You operate the server.** PostgreSQL and the object store need backups. Database backups are
  built in; the object store and `MZ_MASTER_KEY` are not in them.
- **Migration is a one-time conversion, not a drop-in.** `minzo-migrate` converts file names,
  task names, variables and logging commands, and reports anything it cannot convert. Review the
  output before the first run.
- **Container jobs need Linux.** `container:` and `services:` run on Linux agents with the
  `docker` CLI.
- **Remote-login tasks are off by default.** SSH and WinRM tasks push into targets, which the
  pull model avoids. Turn them on with `MZ_ALLOW_REMOTE_LOGIN_TASKS=true` only where needed.
- **TLS is required.** Agents refuse `http://` except with `--insecure-dev` for local
  development.
