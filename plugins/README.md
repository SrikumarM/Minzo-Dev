# Machine tasks

Plugin tasks that set up the machine the agent runs on: packages, services, files, users, the registry, the firewall, disks, IIS and more. Each one is a Go program packed as a plugin bundle ([docs/plugin-sdk.md](../docs/plugin-sdk.md)) and imported like any other plugin task. They act on the agent's own machine only. There is no SSH or WinRM: to change a machine, run an agent on it.

There are 163 tasks: `Play*` helpers that run on both systems, `Linux*` tasks, `Win*` tasks, and `WinIis*` tasks for IIS.

## Helpers for both systems

These change nothing on the machine. They print, check, wait or set variables, so a pipeline can do what a configuration script does between its real steps.

| Task | Runs on | What it does |
|---|---|---|
| `PlayAssert@1` | linux-x64, windows-x64 | Check that every condition holds, written as template expressions over the job's variables, and fail the step when one does not, changing nothing. |
| `PlayDebug@1` | linux-x64, windows-x64 | Print a message, or the value of one variable, to the step log when the run's verbosity is high enough, changing nothing. |
| `PlayFail@1` | linux-x64, windows-x64 | Fail the step with a message, changing nothing; give the step a condition to fail the job only in some cases. |
| `PlayIncludeVars@1` | linux-x64, windows-x64 | Read a YAML or JSON file, or a folder of them, and set each top-level key as a variable of the job and an output of the step, changing nothing on the machine. |
| `PlayPause@1` | linux-x64, windows-x64 | Wait a set number of seconds or minutes on the agent, changing nothing; for a wait that needs no agent or a person's answer, use Wait, ManualPause or ManualApproval in a server job. |
| `PlayPing@1` | linux-x64, windows-x64 | Check that a task can run on the agent's machine, Linux or Windows, by setting the output ping to the data given, changing nothing. The data crash fails the step on purpose, to test what a pipeline does when a step fails. |
| `PlaySetFact@1` | linux-x64, windows-x64 | Set variables from name and value pairs, for later steps of the job as $(name) and for later jobs as output variables of the step, changing nothing on the machine. |

## Linux

| Task | Runs on | What it does |
|---|---|---|
| `LinuxAlternatives@1` | linux-x64 | Pick which program an alternatives group such as java or editor points to, adding or removing an alternative, changing only what differs. |
| `LinuxApt@1` | linux-x64 | Install, remove, upgrade or clean up Debian and Ubuntu packages on the agent's machine with apt-get, changing only what differs. |
| `LinuxAptKey@1` | linux-x64 | Add or remove an OpenPGP key that apt trusts, written with gpg into a keyring file, changing only what differs. |
| `LinuxAptRepository@1` | linux-x64 | Add, enable or remove a one-line apt source entry in /etc/apt/sources.list or sources.list.d, then update the package cache when it changed. |
| `LinuxArchive@1` | linux-x64 | Make a .tar.gz, .tgz, .tar or .zip archive of files and folders on the agent's machine, written again only when its content would differ. |
| `LinuxAssemble@1` | linux-x64 | Join the fragment files of a folder, in name order, into one file on the agent's machine, written only when the result differs. |
| `LinuxAuthorizedKey@1` | linux-x64 | Add SSH public keys to a user's authorized_keys file, or remove them. |
| `LinuxBlockInFile@1` | linux-x64 | Keep one block of lines between two marker lines in a text file, or remove it. |
| `LinuxCommand@1` | linux-x64 | Run one program with its arguments on the agent's machine, with no shell, unless a creates or removes path says it already ran. |
| `LinuxCopy@1` | linux-x64 | Copy a file, a folder or given text to a path on the agent's machine, with the wanted owner, group, mode and attributes, writing only files whose content differs. |
| `LinuxCron@1` | linux-x64 | Keep one named cron job or cron variable in a user's crontab or in a file under /etc/cron.d, or remove it. |
| `LinuxDeb822Repository@1` | linux-x64 | Add or remove an apt repository as a deb822 .sources file in /etc/apt/sources.list.d, with its signing key, rewriting the file only when it differs. |
| `LinuxDebconf@1` | linux-x64 | Read a package's debconf answers, or preseed one answer, changing it only when it differs. |
| `LinuxDnf@1` | linux-x64 | Install, upgrade or remove packages, groups, module streams and .rpm files with dnf, changing only what differs. |
| `LinuxDnf5@1` | linux-x64 | Install, upgrade or remove packages, groups and .rpm files with dnf5, changing only what differs. |
| `LinuxDpkgSelections@1` | linux-x64 | Set what dpkg should do with a package (install, hold, deinstall or purge), changing it only when it differs. |
| `LinuxExpect@1` | linux-x64 | Run a command on a terminal and type the answers to the questions it asks, such as passwords or confirmations. |
| `LinuxFacts@1` | linux-x64 | Gather facts about the agent's machine (distribution, kernel, hardware, mounts, network, virtualization, users and local fact files) into a JSON result and output variables, changing nothing. |
| `LinuxFetch@1` | linux-x64 | Copy a file from the agent's machine into the job's artifact staging folder, checked by its SHA-1, for a later step to publish. |
| `LinuxFile@1` | linux-x64 | Make sure a path is a file, folder, symbolic or hard link, or is gone, with the wanted owner, group, mode, times, attributes and SELinux context. |
| `LinuxFilesystem@1` | linux-x64 | Create a filesystem on a block device or image file, refusing a device that is mounted, in use, or holds other data unless told to overwrite it. |
| `LinuxFind@1` | linux-x64 | List the files, folders or links under folders on the agent's machine that match names, age, size, mode or content, changing nothing. |
| `LinuxFirewall@1` | linux-x64 | Open or close a port or a service in firewalld or ufw on the agent's machine, changing only what differs. |
| `LinuxGetUrl@1` | linux-x64 | Download a file over HTTP or HTTPS to the agent's machine when it is missing or differs, checked against a checksum if one is given. |
| `LinuxGetent@1` | linux-x64 | Look up entries of a name service database (users, groups, hosts and others) on the agent's machine with getent, changing nothing. |
| `LinuxGit@1` | linux-x64 | Clone a git repo on the agent's machine, or bring an existing clone to a branch, tag or commit, changing only what differs. |
| `LinuxGroup@1` | linux-x64 | Create, change the id of, or remove a local group on the agent's machine, changing only what differs. |
| `LinuxHostname@1` | linux-x64 | Set the host name of the agent's machine in /etc/hostname and the kernel, changing only what differs. |
| `LinuxIptables@1` | linux-x64 | Add or remove one iptables or ip6tables rule, or flush a chain, set a chain's policy or create and delete a chain, changing only what differs. |
| `LinuxKnownHosts@1` | linux-x64 | Add a host's public key to a known_hosts file, or remove every key of a host, so ssh can trust it without asking. |
| `LinuxLimits@1` | linux-x64 | Keep one pam_limits entry, such as the open file limit of a user, in a limits file. |
| `LinuxLineInFile@1` | linux-x64 | Make sure one line is in a text file, or is not, replacing or removing the lines a regular expression finds. |
| `LinuxLocale@1` | linux-x64 | Generate or remove a locale on the agent's machine and optionally make it the system default, changing only what differs. |
| `LinuxModprobe@1` | linux-x64 | Load or unload a kernel module on the agent's machine and, if asked, load it at every boot with its options. |
| `LinuxMount@1` | linux-x64 | Mount or unmount a file system on the agent's machine and keep its /etc/fstab line, changing only what differs. |
| `LinuxMountFacts@1` | linux-x64 | Read the mounted and configured file systems of the agent's machine, with their device, type, options, size and use, changing nothing. |
| `LinuxPackage@1` | linux-x64 | Install, remove or upgrade packages on the agent's machine with apt-get, dnf, yum, zypper or apk, changing only what differs. |
| `LinuxPackageFacts@1` | linux-x64 | List the packages installed on the agent's machine, with their versions and architectures, from its package manager, changing nothing. |
| `LinuxPackageRepo@1` | linux-x64 | Add or remove a package repository on the agent's machine for apt, dnf, yum or zypper, rewriting its file only when it differs. |
| `LinuxPip@1` | linux-x64 | Install, remove or upgrade Python packages with pip on the agent's machine, system-wide or in a virtualenv, changing only what differs. |
| `LinuxReboot@1` | linux-x64 | Ask the agent to restart its Linux machine after the job ends and its result is sent; put the checks that need the restarted machine in a later job on the same agent. |
| `LinuxReplace@1` | linux-x64 | Replace every match of a regular expression in a text file, writing the file only when its text changes. |
| `LinuxRpmKey@1` | linux-x64 | Import an OpenPGP key into the rpm database, or remove one, changing only what differs. |
| `LinuxScript@1` | linux-x64 | Run a script file from the repository, or an absolute path, with its arguments on the agent's machine, unless a creates or removes path says it already ran. |
| `LinuxSelinux@1` | linux-x64 | Set the SELinux mode, policy and booleans on the agent's machine, changing only what differs. |
| `LinuxService@1` | linux-x64 | Start, stop, restart, reload, enable or disable a systemd unit on the agent's machine, changing only what differs. |
| `LinuxServiceFacts@1` | linux-x64 | List every service on the agent's machine with its state, start setting and service manager (systemd, OpenRC, Upstart or SysV init), changing nothing. |
| `LinuxShell@1` | linux-x64 | Run shell commands with /bin/sh (or another shell) on the agent's machine, unless a creates or removes path says they already ran. |
| `LinuxSlurp@1` | linux-x64 | Read a small file on the agent's machine into an output variable as base64, changing nothing. |
| `LinuxSnap@1` | linux-x64 | Install, remove or refresh snap packages on the agent's machine, changing only what differs. |
| `LinuxStat@1` | linux-x64 | Read the type, size, owner, mode, time and optional checksum, content type, attributes and SELinux label of a path on the agent's machine into output variables, changing nothing. |
| `LinuxSubversion@1` | linux-x64 | Check out, update, switch or export a Subversion repo on the agent's machine, changing only what differs. |
| `LinuxSudoers@1` | linux-x64 | Keep one sudo rule file in /etc/sudoers.d, checked with visudo before it goes in place, or remove it. |
| `LinuxSysctl@1` | linux-x64 | Set a kernel parameter now and keep it across restarts in a sysctl file, or remove it from that file. |
| `LinuxSystemd@1` | linux-x64 | Start, stop, restart, reload, enable, disable, mask or unmask a systemd unit of the system or user manager, changing only what differs, and report the unit's state. |
| `LinuxSysvinit@1` | linux-x64 | Start, stop, restart or reload a service with an /etc/init.d script, and turn its start at boot on or off per runlevel, changing only what differs. |
| `LinuxTempfile@1` | linux-x64 | Create a new, uniquely named temporary file or folder on the agent's machine and give its path to later steps. |
| `LinuxTemplate@1` | linux-x64 | Render a Jinja2-style template file with the job's variables and write the result to a file, only when its content differs. |
| `LinuxTimezone@1` | linux-x64 | Set the time zone of the agent's machine, and whether the hardware clock keeps UTC or local time, changing only what differs. |
| `LinuxUnarchive@1` | linux-x64 | Extract a zip, tar, .tar.gz, .tar.bz2, .tar.xz or .tar.zst archive into a folder on the agent's machine, writing only the entries that differ and never outside that folder. |
| `LinuxUri@1` | linux-x64 | Send an HTTP or HTTPS request from the agent's machine, check its status, and give the response to later steps or save it in a file. |
| `LinuxUser@1` | linux-x64 | Create, change or remove a local user account on the agent's machine, changing only what differs. |
| `LinuxWaitFor@1` | linux-x64 | Wait until a TCP port opens, closes or has no active connections left, or a file appears, disappears or holds a pattern, and fail when the timeout passes. |
| `LinuxYumRepository@1` | linux-x64 | Keep one repository section in a dnf or yum .repo file with the given settings, or remove it, leaving the rest of the file as it is. |

## Windows

| Task | Runs on | What it does |
|---|---|---|
| `WinAcl@1` | windows-x64 | Give or remove one account's access to a file or folder, and set its owner and inheritance, changing only what differs. |
| `WinAclInheritance@1` | windows-x64 | Turn on or off whether a file or folder takes its access entries from its parent folder, changing only what differs. |
| `WinAuditPolicySystem@1` | windows-x64 | Set which events of an audit category or subcategory the machine writes to the Security log, success, failure or none, changing only what differs. |
| `WinAuditRule@1` | windows-x64 | Add, change or remove one account's audit entry on a file, folder or registry key, so Windows logs that account's access to it. |
| `WinAutoLogon@1` | windows-x64 | Turn on automatic logon of one account at start-up, with its password kept as an LSA secret, or turn it off. |
| `WinCapability@1` | windows-x64 | Add or remove Windows capabilities (features on demand), such as OpenSSH.Server, on the agent's machine, changing only what differs. |
| `WinCapabilityInfo@1` | windows-x64 | List the Windows capabilities (features on demand), such as OpenSSH.Server, of the agent's machine with their state and sizes, changing nothing; DISM needs an agent running as administrator, also to read. |
| `WinCertificate@1` | windows-x64 | Import a certificate into a Windows certificate store, or remove one, changing nothing when it is already as wanted. |
| `WinCertificateInfo@1` | windows-x64 | List the certificates of a certificate store on the agent's machine, with their names, dates, key usages and whether a private key is linked, changing nothing. |
| `WinChocolatey@1` | windows-x64 | Install, upgrade or remove Chocolatey packages on the agent's machine, only when they are not already in the wanted state. |
| `WinCommand@1` | windows-x64 | Run one program on the agent's Windows machine without a shell, unless a creates or removes path says it already ran. |
| `WinComputerDescription@1` | windows-x64 | Set the agent machine's description and its registered owner and organization. |
| `WinCopy@1` | windows-x64 | Copy a file, a folder or given text to a path on a Windows machine, writing only the files whose content differs. |
| `WinCredential@1` | windows-x64 | Create, change or remove one Credential Manager entry of the account the agent runs as. |
| `WinDhcpLease@1` | windows-x64 | Turn an IPv4 lease of the DHCP Server on the agent's machine into a reservation, or create, change, release or remove a lease or reservation. |
| `WinDiskInfo@1` | windows-x64 | List the disks of a Windows machine, or the one picked by number, unique id or path, with their partitions, volumes and backing devices, changing nothing. |
| `WinDnsClient@1` | windows-x64 | Set the DNS servers of a network adapter on the agent's machine, or give them back to DHCP, changing only the adapters whose list differs. |
| `WinDnsRecord@1` | windows-x64 | Keep the records of one name and type in a zone of the DNS Server on the agent's machine, adding and removing only the values that differ. |
| `WinDnsRecordInfo@1` | windows-x64 | List the records of a zone on the DNS server running on this Windows machine, all of them or those of one name or type, changing nothing. |
| `WinDnsZone@1` | windows-x64 | Create, change or remove a zone on the DNS Server of the agent's machine, changing only the settings that differ. |
| `WinDsc@1` | windows-x64 | Bring one PowerShell Desired State Configuration resource to the given settings on the agent's machine, changing it only when its own test says it differs. |
| `WinDsc3@1` | windows-x64 | Test a DSC version 3 configuration document with the dsc command on the agent's machine, and set it only when a resource is not in its desired state. |
| `WinEnvironment@1` | windows-x64 | Set, extend or remove a lasting environment variable on the agent's machine, changing only what differs. |
| `WinEventlog@1` | windows-x64 | Create, change, clear or remove a classic event log and its sources on the agent's machine, changing only what differs. |
| `WinFacts@1` | windows-x64 | Gather facts about the agent's Windows machine (version, names, domain, memory, processors, network, BIOS, virtualization, environment, uptime, PowerShell version and local fact files) into a JSON result and output variables, changing nothing. |
| `WinFeature@1` | windows-x64 | Install or remove Windows Server roles and features, or Windows optional features on a client, on the agent's machine, changing only what differs. |
| `WinFeatureInfo@1` | windows-x64 | List the Windows features of the agent's machine (Server roles and features, or a client's optional features) and whether each is installed, changing nothing. |
| `WinFile@1` | windows-x64 | Make sure a path on a Windows machine is a file or a folder, or is gone, with the wanted read-only and hidden attributes. |
| `WinFileCompression@1` | windows-x64 | Turn NTFS compression on or off for a file or folder, and optionally for everything in the folder, changing only what differs. |
| `WinFind@1` | windows-x64 | List the files, folders or links under folders on a Windows machine that match name, age and size rules, with their attributes, changing nothing. |
| `WinFirewall@1` | windows-x64 | Turn the Windows firewall on or off for the Domain, Private and Public profiles and set their default inbound and outbound actions, changing only what differs. |
| `WinFirewallRule@1` | windows-x64 | Create, update or remove a Windows Defender Firewall rule on the agent's machine, changing only the settings that differ. |
| `WinFirewallRuleInfo@1` | windows-x64 | List the rules of the agent's Windows firewall with their direction, action, ports, addresses, program and profiles, changing nothing. |
| `WinFormat@1` | windows-x64 | Format a volume of the agent's machine with a file system and label, only when it does not have that file system yet; never the Windows volume or the one holding the agent. |
| `WinFormatInfo@1` | windows-x64 | List the volumes of a Windows machine with their file system, label, allocation unit size and free space, or the one picked by drive letter, path or label, changing nothing. |
| `WinGetUrl@1` | windows-x64 | Download a file over HTTP or HTTPS to the Windows agent's machine, replacing it only when its content differs and keeping its permissions. |
| `WinGroup@1` | windows-x64 | Create, change or remove a local group on the agent's machine and its members, changing only what differs. |
| `WinGroupMembership@1` | windows-x64 | Add or remove members of an existing local group on the agent's machine, or make the listed members the only ones, changing only what differs. |
| `WinHostname@1` | windows-x64 | Rename the agent's machine, to take effect at the next restart, which this task never starts. |
| `WinHosts@1` | windows-x64 | Make sure a host name maps to an IP address in the Windows hosts file, or is gone from it, keeping comments and other lines. |
| `WinHotfix@1` | windows-x64 | Install or remove a Windows update from an .msu or .cab file on the agent's machine; it never restarts the machine and sets rebootRequired instead. |
| `WinHttpProxy@1` | windows-x64 | Sets the machine-wide WinHTTP proxy that netsh winhttp shows, or turns it off for direct access. |
| `WinInetProxy@1` | windows-x64 | Sets the Internet Options proxy of the account the agent runs as, for the LAN or one dial-up or VPN connection. |
| `WinInitializeDisk@1` | windows-x64 | Initialize a new, empty disk of the agent's machine with a GPT or MBR partition style, and bring it online or take it offline; never the system or boot disk. |
| `WinInitializeDiskInfo@1` | windows-x64 | List the disks of a Windows machine with their partition style and whether they are initialized, online and writable, or the one picked by number, unique id or path, changing nothing. |
| `WinLineInFile@1` | windows-x64 | Make sure one line is in a text file on a Windows machine, or is not, keeping the file's encoding and line endings. |
| `WinListenPortsFacts@1` | windows-x64 | List the TCP and UDP ports open on the agent's Windows machine, with the process, account and start time that own each, into a JSON result and output variables, changing nothing. |
| `WinMappedDrive@1` | windows-x64 | Map a drive letter to a network share for the account the agent runs as, or remove the mapping, changing only what differs. |
| `WinOptionalFeature@1` | windows-x64 | Enable or disable Windows optional features by their DISM names on the agent's machine, changing only what differs. |
| `WinOwner@1` | windows-x64 | Make one account the owner of a file or folder, and optionally of everything in the folder, changing only what differs. |
| `WinPackage@1` | windows-x64 | Install or remove an MSI, MSP, EXE or MSIX package on the agent's machine, only when it is not already in the wanted state. |
| `WinPageFile@1` | windows-x64 | Set the page file of the agent's machine to system-managed sizes for all drives, or set or remove the page file of one drive, changing only what differs. |
| `WinPartition@1` | windows-x64 | Create, resize, change or remove a partition of a disk of the agent's machine, changing only what differs; never removes or shrinks the Windows partition or the one holding the agent. |
| `WinPartitionInfo@1` | windows-x64 | List the partitions of the disks on a Windows machine, or the ones picked by disk, number or drive letter, changing nothing. |
| `WinPath@1` | windows-x64 | Add folders to, or remove them from, a lasting path-like environment variable such as PATH, keeping its other entries. |
| `WinPowershell@1` | windows-x64 | Run a PowerShell script on the agent's machine that reports through an $mz object whether it changed anything, whether it failed, and a result for later steps. |
| `WinProductFacts@1` | windows-x64 | Read the Windows product id, edition, license channel and activation state, whether the firmware holds a product key, and the BIOS facts of the agent's machine into a JSON result and output variables, changing nothing. |
| `WinReboot@1` | windows-x64 | Ask the agent to restart its Windows machine after the job ends and its result is sent; put the checks that need the restarted machine in a later job on the same agent. |
| `WinRebootInfo@1` | windows-x64 | Read whether the agent's Windows machine waits for a restart, and why, from the registry markers that servicing, Windows Update, file renames, a computer rename and a domain join leave, changing nothing and never restarting. |
| `WinRegStat@1` | windows-x64 | Read whether a registry key or value exists, with its type and data, the key's subkeys and its values, into a JSON result and output variables, changing nothing. |
| `WinRegion@1` | windows-x64 | Set the home location, regional format and system locale, and copy them to the welcome screen and new user profiles. |
| `WinRegistry@1` | windows-x64 | Create, set or delete a registry key or value on the agent's machine, changing only what differs. |
| `WinRobocopy@1` | windows-x64 | Copy or mirror a folder on the agent's machine with robocopy.exe, copying only the files that differ. |
| `WinRoute@1` | windows-x64 | Adds a static IPv4 route that is kept across restarts, or removes it. |
| `WinScheduledTask@1` | windows-x64 | Create, change or remove a Task Scheduler task on the agent's machine, changing only the parts that differ. |
| `WinScheduledTaskInfo@1` | windows-x64 | List the tasks of a Task Scheduler folder on the agent's machine, and read one task's actions, triggers, account, settings and last and next run, changing nothing. |
| `WinService@1` | windows-x64 | Create, configure, start, stop, pause or delete a Windows service on the agent's machine, changing only what differs. |
| `WinServiceInfo@1` | windows-x64 | List the Windows services and drivers of the agent's machine with their state, start mode, account, failure actions and triggers, changing nothing. |
| `WinShare@1` | windows-x64 | Create, change or remove an SMB file share on the agent's machine, changing only the settings and access entries that differ. |
| `WinShell@1` | windows-x64 | Run a script on the agent's Windows machine with PowerShell, cmd or another shell, unless a creates or removes path says it already ran. |
| `WinSlurp@1` | windows-x64 | Read a small file on a Windows machine and set its bytes, base64 encoded, as an output variable, changing nothing. |
| `WinStat@1` | windows-x64 | Read facts about a file, folder or link on a Windows machine, such as its size, times, owner and version, and set them as output variables, changing nothing. |
| `WinTempfile@1` | windows-x64 | Create a new, empty file or folder with a unique name on a Windows machine and set its path as an output variable. |
| `WinTemplate@1` | windows-x64 | Render a Jinja2-style template file with the job's variables and write the result to a file on a Windows machine, only when its content differs. |
| `WinTimezone@1` | windows-x64 | Set the time zone of the agent's Windows machine, changing it only when it differs. |
| `WinUpdates@1` | windows-x64 | Search for, download or install Windows updates on the agent's machine through the Windows Update Agent; sets rebootRequired when a restart is due, and can have the agent restart the machine after the job. |
| `WinUri@1` | windows-x64 | Send an HTTP or HTTPS request from the Windows agent's machine, check its status, and set the answer as outputs or save it to a file. |
| `WinUser@1` | windows-x64 | Create, change or remove a local user account on the agent's machine and its local groups, changing only what differs. |
| `WinUserProfile@1` | windows-x64 | Create the profile folder of a local or domain user on the agent's machine, or remove one, changing only what differs. |
| `WinUserRight@1` | windows-x64 | Grant or revoke a user right or privilege, such as Log on as a service, for users and groups in the agent machine's local security policy, changing only what differs. |
| `WinWaitFor@1` | windows-x64 | Wait until a TCP port opens or closes, or a file appears, disappears or holds a pattern, and fail when the timeout passes. |
| `WinWhoami@1` | windows-x64 | Read the account the agent runs as, with its SID, groups, privileges, account rights, logon session and integrity level, into a JSON result and output variables, changing nothing. |

## IIS

These need a Windows Server agent with the Web Server (IIS) role and its IIS Management Scripts and Tools. They read and write IIS's own configuration, so even `checkOnly` and the info tasks need an agent running as administrator.

| Task | Runs on | What it does |
|---|---|---|
| `WinIisAuthentication@1` | windows-x64 | Turns one IIS authentication method on or off for a website or application, and sets the Windows authentication providers and options. |
| `WinIisPageOrder@1` | windows-x64 | Sets the ordered list of default documents IIS tries for a website or application. |
| `WinIisVirtualDirectory@1` | windows-x64 | Create, change or remove a virtual directory in an IIS site or web application of the agent's machine, changing only the settings that differ. |
| `WinIisVirtualDirectoryInfo@1` | windows-x64 | List the virtual directories of the IIS sites on the agent's machine with their folder and account, changing nothing. |
| `WinIisWebAppPool@1` | windows-x64 | Create, change, start, stop, recycle or remove an IIS application pool on the agent's machine, changing only the settings that differ. |
| `WinIisWebAppPoolInfo@1` | windows-x64 | List the IIS application pools of the agent's machine with their state and every setting, changing nothing. |
| `WinIisWebApplication@1` | windows-x64 | Create, change or remove a web application in an IIS site of the agent's machine, changing only the settings that differ. |
| `WinIisWebApplicationInfo@1` | windows-x64 | List the web applications of the IIS sites on the agent's machine with their folder, application pool and account, changing nothing. |
| `WinIisWebsite@1` | windows-x64 | Create, change, start, stop, restart or remove an IIS website and its bindings on the agent's machine, changing only what differs. |
| `WinIisWebsiteInfo@1` | windows-x64 | List the IIS websites of the agent's machine with their id, state, path, app pool and bindings, changing nothing. |

## Which one to use

- **LinuxPackage or LinuxApt / LinuxDnf / LinuxDnf5:** LinuxPackage picks the package manager itself and covers install, remove and upgrade. Use a manager's own task for what only it has, such as apt's cache and dpkg options or dnf's repository, security and bugfix filters.
- **LinuxService or LinuxSystemd / LinuxSysvinit:** LinuxService covers the usual start, stop and enable. LinuxSystemd adds masking, user scopes, daemon reload and re-exec, and the unit's state as outputs; LinuxSysvinit is for hosts without systemd.
- **LinuxPackageRepo or LinuxAptRepository / LinuxDeb822Repository / LinuxYumRepository:** LinuxPackageRepo is the short form for one repository and its key. The others take every option of their file format.
- **LinuxCommand, LinuxShell, LinuxScript or the built-in BashScript:** the built-in task runs a script as a pipeline step. The Linux* tasks add `creates`/`removes` gates and the `changed` and `rc` outputs; LinuxCommand runs a program with no shell at all.
- **LinuxGit or the built-in `checkout`:** `checkout` fetches the pipeline's own repository into the working folder. LinuxGit keeps another repository at a path on the machine, at a branch, tag or commit.
- **LinuxCopy / WinCopy or the built-in FileCopy:** the Linux and Win tasks set the owner, mode or ACL, write only files that differ and set `changed`; FileCopy copies build output between folders.
- **WinFeature or WinOptionalFeature:** WinFeature is for Windows Server roles by their Server Manager names (Web-Server). WinOptionalFeature is for feature names on any edition (TelnetClient, Microsoft-Windows-Subsystem-Linux).
- **WinDsc or WinDsc3:** WinDsc runs one resource of PowerShell DSC 1.1 or 2; WinDsc3 runs a configuration document with the `dsc` command of DSC 3.
- **WinIis\* or the built-in IISSiteManage / IISSiteDeploy:** the built-in tasks install IIS, run appcmd and deploy or restore a site's files. The WinIis* tasks keep one site, pool, application or setting as given, with `changed` and `checkOnly`.

## Steps that need no task

Some steps of a configuration script are part of the pipeline itself:

| The step | In a pipeline |
|---|---|
| Include or import other steps, a role or a whole script | Templates with parameters ([docs/templates.md](../docs/templates.md)) |
| Check the arguments a set of steps takes | Typed template parameters |
| Add a host, or group hosts | Environment resources and their tags ([docs/environments-and-approvals.md](../docs/environments-and-approvals.md)) |
| Stop early, skip, or run only after other steps | `condition:`, `dependsOn` and stage settings ([docs/expressions.md](../docs/expressions.md)) |
| Record numbers or a summary for the run | The `task.uploadsummary` logging command ([docs/logging-commands.md](../docs/logging-commands.md)) |
| Run a step in the background and check on it later | Steps run one after another; set `timeoutInMinutes` on a long one |
| Wait for a machine to come back | The agent's own heartbeat, and `offlineTargets` for a deployment ([docs/deployment-strategies.md](../docs/deployment-strategies.md)) |
| Run a raw command without the usual tools | LinuxShell: the agent needs no interpreter on the machine |
| Ask a person to confirm | A ManualApproval or ManualPause step in a server job, or an approval on the environment |
| Restart the machine | `LinuxReboot` or `WinReboot` (or `WinUpdates` with `reboot: true`): the agent restarts the machine after the job ends, so put the checks that need the restarted machine in a later job on the same agent ([docs/agents.md](../docs/agents.md#restarting-the-machine)). Other tasks that need a restart set the `rebootRequired` (or `restartNeeded`) output and never restart. |

## Layout

```
plugins/
  internal/task/        inputs, logging commands, the changed/checkOnly rule
  internal/textfile/    read and write a file keeping its line endings, owner, mode and ACL
  internal/...          other shared code: cmdrun, httpget, checksum, jinja, yamlite, winps, infoout, textdiff
  common/<Name>/        a Play* task, built for Linux and Windows
  linux/<Name>/         a Linux task: task.yaml, main.go, its logic and tests
  linux/internal/       code shared by Linux tasks (fileattrs, urltask, negtest)
  windows/<Name>/       a Windows task: the same, with the Windows calls in *_windows.go
  windows/internal/     code shared by Windows tasks (check, web, dism, cmdline and others)
  parity/               the options each task covers, checked by go test ./parity/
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
- **Optional inputs mean "leave it".** An optional input left out keeps that part of the machine as it is. A few tasks set one whole setting from all their inputs together, and say so in their help: WinDnsClient, WinHttpProxy and WinInetProxy. There an empty input clears that part.

## Rules for a new task

- **Own code only.** These tasks are written from scratch under Apache-2.0. Never copy code or documentation text from tools under another licence, such as GPL-3.0. Similar input names are fine.
- **Names.** `Linux<Thing>` or `Win<Thing>`; `Play<Thing>` for a helper in `common/` that runs on both systems. Never the name of a built-in task (docs/tasks/README.md).
- **Handler.** `process` with `target: bin/task` and `platforms: [linux-x64]`, or `target: bin/task.exe` and `platforms: [windows-x64]`. A `common/` task has `target: bin/task` and `platforms: [linux-x64, windows-x64]`; the agent adds `.exe` on Windows. The import checks that the target is a file of the zip, so a Windows target names the `.exe`.
- **Code.** Standard library first; `golang.org/x/sys` is the only other module. Keep the logic testable with the system calls faked, so `go test ./...` passes on any OS.
- A new `id` (a UUID v4) per task, kept the same across its versions.

Changing the machine needs rights the agent may not have. On Windows the agent must run with administrator rights; a `checkOnly` run usually needs only read rights, but tasks whose state only an administrator can read (DISM features and capabilities, user rights, the audit policy, IIS) need administrator rights for `checkOnly` too, and say so in their help. On Linux the packaged agent runs as the `minzo` user, so `systemctl start`, package installs, user and firewall changes and edits of files under `/etc` fail unless the agent runs as root (or, for services, a polkit rule allows that user to manage the units); reading state and `checkOnly` work either way.
