// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// The WinRM tasks of batch Gated (docs/tasks/RemotePowerShell.md, RemoteWindowsFileCopy.md,
// IISRemoteDeploy.md and SqlRemoteDacpacDeploy.md). Each writes one Windows PowerShell script that
// opens a remoting session (or, for the file copy, an SMB connection) to every machine, runs the
// work there as a job per machine, prints each job's output prefixed with its machine, and fails
// when a machine fails. Passwords reach the script only through environment variables; the script
// file and the command line never hold them. winremote_iis.go builds the IIS and SQL work.
func init() {
	taskRunners["RemotePowerShell@1"] = runRemotePowerShell
	taskRunners["RemoteWindowsFileCopy@1"] = runRemoteWindowsFileCopy
	taskRunners["IISRemoteDeploy@1"] = runIISRemoteDeploy
	taskRunners["SqlRemoteDacpacDeploy@1"] = runSqlRemoteDacpacDeploy
}

// winRemoteOS is the agent's OS; a variable so tests run the Windows path with a fake powershell.
var winRemoteOS = runtime.GOOS

// winMachine is one entry of a machine list: its name as written, host and port (0 for the
// default).
type winMachine struct {
	name, host string
	port       int
}

// winMachines reads a machine list: host or host:port entries split at commas and line breaks.
func winMachines(input, list string) ([]winMachine, error) {
	var ms []winMachine
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		m := winMachine{name: strings.TrimSpace(f)}
		if m.name == "" {
			continue
		}
		m.host = m.name
		if h, p, err := net.SplitHostPort(m.name); err == nil {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1 || n > 65535 || h == "" {
				return nil, fmt.Errorf("the machine %q in %s is not host or host:port", m.name, input)
			}
			m.host, m.port = h, n
		}
		ms = append(ms, m)
	}
	if len(ms) == 0 {
		return nil, fmt.Errorf("the input %s lists no machine", input)
	}
	return ms, nil
}

// winFilter keeps the machines that MachineFilter names, by name or host; all when it is empty.
// shortcut: machine lists carry no tags, so the compiler rejects ResourceFilteringMethod: tags, add tags when machines become resources of an environment (TD-206)
func winFilter(s *stepRun, ms []winMachine) ([]winMachine, error) {
	var want []string
	for _, f := range strings.Split(s.inputs["MachineFilter"], ",") {
		if f = strings.TrimSpace(f); f != "" {
			want = append(want, f)
		}
	}
	if len(want) == 0 {
		return ms, nil
	}
	var keep []winMachine
	for _, m := range ms {
		if slices.ContainsFunc(want, func(w string) bool { return strings.EqualFold(w, m.name) || strings.EqualFold(w, m.host) }) {
			keep = append(keep, m)
		}
	}
	if len(keep) == 0 {
		return nil, fmt.Errorf("MachineFilter %q names none of the machines in EnvironmentName", s.inputs["MachineFilter"])
	}
	return keep, nil
}

// winScript is the PowerShell script of one WinRM task and the environment it runs with.
type winScript struct {
	s   *stepRun
	b   strings.Builder
	env []string
	n   int // the secrets handed to the remote script block
}

func newWinScript(s *stepRun, task string) (*winScript, error) {
	if winRemoteOS != "windows" {
		return nil, fmt.Errorf("task '%s' runs only on Windows agents: it needs Windows PowerShell remoting", task)
	}
	w := &winScript{s: s, env: slices.Clip(s.env)}
	w.b.WriteString(psRemotePrelude)
	return w, nil
}

// password puts the admin password in $env:REMOTE_TASK_PASSWORD and masks it.
func (w *winScript) password(p string) {
	if p != "" {
		w.s.m.Add(p)
	}
	w.env = append(w.env, "REMOTE_TASK_PASSWORD="+p)
}

// credential sets $cred: user with the admin password, or $null for the agent's own account.
func (w *winScript) credential(user, pass string) {
	w.password(pass)
	fmt.Fprintf(&w.b, "$cred = New-TaskCredential %s\n", psQuote(user))
}

// secret hands v to the remote script block as $s<n>, through $env:REMOTE_TASK_SECRET_<n>, and
// masks it. The result is the placeholder psArg turns into $s<n>.
// shortcut: on the target, appcmd and SqlPackage get these passwords on their command line, which the target's admins can see, pass them through files or the tools' own prompts when that matters (TD-208)
func (w *winScript) secret(v string) string {
	if v != "" {
		w.s.m.Add(v)
	}
	w.n++
	w.env = append(w.env, fmt.Sprintf("REMOTE_TASK_SECRET_%d=%s", w.n, v))
	return fmt.Sprintf("@@secret%d@@", w.n)
}

var secretRef = regexp.MustCompile(`@@secret(\d+)@@`)

// psArg is arg as a PowerShell expression: a quoted string, in which each secret placeholder is
// the variable that holds the secret.
func psArg(arg string) string {
	q := psQuote(arg)
	if r := secretRef.ReplaceAllString(q, "' + $$s$1 + '"); r != q {
		return "(" + r + ")"
	}
	return q
}

// psArray is args as a PowerShell array of psArg expressions.
func psArray(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = psArg(a)
	}
	return "@(" + strings.Join(q, ", ") + ")"
}

// machines sets $machines, the targets of a WinRM task.
func (w *winScript) machines(ms []winMachine) {
	w.b.WriteString("$machines = @(\n")
	for _, m := range ms {
		fmt.Fprintf(&w.b, "  @{ Name = %s; Host = %s; Port = %d }\n", psQuote(m.name), psQuote(m.host), m.port)
	}
	w.b.WriteString(")\n")
}

// sessions sets how the sessions open: over HTTPS or HTTP, with the authentication mechanism
// ("" for the default) and the New-PSSessionOption arguments, which are PowerShell text.
func (w *winScript) sessions(ssl bool, auth, options string) {
	if ssl && strings.Contains(strings.ToLower(options), "-skip") {
		w.s.warn("the session options skip checks of the machines' HTTPS certificates, so the connections do not prove who the machines are")
	}
	fmt.Fprintf(&w.b, "$useSSL = $%t\n$auth = %s\n$opt = New-PSSessionOption %s\n", ssl, psQuote(auth), options)
}

// block sets $sb, the script block each session runs, with a parameter per secret.
func (w *winScript) block(body string) {
	params, args := make([]string, w.n), make([]string, w.n)
	for i := range w.n {
		params[i] = fmt.Sprintf("$s%d", i+1)
		args[i] = fmt.Sprintf("$env:REMOTE_TASK_SECRET_%d", i+1)
	}
	fmt.Fprintf(&w.b, "$sb = [scriptblock]::Create(%s)\n$sbArgs = @(%s)\n",
		psQuote("param("+strings.Join(params, ", ")+")\n"+body), strings.Join(args, ", "))
}

// run writes the script with driver, the part that runs the targets, at its end and runs it with
// Windows PowerShell.
func (w *winScript) run(parallel bool, driver string) (string, error) {
	fmt.Fprintf(&w.b, "$parallel = $%t\n%s", parallel, driver)
	// The BOM makes Windows PowerShell read the file as UTF-8, not in the ANSI code page.
	file, err := writeScript(w.s, ".ps1", "\ufeff"+w.b.String())
	if err != nil {
		return "", err
	}
	return runCLI(w.s, []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted", "-File", file},
		w.s.workDir, w.env)
}

// psRemotePrelude holds the helpers every WinRM task script uses. A target is a hashtable with
// its Name and its Job. Wait-Targets reads the job's streams itself, because Receive-Job writes
// warnings and host output straight to the console, and prints with [Console] so that its result
// is only the names of the failed targets.
const psRemotePrelude = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

` + psNewTaskCredential + `
function Write-Stream($t, [string]$stream, [string]$tag) {
  $all = $t.Job.ChildJobs[0].$stream
  $n = $all.Count
  for ($i = [int]$t[$stream]; $i -lt $n; $i++) {
    if ($stream -eq 'Error') { [Console]::Error.WriteLine("[$($t.Name)] $($all[$i])"); continue }
    foreach ($l in @($all[$i] | Out-String -Stream)) { [Console]::Out.WriteLine("[$($t.Name)] $tag$l") }
  }
  $t[$stream] = $n
}

function Wait-Targets($targets) {
  do {
    $busy = $false
    foreach ($t in $targets) {
      if ($t.Done) { continue }
      $state = $t.Job.State
      Write-Stream $t 'Output' ''
      Write-Stream $t 'Information' ''
      Write-Stream $t 'Warning' 'WARNING: '
      Write-Stream $t 'Error' ''
      if ($state -in 'NotStarted', 'Running') { $busy = $true; continue }
      $t.Done = $true
      if ($state -ne 'Completed') {
        $r = $t.Job.ChildJobs[0].JobStateInfo.Reason
        if ($r) { $r = $r.Message } else { $r = $state }
        [Console]::Error.WriteLine("[$($t.Name)] failed: $r")
      }
    }
    if ($busy) { Start-Sleep -Milliseconds 500 }
  } while ($busy)
  $targets | Where-Object { $_.Job.State -ne 'Completed' } | ForEach-Object { $_.Name }
}

function Invoke-Targets($items, [scriptblock]$start, [bool]$parallel) {
  if ($parallel) { return Wait-Targets @($items | ForEach-Object { @{ Name = $_.Name; Job = (& $start $_) } }) }
  foreach ($i in $items) {
    $failed = Wait-Targets @(@{ Name = $i.Name; Job = (& $start $i) })
    if ($failed) { return $failed }
  }
}
`

// psNewTaskCredential defines New-TaskCredential: user with the password in
// $env:REMOTE_TASK_PASSWORD, or $null without a user.
const psNewTaskCredential = `function New-TaskCredential([string]$user) {
  if (-not $user) { return $null }
  if ($env:REMOTE_TASK_PASSWORD) { $sec = ConvertTo-SecureString $env:REMOTE_TASK_PASSWORD -AsPlainText -Force }
  else { $sec = New-Object System.Security.SecureString }
  New-Object System.Management.Automation.PSCredential($user, $sec)
}
`

// psRemoveTree defines Remove-Tree, which deletes a file or folder: a junction or symbolic link
// itself, never what it points to, and a real folder after its content, the same way.
const psRemoveTree = `function Remove-Tree($item) {
  if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { $item.Delete(); return }
  if ($item.PSIsContainer) { Get-ChildItem -LiteralPath $item.FullName -Force | ForEach-Object { Remove-Tree $_ } }
  Remove-Item -LiteralPath $item.FullName -Force
}
`

// psWinRMDriver opens a session to every machine first, so an unreachable one fails the task
// before anything runs, then runs $sb in each and closes them.
const psWinRMDriver = `$sessions = @()
$failed = $null
try {
  foreach ($m in $machines) {
    $p = @{ ComputerName = $m.Host; SessionOption = $opt }
    if ($m.Port) { $p.Port = $m.Port }
    if ($useSSL) { $p.UseSSL = $true }
    if ($cred) { $p.Credential = $cred }
    if ($auth) { $p.Authentication = $auth }
    [Console]::Out.WriteLine("Opening a session to $($m.Name)")
    $sessions += @{ Name = $m.Name; Session = (New-PSSession @p) }
  }
  $failed = Invoke-Targets $sessions {
    param($t)
    $ic = @{ Session = $t.Session; ScriptBlock = $sb; AsJob = $true }
    if ($sbArgs.Count) { $ic.ArgumentList = $sbArgs }
    Invoke-Command @ic
  } $parallel
} finally {
  foreach ($t in $sessions) { Remove-PSSession -Session $t.Session -ErrorAction SilentlyContinue }
}
if ($failed) { [Console]::Error.WriteLine('the task failed on: ' + (@($failed) -join ', ')); exit 1 }
`

// winTestCertificate is the New-PSSessionOption arguments that skip the checks of the target's
// HTTPS certificate when skip is set. The callers default skip to false, so an HTTPS WinRM session
// validates the target certificate unless the pipeline opts out (F29).
func winTestCertificate(skip bool) string {
	if skip {
		return "-SkipCACheck -SkipCNCheck -SkipRevocationCheck"
	}
	return ""
}

func runRemotePowerShell(_ context.Context, s *stepRun) (string, error) {
	w, err := newWinScript(s, "RemotePowerShell")
	if err != nil {
		return "", err
	}
	in := s.inputs
	ms, err := winMachines("Machines", in["Machines"])
	if err != nil {
		return "", err
	}
	body, err := remotePowerShellBody(s)
	if err != nil {
		return "", err
	}
	auth := pick(cmp.Or(in["AuthenticationMechanism"], "Default"), "Default", "Credssp")
	if auth != "Default" && auth != "Credssp" {
		return "", fmt.Errorf("the input AuthenticationMechanism is %q: use Default or Credssp", in["AuthenticationMechanism"])
	}
	w.credential(in["UserName"], in["UserPassword"])
	// The default validates the target certificate over HTTPS WinRM; an operator who must talk to a
	// self-signed target adds -SkipCACheck themselves (F7, F16).
	w.sessions(strings.EqualFold(cmp.Or(in["CommunicationProtocol"], "Https"), "Https"), strings.TrimPrefix(auth, "Default"),
		cmp.Or(in["NewPsSessionOptionArguments"], "-IdleTimeout 7200000 -OperationTimeout 0 -OutputBufferingMode Block"))
	w.machines(ms)
	w.block(body)
	return w.run(boolInput(s, "RunPowershellInParallel", true), psWinRMDriver)
}

// remotePowerShellBody is the script each target runs: $ErrorActionPreference, the working
// folder, then the session variables, initialization script and script file, or the inline
// script, and the $LASTEXITCODE check.
func remotePowerShellBody(s *stepRun) (string, error) {
	in := s.inputs
	eap, ok := psPreferenceValues[strings.ToLower(cmp.Or(in["ErrorActionPreference"], "stop"))]
	if !ok {
		return "", fmt.Errorf("the input ErrorActionPreference is %q: use stop, continue or silentlyContinue", in["ErrorActionPreference"])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "$ErrorActionPreference = '%s'\n", eap)
	if wd := in["WorkingDirectory"]; wd != "" {
		fmt.Fprintf(&b, "Set-Location -LiteralPath %s\n", psQuote(wd))
	}
	if strings.EqualFold(cmp.Or(in["ScriptType"], "Inline"), "FilePath") {
		if in["ScriptPath"] == "" {
			return "", fmt.Errorf("the input ScriptPath is required when ScriptType = FilePath")
		}
		if v := in["SessionVariables"]; v != "" {
			b.WriteString(v + "\n")
		}
		if p := in["InitializationScript"]; p != "" {
			b.WriteString(". " + psQuote(p) + "\n")
		}
		b.WriteString(strings.TrimSpace("& "+psQuote(in["ScriptPath"])+" "+in["ScriptArguments"]) + "\n")
	} else {
		b.WriteString(in["InlineScript"] + "\n")
	}
	if !boolInput(s, "ignoreLASTEXITCODE", false) {
		b.WriteString(`if ((Test-Path -LiteralPath variable:\LASTEXITCODE) -and $LASTEXITCODE -ne 0) { throw "the script exited with code $LASTEXITCODE" }` + "\n")
	}
	return b.String(), nil
}

func runRemoteWindowsFileCopy(_ context.Context, s *stepRun) (string, error) {
	w, err := newWinScript(s, "RemoteWindowsFileCopy")
	if err != nil {
		return "", err
	}
	in := s.inputs
	src, err := inputPath(s, "SourcePath")
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("the SourcePath cannot be read: %w", err)
	}
	dir, file := src, ""
	if !fi.IsDir() {
		dir, file = filepath.Dir(src), filepath.Base(src)
	}
	extra, err := splitArgs(in["AdditionalArguments"])
	if err != nil {
		return "", err
	}
	ms, err := winMachines("MachineNames", in["MachineNames"])
	if err != nil {
		return "", err
	}
	w.b.WriteString("$machines = @(\n")
	for _, m := range ms {
		root, dest, err := shareTarget(m.host, in["TargetPath"])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&w.b, "  @{ Name = %s; Root = %s; Dest = %s }\n", psQuote(m.name), psQuote(root), psQuote(dest))
	}
	w.b.WriteString(")\n")
	w.password(in["AdminPassword"])
	fmt.Fprintf(&w.b, "$user = %s\n$src = %s\n$file = %s\n$clean = $%t\n$extra = %s\n", psQuote(in["AdminUserName"]), psQuote(dir),
		psQuote(file), boolInput(s, "CleanTargetBeforeCopy", false), psArray(extra))
	return w.run(boolInput(s, "CopyFilesInParallel", true), psCopyDriver)
}

var drivePath = regexp.MustCompile(`^([A-Za-z]):(\\.*)?$`)

// shareTarget is the share to connect to and the folder to copy into on host for TargetPath: a
// drive path D:\x is the admin share \\host\D$ and \\host\D$\x; a share path is used as written.
// shortcut: TargetPath is a drive or share path only, so $env:windir\x and other paths the reference expands on the target fail, expand them through a session when pipelines need them (TD-207)
func shareTarget(host, target string) (root, dest string, err error) {
	t := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(target), "/", `\`), `\`)
	if m := drivePath.FindStringSubmatch(t); m != nil {
		root = `\\` + host + `\` + strings.ToUpper(m[1]) + "$"
		return root, root + m[2], nil
	}
	if rest, ok := strings.CutPrefix(t, `\\`); ok {
		if p := strings.SplitN(rest, `\`, 3); len(p) >= 2 && p[0] != "" && p[1] != "" {
			return `\\` + p[0] + `\` + p[1], t, nil
		}
	}
	return "", "", fmt.Errorf(`the TargetPath %q is neither a drive path such as D:\sites nor a share path such as \\host\share\folder`, target)
}

// psCopyDriver copies to each machine in a job of its own: it connects to the share with the
// credential built from $env:REMOTE_TASK_PASSWORD, which the job process inherits, empties the
// folder with $clean, runs robocopy and disconnects. robocopy fails at exit code 8 and above.
const psCopyDriver = `$copy = {
  param($m, $user, $src, $file, $clean, $extra)
  $ErrorActionPreference = 'Stop'
` + psNewTaskCredential + psRemoveTree + `  $d = @{ Name = 'ci' + [guid]::NewGuid().ToString('N').Substring(0, 8); PSProvider = 'FileSystem'; Root = $m.Root }
  $cred = New-TaskCredential $user
  if ($cred) { $d.Credential = $cred }
  $drive = New-PSDrive @d
  try {
    if ($clean -and (Test-Path -LiteralPath $m.Dest)) { Get-ChildItem -LiteralPath $m.Dest -Force | ForEach-Object { Remove-Tree $_ } }
    $a = @($src, $m.Dest)
    if ($file) { $a += $file } else { $a += '/E' }
    & robocopy.exe @a /NP /R:3 /W:5 @extra
    if ($LASTEXITCODE -ge 8) { throw "robocopy exited with code $LASTEXITCODE" }
  } finally {
    Remove-PSDrive -Name $drive.Name -Force -ErrorAction SilentlyContinue
  }
}
$failed = Invoke-Targets $machines { param($m) Start-Job -ScriptBlock $copy -ArgumentList $m, $user, $src, $file, $clean, $extra } $parallel
if ($failed) { [Console]::Error.WriteLine('the task failed on: ' + (@($failed) -join ', ')); exit 1 }
`
