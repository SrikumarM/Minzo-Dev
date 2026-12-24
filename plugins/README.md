# Machine tasks

Plugin tasks that set up the machine the agent runs on: services, packages, files, users and the firewall. Each one is a Go program packed as a plugin bundle ([docs/plugin-sdk.md](../docs/plugin-sdk.md)) and imported like any other plugin task. They act on the agent's own machine only. There is no SSH or WinRM: to change a machine, run an agent on it.

| Task | Runs on | What it does |
|---|---|---|
| `LinuxService@1` | linux-x64 | Starts, stops, restarts or reloads a systemd unit, and enables or disables it |
| `LinuxPackage@1` | linux-x64 | Installs, removes or upgrades packages with apt, dnf, yum, zypper or apk |
| `LinuxPackageRepo@1` | linux-x64 | Adds or removes a package repository and its signing key |
| `LinuxFirewall@1` | linux-x64 | Opens or closes a port or service with firewalld or ufw |
| `LinuxUser@1` | linux-x64 | Creates, changes or removes a local user |
| `LinuxGroup@1` | linux-x64 | Creates, changes the id of, or removes a local group |
| `LinuxFile@1` | linux-x64 | Makes sure a file, folder or link exists or is gone, with its owner and mode |
| `LinuxLineInFile@1` | linux-x64 | Makes sure a line is, or is not, in a text file |
| `LinuxBlockInFile@1` | linux-x64 | Keeps a marked block of text in a file |
| `LinuxReplace@1` | linux-x64 | Replaces every match of a pattern in a file |
| `LinuxWaitFor@1` | linux-x64 | Waits for a TCP port, or for a file or a pattern in it |
| `WinService@1` | windows-x64 | Starts, stops or restarts a Windows service, and sets its start mode |

## Layout

```
plugins/
  internal/task/        shared code: inputs, logging commands, the changed/checkOnly rule
  internal/textfile/    shared code: read and write a text file keeping its line endings, owner and mode
  linux/<Name>/         a Linux task: task.yaml, main.go, its logic and tests
  windows/<Name>/       a Windows task: the same, with the Windows calls in *_windows.go
  tools/bundle/         writes the zip, as the build image has no zip tool
  build.sh              tests, builds and zips every task into dist/
```

## Build and import

```bash
bash plugins/build.sh                                   # needs Docker; writes plugins/dist/<Name>-<version>.zip
minzo-server task import plugins/dist/LinuxService-1.0.0.zip
```

Or upload the zip with **Import task** on **Agents > Tasks**. A version is imported once, so raise `version` in `task.yaml` for every change.

## Using a task

```yaml
steps:
  - task: LinuxService@1
    name: web                  # a name is needed to read the changed output
    inputs:
      name: nginx
      state: started
      enabled: true
  - script: echo "changed: $(web.changed)"
```

## The contract every task keeps

- **Idempotent.** A task reads the current state first and changes only what differs. Running it twice in a row changes nothing the second time, except actions that are changes by nature, such as `restarted`.
- **`changed` output.** Every task sets the output variable `changed` to `true` or `false`.
- **`checkOnly` input.** A boolean, default `false`. When `true` the task logs each change as `Would ...`, makes none, and sets `changed` to what a real run would have changed.
- **Errors.** A task that cannot do its job writes an error issue, sets the result to Failed and exits 1.
- **Optional inputs mean "leave it".** An optional input left out keeps that part of the machine as it is.

## Rules for a new task

- **Own code only.** These tasks are written from scratch under Apache-2.0. Ansible is GPL-3.0: never copy its code or its documentation text. Similar input names are fine.
- **Names.** `Linux<Thing>` or `Win<Thing>`, never the name of a built-in task (docs/tasks/README.md).
- **Handler.** `process` with `target: bin/task` and `platforms: [linux-x64]`, or `target: bin/task.exe` and `platforms: [windows-x64]`. The import checks that the target is a file of the zip, so a Windows target names the `.exe`.
- **Code.** Standard library first; `golang.org/x/sys` is the only other module. Keep the logic testable with the system calls faked, so `go test ./...` passes on any OS.
- A new `id` (a UUID v4) per task, kept the same across its versions.

Changing the machine needs rights the agent may not have. On Windows the agent must run with administrator rights; a `checkOnly` run needs only read rights. On Linux the packaged agent runs as the `minzo` user, so `systemctl start`, package installs, user and firewall changes and edits of files under `/etc` fail unless the agent runs as root (or, for services, a polkit rule allows that user to manage the units); reading state and `checkOnly` work either way.
