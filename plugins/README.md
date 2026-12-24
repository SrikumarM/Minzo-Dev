# Machine tasks

Plugin tasks that set up the machine the agent runs on: services, packages, features, files, users, the registry and the firewall. Each one is a Go program packed as a plugin bundle ([docs/plugin-sdk.md](../docs/plugin-sdk.md)) and imported like any other plugin task. They act on the agent's own machine only. There is no SSH or WinRM: to change a machine, run an agent on it.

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
| `LinuxCron@1` | linux-x64 | Keeps one named cron job or variable in a user's crontab or in /etc/cron.d, or removes it |
| `LinuxSysctl@1` | linux-x64 | Sets a kernel parameter now and keeps it across restarts |
| `LinuxMount@1` | linux-x64 | Mounts or unmounts a file system and keeps its /etc/fstab line |
| `LinuxAuthorizedKey@1` | linux-x64 | Adds SSH public keys to a user's authorized_keys file, or removes them |
| `LinuxSudoers@1` | linux-x64 | Keeps one sudo rule in /etc/sudoers.d, checked with visudo before it goes in place |
| `LinuxSelinux@1` | linux-x64 | Sets the SELinux mode, policy and booleans |
| `LinuxHostname@1` | linux-x64 | Sets the host name in /etc/hostname and the kernel, and optionally /etc/hosts |
| `LinuxTimezone@1` | linux-x64 | Sets the time zone, and whether the hardware clock keeps UTC |
| `LinuxStat@1` | linux-x64 | Reads a path's type, size, owner, mode, times and checksum into output variables; changes nothing |
| `LinuxPip@1` | linux-x64 | Installs, removes or upgrades Python packages, system-wide or in a virtualenv |
| `LinuxArchive@1` | linux-x64 | Makes a .tar.gz, .tar or .zip of files, written again only when its content would differ |
| `LinuxLimits@1` | linux-x64 | Keeps one pam_limits entry, such as a user's open file limit |
| `LinuxModprobe@1` | linux-x64 | Loads or unloads a kernel module, and optionally loads it at boot with its options |
| `LinuxAlternatives@1` | linux-x64 | Picks the program an alternatives group, such as java or editor, points to |
| `LinuxLocale@1` | linux-x64 | Generates or removes a locale, and optionally makes it the system default |
| `LinuxKnownHosts@1` | linux-x64 | Adds a host's key to a known_hosts file, or removes the host's keys |
| `LinuxFilesystem@1` | linux-x64 | Creates or grows a filesystem; refuses a device that is mounted, in use or holds data unless forced |
| `LinuxSnap@1` | linux-x64 | Installs, removes or refreshes snap packages |
| `WinService@1` | windows-x64 | Starts, stops or restarts a Windows service, and sets its start mode |
| `WinFeature@1` | windows-x64 | Turns Windows features (Server roles, or client optional features) on or off; sets `restartNeeded` |
| `WinPackage@1` | windows-x64 | Installs or removes an MSI or EXE, checked by its product id; sets `restartNeeded` |
| `WinFirewallRule@1` | windows-x64 | Creates, changes or removes a local firewall rule |
| `WinUser@1` | windows-x64 | Creates, changes or removes a local user and its groups |
| `WinGroup@1` | windows-x64 | Creates or removes a local group and manages its members |
| `WinRegistry@1` | windows-x64 | Makes sure a registry key or value exists with the given data, or is gone |
| `WinEnvironment@1` | windows-x64 | Sets or removes a machine or user environment variable, and PATH entries |
| `WinFile@1` | windows-x64 | Makes sure a file or folder exists or is gone, with its read-only and hidden bits |
| `WinLineInFile@1` | windows-x64 | Makes sure a line is, or is not, in a text file, keeping its encoding and line endings |
| `WinWaitFor@1` | windows-x64 | Waits for a TCP port, or for a file or a pattern in it |
| `WinAcl@1` | windows-x64 | Gives or removes one account's access to a file or folder, and sets its owner and inheritance |
| `WinShare@1` | windows-x64 | Creates, changes or removes an SMB share and its access |
| `WinScheduledTask@1` | windows-x64 | Creates, changes or removes a Task Scheduler task |
| `WinCertificate@1` | windows-x64 | Imports a certificate into a certificate store, or removes one |
| `WinHosts@1` | windows-x64 | Makes sure a host name maps to an IP address in the hosts file, or is gone from it |
| `WinDnsClient@1` | windows-x64 | Sets the DNS servers of a network adapter, or gives them back to DHCP |
| `WinStat@1` | windows-x64 | Reads a path's size, times, owner, checksum and version into output variables; changes nothing |
| `WinChocolatey@1` | windows-x64 | Installs, upgrades or removes Chocolatey packages (needs choco on the agent) |
| `WinTimezone@1` | windows-x64 | Sets the time zone |
| `WinHostname@1` | windows-x64 | Renames the machine, taking effect at the next restart, which the task never starts; sets `restartNeeded` |
| `WinPageFile@1` | windows-x64 | Sets the page file to system-managed, or sets or removes one drive's page file |
| `WinRobocopy@1` | windows-x64 | Copies or mirrors a folder with robocopy, copying only the files that differ |
| `WinDsc@1` | windows-x64 | Brings one PowerShell DSC resource to the given settings, only when its own test says it differs |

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
- **`changed` output.** Every task sets the output variable `changed` to `true` or `false`, also when it fails after a change.
- **`checkOnly` input.** A boolean, default `false`. When `true` the task logs each change as `Would ...`, makes none, and sets `changed` to what a real run would have changed. LinuxWaitFor and WinWaitFor check once, do not wait, and log whether the condition holds now.
- **Plain log text.** A task's own log lines, and the output of a program it runs, never start with `##`: a file name or program output cannot pass for a logging command.
- **Errors.** A task that cannot do its job writes an error issue, sets the result to Failed and exits 1.
- **Optional inputs mean "leave it".** An optional input left out keeps that part of the machine as it is.

## Rules for a new task

- **Own code only.** These tasks are written from scratch under Apache-2.0. Never copy code or documentation text from tools under another licence, such as GPL-3.0. Similar input names are fine.
- **Names.** `Linux<Thing>` or `Win<Thing>`, never the name of a built-in task (docs/tasks/README.md).
- **Handler.** `process` with `target: bin/task` and `platforms: [linux-x64]`, or `target: bin/task.exe` and `platforms: [windows-x64]`. The import checks that the target is a file of the zip, so a Windows target names the `.exe`.
- **Code.** Standard library first; `golang.org/x/sys` is the only other module. Keep the logic testable with the system calls faked, so `go test ./...` passes on any OS.
- A new `id` (a UUID v4) per task, kept the same across its versions.

Changing the machine needs rights the agent may not have. On Windows the agent must run with administrator rights; a `checkOnly` run needs only read rights. On Linux the packaged agent runs as the `minzo` user, so `systemctl start`, package installs, user and firewall changes and edits of files under `/etc` fail unless the agent runs as root (or, for services, a polkit rule allows that user to manage the units); reading state and `checkOnly` work either way.
