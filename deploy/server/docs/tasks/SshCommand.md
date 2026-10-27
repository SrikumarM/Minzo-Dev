# SshCommand@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Gated. Logs in to remote machines, so it is off unless an admin sets `allowRemoteLoginTasks`.

> **Warning:** this task logs in to another machine with stored credentials, which breaks the platform's pull-only model. The server rejects it unless an admin enables `allowRemoteLoginTasks`. Prefer a deployment job that runs on the target's own agent.

## Purpose

Runs shell commands, a script file or an inline script on a remote machine over SSH.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents. The target runs an SSH server. |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |
| Server setting | `allowRemoteLoginTasks` must be on. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `sshEndpoint` | — | connection:ssh | — | — | Yes | SSH connection to the target: host, port, user name, and a private key with its passphrase (or a password). |
| `runOptions` | — | pickList | `commands` | `commands`, `script`, `inline` | Yes | What to run: `commands` one by one, a local `script` file copied to the target, or an `inline` script. |
| `commands` | — | multiLine | — | — | When `runOptions` = `commands` | Shell commands, one per line. Each line runs as its own command. |
| `scriptPath` | — | filePath | — | — | When `runOptions` = `script` | Local script file. The task copies it to the target and runs it there. |
| `inline` | — | multiLine | — | — | When `runOptions` = `inline` | Script text. The task writes it to a file on the target and runs it. |
| `interpreterCommand` | — | string | `/bin/bash` | — | No. Shown when `runOptions` = `inline` | Interpreter for the inline script, such as `/bin/bash` or `/usr/bin/env python3`. |
| `args` | — | string | — | — | No. Shown when `runOptions` = `script` | Arguments for the script file. |
| `failOnStdErr` | — | boolean | `true` | — | No | Fail when the remote side writes to standard error. |
| `interactiveSession` | — | boolean | `false` | — | No | Open a pseudo-terminal and answer password prompts, such as `sudo`, with the connection's password. |
| `readyTimeout` | — | string | `20000` | — | Yes | Milliseconds to wait for the SSH handshake to finish. |
| `interactiveKeyboardAuthentication` | — | boolean | `false` | — | No | Log in with keyboard-interactive authentication, for servers that turn password authentication off. |
| `enableRemoteLoggingCommands` | — | boolean | `false` | — | No | Run `##ci[...]` logging commands found in the remote output. When `false`, they are printed as plain text. Turn it on only when you trust the target. |

## Outputs

None.

## Behaviour

1. At compile time, the server rejects the pipeline when `allowRemoteLoginTasks` is off.
2. Connect to the target with `sshEndpoint`. A handshake that takes longer than `readyTimeout`
   milliseconds fails the task.
3. Run the work that `runOptions` selects:
   - `commands`: each line in turn. The first line that fails stops the run.
   - `script`: copy `scriptPath` to a temporary file on the target, run it with `args`, then
     delete it.
   - `inline`: write `inline` to a temporary file on the target, run it with
     `interpreterCommand`, then delete it.
4. Remote output goes to the step log. `##ci[...]` lines in it run as logging commands only
   with `enableRemoteLoggingCommands: true`.
5. A non-zero exit code fails the task. With `failOnStdErr: true`, output on standard error
   fails it too.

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
