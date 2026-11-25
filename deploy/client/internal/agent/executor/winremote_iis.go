// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// IISRemoteDeploy@1 and SqlRemoteDacpacDeploy@1 of batch Gated: the work each target runs in its
// session. winremote.go opens the sessions and runs it.

// psRemoteTools runs native tools inside a session. A tool's stderr is printed as output, not as
// an error, because remoting turns native stderr into error records that Stop would make fatal.
const psRemoteTools = `$ErrorActionPreference = 'Stop'
$appcmd = Join-Path $env:windir 'system32\inetsrv\appcmd.exe'
function Invoke-Tool([string]$exe, [string[]]$a, [switch]$mayFail) {
  $ErrorActionPreference = 'Continue'
  & $exe @a 2>&1 | ForEach-Object { "$_" }
  if ($LASTEXITCODE -ne 0 -and -not $mayFail) { throw "$(Split-Path -Leaf $exe) exited with code $LASTEXITCODE" }
}
function Test-Iis([string]$kind, [string]$id) {
  $ErrorActionPreference = 'Continue'
  $null = & $appcmd list $kind $id 2>&1
  $LASTEXITCODE -eq 0
}
`

// psIISCmd is c as an Invoke-Tool line.
func psIISCmd(c iisCmd) string {
	exe := psQuote(c.argv[0])
	if c.argv[0] == "appcmd" {
		exe = "$appcmd"
	}
	line := "Invoke-Tool " + exe + " " + psArray(c.argv[1:])
	if c.mayFail {
		line += " -mayFail"
	}
	return line + "\n"
}

// iisBranches writes IISSiteManage's builder's commands for the kind object id twice, picked on
// the target by whether IIS has it: those for update, then the PowerShell afterUpdate, when it
// exists, and those that add it from create when not.
func iisBranches(b *strings.Builder, kind, id string, update, create iisIn, afterUpdate string) error {
	u, _, err := iisManageCmds(update, func(string, string) bool { return true })
	if err != nil {
		return err
	}
	c, _, err := iisManageCmds(create, func(string, string) bool { return false })
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "if (Test-Iis %s %s) {\n", psQuote(kind), psQuote(id))
	for _, x := range u {
		b.WriteString(psIISCmd(x))
	}
	b.WriteString(afterUpdate + "} else {\n")
	for _, x := range c {
		b.WriteString(psIISCmd(x))
	}
	b.WriteString("}\n")
	return nil
}

// iisRemoteBinding is the binding the binding inputs describe.
func iisRemoteBinding(in iisIn) iisBinding {
	bd := iisBinding{Protocol: in.pick("Protocol", "http", "https", "http"), IPAddress: in.get("IPAddress", "All Unassigned"), Port: in.get("Port", "80")}
	switch {
	case bd.Protocol == "http":
		bd.Hostname = in.get("HostNameWithHttp", "")
	case in.is("ServerNameIndication", false):
		bd.Hostname, bd.SNIFlag = in.get("HostNameWithSNI", ""), true
	default:
		bd.Hostname = in.get("HostNameWithOutSNI", "")
	}
	if bd.Protocol == "https" {
		bd.SSLThumbprint = in.get("SSLCertThumbPrint", "")
	}
	return bd
}

func runIISRemoteDeploy(_ context.Context, s *stepRun) (string, error) {
	w, err := newWinScript(s, "IISRemoteDeploy")
	if err != nil {
		return "", err
	}
	in := iisIn(s.inputs)
	ms, err := winMachines("EnvironmentName", in["EnvironmentName"])
	if err != nil {
		return "", err
	}
	if ms, err = winFilter(s, ms); err != nil {
		return "", err
	}
	body, err := iisRemoteBody(w, in)
	if err != nil {
		return "", err
	}
	ssl := strings.EqualFold(in["WinRMProtocol"], "Https")
	w.credential(in["AdminUserName"], in["AdminPassword"])
	w.sessions(ssl, "", winTestCertificate(ssl && in.is("TestCertificate", false)))
	w.machines(ms)
	w.block(body)
	return w.run(in.is("DeployInParallel", true), psWinRMDriver)
}

// iisRemoteBody is the work on each target: the app pool, the site and its binding, the package
// with Web Deploy, then the AppCmdCommands lines. The site and app pool commands come from
// IISSiteManage's builder.
func iisRemoteBody(w *winScript, in iisIn) (string, error) {
	var b strings.Builder
	b.WriteString(psRemoteTools)
	pool := ""
	if in.is("CreateAppPool", false) {
		pool = in.get("AppPoolName", "")
		p := iisIn{"IISDeploymentType": "IISApplicationPool", "ActionIISApplicationPool": "CreateOrUpdateAppPool", "AppPoolName": pool}
		for _, k := range []string{"DotNetVersion", "PipeLineMode", "AppPoolIdentity", "AppPoolUsername"} {
			p[k] = in[k]
		}
		if pw := in["AppPoolPassword"]; pw != "" {
			p["AppPoolPassword"] = w.secret(pw)
		}
		if err := iisBranches(&b, "apppool", pool, p, p, ""); err != nil {
			return "", err
		}
	}
	site := ""
	if in.is("CreateWebSite", false) {
		site = in.get("WebSiteName", "")
		m := iisIn{"IISDeploymentType": "IISWebsite", "ActionIISWebsite": "CreateOrUpdateWebsite", "WebsiteName": site,
			"WebsitePhysicalPath": in["WebSitePhysicalPath"], "WebsitePhysicalPathAuth": in["WebSitePhysicalPathAuth"],
			"WebsiteAuthUserName": in["WebSiteAuthUserName"]}
		if pw := in["WebSiteAuthUserPassword"]; pw != "" {
			m["WebsiteAuthUserPassword"] = w.secret(pw)
		}
		// The update adds the binding itself, so the site's other bindings stay.
		update, afterUpdate := maps.Clone(m), ""
		if in.is("AddBinding", true) {
			j, err := json.Marshal(map[string][]iisBinding{"bindings": {iisRemoteBinding(in)}})
			if err != nil {
				return "", err
			}
			list, extra, err := bindingCmds(site, string(j))
			if err != nil {
				return "", err
			}
			m["AddBinding"], m["Bindings"] = "true", string(j)
			if !in.is("AssignDuplicateBinding", false) {
				fmt.Fprintf(&b, "$sites = ([xml]((Invoke-Tool $appcmd @('list', 'site', '/xml')) -join [char]10)).appcmd.SITE\n"+
					"$dup = @($sites | Where-Object { $_.'SITE.NAME' -ne %[1]s -and (($_.bindings -split ',') -contains %[2]s) })\n"+
					"if ($dup) { throw ('the binding ' + %[2]s + ' is used by the site ' + $dup[0].'SITE.NAME' + ': set AssignDuplicateBinding to add it anyway') }\n",
					psQuote(site), psQuote(list))
			}
			proto, info, _ := strings.Cut(list, "/")
			var u strings.Builder
			fmt.Fprintf(&u, "if (@((Invoke-Tool $appcmd @('list', 'site', %[1]s, '/text:bindings')) -split ',') -notcontains %[2]s) {\n%[3]s}\n",
				psQuote(site), psQuote(list), psIISCmd(iisCmd{argv: []string{"appcmd", "set", "site", site,
					"/+bindings.[protocol='" + proto + "',bindingInformation='" + info + "']"}}))
			for _, c := range extra {
				u.WriteString(psIISCmd(c))
			}
			afterUpdate = u.String()
		}
		if err := iisBranches(&b, "site", site, update, m, afterUpdate); err != nil {
			return "", err
		}
		if pool != "" {
			b.WriteString(psIISCmd(iisCmd{argv: []string{"appcmd", "set", "app", site + "/", "/applicationPool:" + pool}}))
		}
	}
	b.WriteString(psMsDeploy + "Invoke-CommandLine $msdeploy " + psQuote(msDeployLine(in, site)) + "\n")
	for _, l := range lines(in["AppCmdCommands"]) {
		args, err := splitArgs(l)
		if err != nil {
			return "", fmt.Errorf("an AppCmdCommands line cannot be read: %w", err)
		}
		b.WriteString(psIISCmd(iisCmd{argv: append([]string{"appcmd"}, args...)}))
	}
	return b.String(), nil
}

// msDeployLine is the msdeploy command line that syncs the package into IIS, with the parameters
// file, then the site the step creates as the IIS Web Application Name, then OverRideParams.
func msDeployLine(in iisIn, site string) string {
	l := `-verb:sync -source:package="` + in["WebDeployPackage"] + `" -dest:auto`
	if f := in["WebDeployParamFile"]; f != "" {
		l += ` -setParamFile:"` + f + `"`
	}
	if site != "" {
		l += ` -setParam:name="IIS Web Application Name",value="` + site + `"`
	}
	for _, p := range lines(in["OverRideParams"]) {
		if k, v, ok := strings.Cut(p, "="); ok { // "name"="value" or name=value
			k, v = strings.Trim(strings.TrimSpace(k), `"`), strings.Trim(strings.TrimSpace(v), `"`)
			l += ` -setParam:name="` + k + `",value="` + v + `"`
		}
	}
	return l
}

// psMsDeploy finds msdeploy.exe on the target and defines Invoke-CommandLine, which runs a tool
// with a command line as written: msdeploy reads its own quotes, which PowerShell's argument
// passing would change.
const psMsDeploy = `$msdeploy = (Get-ItemProperty -Path 'HKLM:\SOFTWARE\Microsoft\IIS Extensions\MSDeploy\3' -ErrorAction SilentlyContinue).InstallPath
if ($msdeploy) { $msdeploy = Join-Path $msdeploy 'msdeploy.exe' } else { $msdeploy = Join-Path $env:ProgramFiles 'IIS\Microsoft Web Deploy V3\msdeploy.exe' }
if (-not (Test-Path -LiteralPath $msdeploy)) { throw "Web Deploy (msdeploy.exe) is not installed on $env:COMPUTERNAME" }
function Invoke-CommandLine([string]$exe, [string]$line) {
  $psi = New-Object System.Diagnostics.ProcessStartInfo($exe, $line)
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $p = [System.Diagnostics.Process]::Start($psi)
  $err = $p.StandardError.ReadToEndAsync()
  while ($null -ne ($l = $p.StandardOutput.ReadLine())) { $l }
  $p.WaitForExit()
  $err.Result -split '\r?\n' | Where-Object { $_ }
  if ($p.ExitCode -ne 0) { throw "$(Split-Path -Leaf $exe) exited with code $($p.ExitCode)" }
}
`

func runSqlRemoteDacpacDeploy(_ context.Context, s *stepRun) (string, error) {
	w, err := newWinScript(s, "SqlRemoteDacpacDeploy")
	if err != nil {
		return "", err
	}
	in := iisIn(s.inputs)
	ms, err := winMachines("EnvironmentName", in["EnvironmentName"])
	if err != nil {
		return "", err
	}
	if ms, err = winFilter(s, ms); err != nil {
		return "", err
	}
	args, err := sqlRemoteArgs(w, in)
	if err != nil {
		return "", err
	}
	ssl := strings.EqualFold(in["Protocol"], "Https")
	w.credential(in["AdminUserName"], in["AdminPassword"])
	w.sessions(ssl, "", winTestCertificate(ssl && in.is("TestCertificate", false)))
	w.machines(ms)
	w.block(psRemoteTools + psSqlPackage + "Invoke-Tool $sqlpackage " + psArray(args) + "\n")
	return w.run(in.is("DeployInParallel", true), psWinRMDriver)
}

// sqlRemoteArgs are the SqlPackage arguments that publish DacpacFile to the database TargetMethod
// names. An empty SqlUsername is Windows authentication.
func sqlRemoteArgs(w *winScript, in iisIn) ([]string, error) {
	a := []string{"/Action:Publish", "/SourceFile:" + in["DacpacFile"]}
	switch method := in.pick("TargetMethod", "server", "server", "connectionString", "publishProfile"); method {
	case "connectionString":
		if in["ConnectionString"] == "" {
			return nil, fmt.Errorf("the input ConnectionString is required when TargetMethod = connectionString")
		}
		a = append(a, "/TargetConnectionString:"+w.secret(in["ConnectionString"]))
	case "publishProfile":
		if in["PublishProfile"] == "" {
			return nil, fmt.Errorf("the input PublishProfile is required when TargetMethod = publishProfile")
		}
	case "server":
		a = append(a, "/TargetServerName:"+in.get("ServerName", "localhost"), "/TargetDatabaseName:"+in["DatabaseName"])
		if u := in.get("SqlUsername", ""); u != "" {
			a = append(a, "/TargetUser:"+u, "/TargetPassword:"+w.secret(in["SqlPassword"]))
		}
	default:
		return nil, fmt.Errorf("the input TargetMethod is %q: use server, connectionString or publishProfile", method)
	}
	if p := in["PublishProfile"]; p != "" {
		a = append(a, "/Profile:"+p)
	}
	extra, err := splitArgs(in["AdditionalArguments"])
	return append(a, extra...), err
}

// psSqlPackage finds SqlPackage on the target: on its PATH, else the newest in the SQL Server DAC
// folders, as SqlDacpacDeploy@1 does on the agent.
const psSqlPackage = `$sqlpackage = (Get-Command SqlPackage.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
if (-not $sqlpackage) {
  $sqlpackage = Get-ChildItem -Path "$env:ProgramFiles\Microsoft SQL Server\*\DAC\bin\SqlPackage.exe", "${env:ProgramFiles(x86)}\Microsoft SQL Server\*\DAC\bin\SqlPackage.exe" -ErrorAction SilentlyContinue |
    Sort-Object { $_.Directory.Parent.Parent.Name -as [int] } -Descending | Select-Object -First 1 -ExpandProperty FullName
}
if (-not $sqlpackage) { throw "SqlPackage is not on the PATH or in a Microsoft SQL Server DAC folder of $env:COMPUTERNAME" }
`
