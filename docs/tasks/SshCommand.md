# SshCommand@1

> Status: implemented after v1, in batch Gated ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)). The server rejects it unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true`.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin sets `CI_ALLOW_REMOTE_LOGIN_TASKS=true`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Runs shell commands, a script file or an inline script on a remote machine over SSH.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents. The target runs an SSH server; `script` and `inline` need a POSIX shell there. |
| Requirements | The OpenSSH client, `ssh` (and `scp` for `script` and `inline`), on the step's `PATH`. A connection with a passphrase or a password needs OpenSSH 8.4 or later, and on Windows Git for Windows' OpenSSH first on the `PATH` ([TD-204](../tech-debt.md#register)). |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `CI_ALLOW_REMOTE_LOGIN_TASKS=true`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `sshEndpoint` | — | connection:ssh | — | An `ssh` connection, URL `ssh://host[:port]` | Yes | SSH connection to the target: host, port (22 when the URL has none), user name, and a private key with its optional passphrase, or a password, with optional `knownHosts` lines that pin the host key. |
| `runOptions` | — | pickList | `commands` | `commands`, `script`, `inline` | Yes | What to run: `commands` one by one, a local `script` file copied to the target, or an `inline` script. |
| `commands` | — | multiLine | — | — | When `runOptions` = `commands` | Shell commands, one per line. Each non-empty line runs as its own command. |
| `scriptPath` | — | filePath | — | — | When `runOptions` = `script` | Local script file. The task copies it to the target and runs it there. |
| `inline` | — | multiLine | — | — | When `runOptions` = `inline` | Script text. The task writes it to a file on the target and runs it. |
| `interpreterCommand` | — | string | `/bin/bash` | — | No. Shown when `runOptions` = `inline` | Interpreter for the inline script, such as `/bin/bash` or `/usr/bin/env python3`. |
| `args` | — | string | — | — | No. Shown when `runOptions` = `script` | Arguments for the script file, as the remote shell splits them. |
| `failOnStdErr` | — | boolean | `true` | — | No | Fail when the remote side writes to standard error. |
| `interactiveSession` | — | boolean | `false` | `false` | No | Not supported: `true` is a compile error. The task answers no remote prompts, so give the remote user passwordless `sudo` for the commands. |
| `readyTimeout` | — | string | `20000` | Whole milliseconds above 0 | Yes | Milliseconds to wait for the connection and the SSH handshake, rounded up to whole seconds. |
| `interactiveKeyboardAuthentication` | — | boolean | `false` | — | No | With a password connection, also log in with keyboard-interactive authentication, for servers that turn password authentication off. |
| `enableRemoteLoggingCommands` | — | boolean | `false` | — | No | Run `##ci[...]` logging commands found in the remote output. When `false`, they are printed as plain text. Turn it on only when you trust the target. |

## Outputs

None.

## Behaviour

The agent drives the OpenSSH client on the step's `PATH`. It never reads the agent user's ssh
config, keys, known_hosts or ssh-agent: every run gets `-F none`, `IdentityAgent=none` and a
folder of the step's own in `Agent.TempDirectory`, removed when the step ends, that holds:

- a `known_hosts` file. With the connection's `knownHosts` set, it holds those lines and the
  host key must match one (`StrictHostKeyChecking=yes`); for a port other than 22 the lines
  name the host as `[host]:port`. Without `knownHosts`, the file starts empty, the key the host
  offers is trusted (`StrictHostKeyChecking=accept-new`) and the step gets a warning that the
  host key is not pinned. An empty file of the step's own stands in for the machine's global
  `known_hosts` (`GlobalKnownHostsFile`), so only the step's file counts.
- the private key, readable by the agent's user only, given with `-i` and
  `IdentitiesOnly=yes`.
- an askpass script, when the connection has a passphrase or a password. `ssh` runs it through
  `SSH_ASKPASS` with `SSH_ASKPASS_REQUIRE=force`, and it prints the secret from the
  environment. A wrong answer is not asked again (`NumberOfPasswordPrompts=1`). Without a
  secret, ssh runs with `BatchMode=yes`.

No secret is on a command line, and the connection's key, passphrase and password are masked in
the log.

1. The compiler rejects the pipeline unless `CI_ALLOW_REMOTE_LOGIN_TASKS` is `true`, and the
   scheduler checks the setting again when the job starts.
2. Connect to the target with `sshEndpoint`. A connection or handshake that takes longer than
   `readyTimeout` milliseconds (`ConnectTimeout`, in whole seconds) fails the task.
3. Run the work that `runOptions` selects:
   - `commands`: each non-empty line in turn, each in its own `ssh` run. The first line that
     fails stops the run.
   - `script`: copy `scriptPath`, with Windows line ends turned into `\n`, with `scp` into the
     remote user's home folder as `ci-ssh-<random>`, then run
     `chmod +x <file> && ./<file> <args>` and delete the file, in the same `ssh` run.
   - `inline`: copy `inline` the same way, run `<interpreterCommand> <file>`, then delete it.
4. Remote output goes to the step log. `##ci[...]` lines in it run as logging commands only
   with `enableRemoteLoggingCommands: true`.
5. A non-zero exit code fails the task. With `failOnStdErr: true`, output on standard error
   fails it too. `ssh` itself prints only errors (`LogLevel=ERROR`), so its own notices do
   not.

Differences from the reference behaviour:

- The agent uses the OpenSSH client, not an SSH library, so the handshake timeout is whole
  seconds.
- `interactiveSession: true` is a compile error: no remote prompt is answered.
- Each command line is its own SSH connection ([TD-205](../tech-debt.md#register)).
- `script` and `inline` need a POSIX shell (`chmod`, `rm`) on the target.

## Examples

```yaml
steps:
  - task: SshCommand@1
    inputs:
      sshEndpoint: web01-ssh
      runOptions: commands
      commands: |
        sudo systemctl restart orders-api
        systemctl is-active orders-api
      readyTimeout: '20000'
```

## Migrating

See [task-map](../migration/task-map.md).
