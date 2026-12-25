// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// fakeWinPowerShell puts a fake powershell on PATH that records its arguments, the REMOTE_TASK_
// environment and the script file it was given (its last argument), prints the admin password so
// the test sees it masked, and exits 3 when the script holds "fail-me". It also lets the runners
// take their Windows path.
func fakeWinPowerShell(t *testing.T) string {
	t.Helper()
	old := winRemoteOS
	winRemoteOS = "windows"
	t.Cleanup(func() { winRemoteOS = old })
	return recTool(t, "powershell.exe", `env | grep '^REMOTE_TASK_' | sort; for a; do f=$a; done; echo "script:"; cat "$f"`,
		`for a; do f=$a; done; echo "leak $REMOTE_TASK_PASSWORD"; if grep -q fail-me "$f"; then exit 3; fi`)
}

// winCall is one recorded powershell call: its argument line, environment and script.
type winCall struct {
	args   string
	env    []string
	script string
}

func winCalls(t *testing.T, rec string) []winCall {
	t.Helper()
	var calls []winCall
	for _, c := range feedCalls(t, rec) {
		w := winCall{args: c[0]}
		i := 2
		for ; i < len(c) && c[i] != "script:"; i++ {
			w.env = append(w.env, c[i])
		}
		if i < len(c) {
			w.script = strings.Join(c[i+1:], "\n")
		}
		calls = append(calls, w)
	}
	return calls
}

func wantScript(t *testing.T, what, script string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(script, w) {
			t.Errorf("%s: the script has no %q:\n%s", what, w, script)
		}
	}
}

func wantEnv(t *testing.T, what string, c winCall, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(strings.Join(c.env, "\n")+"\n", w+"\n") {
			t.Errorf("%s: no env %q in %q", what, w, c.env)
		}
	}
}

func noSecret(t *testing.T, what, script string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(script, s) {
			t.Errorf("%s: the script file holds the secret %q", what, s)
		}
	}
}

// TestRemotePowerShell: the script opens a session per machine with the credential built from
// $env:REMOTE_TASK_PASSWORD, the transport, authentication and session options of the inputs,
// and runs the inline script or the script file with its session variables, initialization
// script and arguments, all at once or one after another. The password is in no file and masked
// in the log; a failing script and a bad machine list fail the step.
func TestRemotePowerShell(t *testing.T) {
	newFakeTask(t)
	rec := fakeWinPowerShell(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		installStep("RemotePowerShell", map[string]string{"Machines": "app01.example:5986, app02.example\napp03.example",
			"UserName": `EXAMPLE\deploy`, "UserPassword": "ps-Secret1", "InlineScript": "Restart-Service -Name 'Orders'",
			"AuthenticationMechanism": "Credssp"}),
		installStep("RemotePowerShell", map[string]string{"Machines": "app01.example", "ScriptType": "FilePath", "ScriptPath": `C:\s\run.ps1`,
			"ScriptArguments": "-Env prod", "InitializationScript": `C:\s\init.ps1`, "SessionVariables": "$region = 'eu'",
			"WorkingDirectory": `C:\w`, "RunPowershellInParallel": "false", "CommunicationProtocol": "Http", "ignoreLASTEXITCODE": "true",
			"NewPsSessionOptionArguments": "-SkipCACheck", "ErrorActionPreference": "continue"}),
		installStep("RemotePowerShell", map[string]string{"Machines": "app01.example", "InlineScript": "fail-me"}, "condition", "always()"),
		installStep("RemotePowerShell", map[string]string{"Machines": "app01.example:port"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	calls := winCalls(t, rec)
	if len(calls) != 3 {
		t.Fatalf("powershell calls %d, want 3", len(calls))
	}
	if a := calls[0].args; !strings.HasPrefix(a, "-NoLogo -NoProfile -NonInteractive -ExecutionPolicy Unrestricted -File ") || !strings.HasSuffix(a, ".ps1") {
		t.Errorf("powershell %q", a)
	}
	s1 := calls[0].script
	wantScript(t, "inline", s1, "New-PSSession @p", "Invoke-Command @ic", "ConvertTo-SecureString $env:REMOTE_TASK_PASSWORD -AsPlainText -Force",
		`$cred = New-TaskCredential 'EXAMPLE\deploy'`, "$useSSL = $true", "$auth = 'Credssp'",
		"$opt = New-PSSessionOption -IdleTimeout 7200000 -OperationTimeout 0 -OutputBufferingMode Block",
		"@{ Name = 'app01.example:5986'; Host = 'app01.example'; Port = 5986 }", "@{ Name = 'app02.example'; Host = 'app02.example'; Port = 0 }",
		"@{ Name = 'app03.example'; Host = 'app03.example'; Port = 0 }", "$ErrorActionPreference = ''Stop''",
		"Restart-Service -Name ''Orders''", "throw \"the script exited with code $LASTEXITCODE\"", "$parallel = $true")
	noSecret(t, "inline", s1, "ps-Secret1")
	wantEnv(t, "inline", calls[0], "REMOTE_TASK_PASSWORD=ps-Secret1")
	if hasLine(t, f, 1, "ps-Secret1") || !hasLine(t, f, 1, "leak ***") {
		t.Errorf("the password is not masked: %q", f.stepOutput(t, 1))
	}
	if in := runningInputs(t, f, 1); in["UserPassword"] != "***" || in["UserName"] != `EXAMPLE\deploy` {
		t.Errorf("the running record shows the inputs %v", in)
	}
	// The default session options now validate the certificate, so no skip warning is emitted (F7, F16).
	if issueWith(f, 1, "HTTPS certificates") || issueWith(f, 2, "HTTPS certificates") {
		t.Errorf("certificate warning on a validating default: %q / %q", issueTexts(f.record(1).Issues), issueTexts(f.record(2).Issues))
	}

	s2 := calls[1].script
	wantScript(t, "file", s2, "$useSSL = $false", "$auth = ''", "$opt = New-PSSessionOption -SkipCACheck\n", "$parallel = $false",
		"$ErrorActionPreference = ''Continue''", `Set-Location -LiteralPath ''C:\w''`, "$region = ''eu''", `. ''C:\s\init.ps1''`,
		`& ''C:\s\run.ps1'' -Env prod`, "$cred = New-TaskCredential ''")
	if strings.Contains(s2, "the script exited with code") {
		t.Errorf("ignoreLASTEXITCODE: the script checks $LASTEXITCODE:\n%s", s2)
	}
	if !issueWith(f, 3, "exited with code 3") || !issueWith(f, 4, `"app01.example:port" in Machines`) {
		t.Errorf("issues %v %v", f.record(3).Issues, f.record(4).Issues)
	}

	winRemoteOS = "linux"
	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(installStep("RemotePowerShell", map[string]string{"Machines": "app01.example"})))
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "task 'RemotePowerShell' runs only on Windows agents") {
		t.Errorf("issues %v", f.record(1).Issues)
	}
}

// runningInputs are the inputs the running record of step seq shows.
func runningInputs(t *testing.T, f *fakeReports, seq int) map[string]string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.history {
		if r.Seq == seq && r.Status == protocol.StepRunning {
			return r.Inputs
		}
	}
	t.Fatalf("step %d has no running record", seq)
	return nil
}

// TestRemoteWindowsFileCopy: each machine's target folder is reached through its admin share, or
// the share path as written, with New-PSDrive and the credential from the environment; a folder
// is copied with /E, a file by name, with the extra robocopy arguments. A missing source and a
// path that is neither a drive nor a share path fail the step, and other agents refuse the task.
func TestRemoteWindowsFileCopy(t *testing.T) {
	newFakeTask(t)
	rec := fakeWinPowerShell(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("mkdir -p drop/site && echo x > drop/site/a.txt && echo y > drop/one.zip"),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/site", "MachineNames": "web01.example, web02.example",
			"AdminUserName": `EXAMPLE\deploy`, "AdminPassword": "fc-Secret1", "TargetPath": `d:\sites\orders\`, "CleanTargetBeforeCopy": "true",
			"AdditionalArguments": "/XF *.pdb"}),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/one.zip", "MachineNames": "web01.example",
			"AdminUserName": "deploy", "AdminPassword": "fc-Secret1", "TargetPath": `\\files.example\drops\orders`, "CopyFilesInParallel": "false"}),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/none", "MachineNames": "web01.example",
			"AdminUserName": "deploy", "AdminPassword": "fc-Other2", "TargetPath": `D:\x`}, "condition", "always()"),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/site", "MachineNames": "web01.example",
			"AdminUserName": "deploy", "AdminPassword": "fc-Other2", "TargetPath": `$env:windir\x`}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	calls := winCalls(t, rec)
	if len(calls) != 2 {
		t.Fatalf("powershell calls %d, want 2", len(calls))
	}
	src := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")
	s1 := calls[0].script
	wantScript(t, "folder", s1, `@{ Name = 'web01.example'; Root = '\\web01.example\D$'; Dest = '\\web01.example\D$\sites\orders' }`,
		`@{ Name = 'web02.example'; Root = '\\web02.example\D$'; Dest = '\\web02.example\D$\sites\orders' }`,
		`$user = 'EXAMPLE\deploy'`, "$src = '"+src+"/drop/site'", "$file = ''", "$clean = $true", "$extra = @('/XF', '*.pdb')",
		"New-PSDrive @d", psNewTaskCredential, "$cred = New-TaskCredential $user", psRemoveTree,
		"$old = @(Get-ChildItem -LiteralPath $m.Dest -Force)", "$old | ForEach-Object { Remove-Tree $_ }", "& robocopy.exe @a /NP /R:3 /W:5 @extra",
		"if ($LASTEXITCODE -ge 8)", "Remove-PSDrive", "Start-Job -ScriptBlock $copy", "$parallel = $true")
	noSecret(t, "folder", s1, "fc-Secret1")
	wantEnv(t, "folder", calls[0], "REMOTE_TASK_PASSWORD=fc-Secret1")
	if hasLine(t, f, 2, "fc-Secret1") || runningInputs(t, f, 2)["AdminPassword"] != "***" {
		t.Errorf("the password is not masked: %q %v", f.stepOutput(t, 2), runningInputs(t, f, 2))
	}
	if strings.Count(s1, "function New-TaskCredential") != 2 || strings.Contains(s1, "Remove-Item -Recurse") {
		t.Errorf("the copy job does not use the shared helpers:\n%s", s1)
	}
	wantScript(t, "file", calls[1].script, `@{ Name = 'web01.example'; Root = '\\files.example\drops'; Dest = '\\files.example\drops\orders' }`,
		"$src = '"+src+"/drop'", "$file = 'one.zip'", "$clean = $false", "$extra = @()", "$parallel = $false")
	if !issueWith(f, 4, "the SourcePath cannot be read") || !issueWith(f, 5, "is neither a drive path") {
		t.Errorf("issues %v %v", f.record(4).Issues, f.record(5).Issues)
	}
}

// TestIISRemoteDeploy: each target creates or updates the app pool and the site with its
// binding through appcmd, refusing a binding another site uses, deploys the package with
// msdeploy and runs the extra appcmd lines. The app pool and folder passwords reach the session
// as script block arguments from the environment, never in the file; MachineFilter narrows the
// targets.
func TestIISRemoteDeploy(t *testing.T) {
	newFakeTask(t)
	rec := fakeWinPowerShell(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		installStep("IISRemoteDeploy", map[string]string{"EnvironmentName": "web01.example:5986,web02.example", "MachineFilter": "web02.example",
			"AdminUserName": `EXAMPLE\deploy`, "AdminPassword": "iis-Secret1", "WinRMProtocol": "Https", "TestCertificate": "true",
			"WebDeployPackage": `D:\drops\Orders.zip`, "WebDeployParamFile": `D:\drops\Orders.SetParameters.xml`, "OverRideParams": "Db=prod\nMode = fast\n\"Log Level\" = \"warn\"",
			"CreateWebSite": "true", "WebSiteName": "Orders", "WebSitePhysicalPath": `D:\sites\Orders`, "WebSitePhysicalPathAuth": "WebSiteWindowsAuth",
			"WebSiteAuthUserName": `EXAMPLE\site`, "WebSiteAuthUserPassword": "site-Secret2", "Protocol": "http", "Port": "8080", "HostNameWithHttp": "orders.example",
			"CreateAppPool": "true", "AppPoolName": "OrdersPool", "AppPoolIdentity": "SpecificUser", "AppPoolUsername": `EXAMPLE\pool`,
			"AppPoolPassword": "pool-Secret3", "AppCmdCommands": "set config /section:x /y:z", "DeployInParallel": "false"}),
		installStep("IISRemoteDeploy", map[string]string{"EnvironmentName": "web01.example", "MachineFilter": "nope",
			"WebDeployPackage": `D:\p.zip`}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	calls := winCalls(t, rec)
	if len(calls) != 1 {
		t.Fatalf("powershell calls %d, want 1", len(calls))
	}
	s := calls[0].script
	// Inside the script block text every ' is doubled.
	wantScript(t, "iis", s, "@{ Name = 'web02.example'; Host = 'web02.example'; Port = 0 }", "$useSSL = $true",
		"$opt = New-PSSessionOption -SkipCACheck -SkipCNCheck -SkipRevocationCheck", "$parallel = $false",
		"[scriptblock]::Create('param($s1, $s2)", "$sbArgs = @($env:REMOTE_TASK_SECRET_1, $env:REMOTE_TASK_SECRET_2)",
		"if (Test-Iis ''apppool'' ''OrdersPool'')", "Invoke-Tool $appcmd @(''add'', ''apppool'', ''/name:OrdersPool'')",
		"(''/processModel.password:'' + $s1 + '''')", "''/processModel.userName:EXAMPLE\\pool''",
		"if (Test-Iis ''site'' ''Orders'')", "''/bindings:http/*:8080:orders.example''", "''/physicalPath:D:\\sites\\Orders''",
		"(''/password:'' + $s2 + '''')", "-contains ''http/*:8080:orders.example''",
		"''/+bindings.[protocol=''''http'''',bindingInformation=''''*:8080:orders.example'''']''",
		"''set'', ''app'', ''Orders/'', ''/applicationPool:OrdersPool''", "'' is used by the site ''",
		`-source:package="D:\drops\Orders.zip" -dest:auto -setParamFile:"D:\drops\Orders.SetParameters.xml"`,
		`-setParam:name="IIS Web Application Name",value="Orders" -setParam:name="Db",value="prod" -setParam:name="Mode",value="fast" -setParam:name="Log Level",value="warn"`,
		"Invoke-Tool $appcmd @(''set'', ''config'', ''/section:x'', ''/y:z'')")
	noSecret(t, "iis", s, "iis-Secret1", "site-Secret2", "pool-Secret3")
	wantEnv(t, "iis", calls[0], "REMOTE_TASK_PASSWORD=iis-Secret1", "REMOTE_TASK_SECRET_1=pool-Secret3", "REMOTE_TASK_SECRET_2=site-Secret2")
	if !issueWith(f, 1, "skip checks of the machines' HTTPS certificates") {
		t.Errorf("no certificate warning: %q", issueTexts(f.record(1).Issues))
	}
	if !issueWith(f, 2, `MachineFilter "nope" names none`) {
		t.Errorf("issues %v", f.record(2).Issues)
	}
}

// TestSqlRemoteDacpacDeploy: each target runs SqlPackage /Action:Publish for the target method,
// with the SQL password or the whole connection string handed to the session from the
// environment; Http without TestCertificate options is the default.
func TestSqlRemoteDacpacDeploy(t *testing.T) {
	newFakeTask(t)
	rec := fakeWinPowerShell(t)
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		installStep("SqlRemoteDacpacDeploy", map[string]string{"EnvironmentName": "sql01.example", "AdminUserName": `EXAMPLE\deploy`,
			"AdminPassword": "sql-Secret1", "DacpacFile": `D:\drops\Orders.dacpac`, "DatabaseName": "Orders", "SqlUsername": "sa",
			"SqlPassword": "sa-Secret2", "PublishProfile": `D:\drops\prod.publish.xml`, "AdditionalArguments": "/p:BlockOnPossibleDataLoss=false"}),
		installStep("SqlRemoteDacpacDeploy", map[string]string{"EnvironmentName": "sql01.example,sql02.example", "Protocol": "Https", "TestCertificate": "false",
			"DacpacFile": `D:\d.dacpac`, "TargetMethod": "connectionString", "ConnectionString": "Server=x;Password=cs-Secret3"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	calls := winCalls(t, rec)
	if len(calls) != 2 {
		t.Fatalf("powershell calls %d, want 2", len(calls))
	}
	s1 := calls[0].script
	wantScript(t, "server", s1, "$useSSL = $false", "$opt = New-PSSessionOption \n", "Get-Command SqlPackage.exe",
		"Invoke-Tool $sqlpackage @(''/Action:Publish'', ''/SourceFile:D:\\drops\\Orders.dacpac'', ''/TargetServerName:localhost'', "+
			"''/TargetDatabaseName:Orders'', ''/TargetUser:sa'', (''/TargetPassword:'' + $s1 + ''''), ''/Profile:D:\\drops\\prod.publish.xml'', "+
			"''/p:BlockOnPossibleDataLoss=false'')")
	noSecret(t, "server", s1, "sql-Secret1", "sa-Secret2")
	wantEnv(t, "server", calls[0], "REMOTE_TASK_PASSWORD=sql-Secret1", "REMOTE_TASK_SECRET_1=sa-Secret2")
	s2 := calls[1].script
	wantScript(t, "connection string", s2, "$useSSL = $true", "$opt = New-PSSessionOption \n", "(''/TargetConnectionString:'' + $s1 + '''')")
	noSecret(t, "connection string", s2, "cs-Secret3")
	wantEnv(t, "connection string", calls[1], "REMOTE_TASK_SECRET_1=Server=x;Password=cs-Secret3")
	if in := runningInputs(t, f, 2); in["ConnectionString"] != "***" || runningInputs(t, f, 1)["SqlPassword"] != "***" {
		t.Errorf("the running records show the inputs %v / %v", runningInputs(t, f, 1), in)
	}
	if issueWith(f, 1, "HTTPS certificates") || issueWith(f, 2, "HTTPS certificates") {
		t.Errorf("certificate warning without skipped checks: %q", issueTexts(f.record(2).Issues))
	}
}

// TestRemoteWindowsFileCopyChanged: the copy job skips files of the same content through
// robocopy's /XF and marks a change in the folder $env:REMOTE_TASK_CHANGED names, which the
// agent turns into the changed output. The fake powershell marks a change for one machine only.
func TestRemoteWindowsFileCopyChanged(t *testing.T) {
	newFakeTask(t)
	old := winRemoteOS
	winRemoteOS = "windows"
	t.Cleanup(func() { winRemoteOS = old })
	rec := recTool(t, "powershell.exe", `for a; do f=$a; done; cat "$f"`,
		`for a; do f=$a; done; if grep -q changed.example "$f"; then touch "$REMOTE_TASK_CHANGED/m"; fi`)
	f := &fakeReports{}
	req := runInWork(t, f, t.TempDir(), fakeMessage(
		workStep("mkdir -p drop/site && echo x > drop/site/a.txt"),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/site", "MachineNames": "changed.example",
			"AdminUserName": "deploy", "AdminPassword": "p", "TargetPath": `D:\x`}, "name", "cp"),
		installStep("RemoteWindowsFileCopy", map[string]string{"SourcePath": "drop/site", "MachineNames": "web01.example",
			"AdminUserName": "deploy", "AdminPassword": "p", "TargetPath": `D:\x`}, "name", "same"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	calls := feedCalls(t, rec)
	if len(calls) != 2 {
		t.Fatalf("powershell calls %d, want 2", len(calls))
	}
	wantScript(t, "copy", strings.Join(calls[0], "\n"), "function Test-Same($a, $b)", "-Algorithm SHA256",
		"$t.LastWriteTimeUtc -ne $i.LastWriteTimeUtc -and (Test-Same $i.FullName $t.FullName)", "$a += '/XF'",
		"} elseif (-not ($extra -match '^/(MIR|PURGE)$')) {",
		"($LASTEXITCODE -band 1)", "Join-Path $env:REMOTE_TASK_CHANGED")
	out := outputsOf(t, req)
	if out["cp.changed"] != "true" || out["same.changed"] != "false" {
		t.Errorf("outputs %v", out)
	}
}

// TestWinRMConnection: winrmEndpoint gives RemotePowerShell and RemoteWindowsFileCopy the machine,
// the account, the authentication, HTTPS or HTTP and the pin of a winrm connection. The account
// reaches the script through the environment only; a pinned certificate is checked before
// PowerShell starts and only then are the session's CA and name checks turned off; a certificate
// other than the pinned one, and an input the connection already gives, fail the step before
// PowerShell runs.
func TestWinRMConnection(t *testing.T) {
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	defer ts.Close()
	addr := ts.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	pin := sha1.Sum(ts.Certificate().Raw)
	off := false
	newFakeTask(t)
	rec := fakeWinPowerShell(t)
	m := fakeMessage(
		workStep("mkdir -p drop && echo x > drop/a.txt"),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "app01", "InlineScript": "Get-Date"}),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "app02", "InlineScript": "Get-Date"}),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "plain", "InlineScript": "Get-Date"}),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "wrong"}, "condition", "always()"),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "app02", "UserName": "x"}, "condition", "always()"),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "app02", "Machines": "app09"}, "condition", "always()"),
		installStep("RemoteWindowsFileCopy", map[string]string{"winrmEndpoint": "app01", "SourcePath": "drop", "TargetPath": `D:\site`},
			"condition", "always()"),
		installStep("RemoteWindowsFileCopy", map[string]string{"winrmEndpoint": "app02", "SourcePath": "drop", "TargetPath": `D:\site`,
			"AdminPassword": "x"}, "condition", "always()"),
		installStep("RemotePowerShell", map[string]string{"winrmEndpoint": "reg"}, "condition", "always()"),
	)
	m["connections"] = map[string]protocol.Connection{
		"app01": {Kind: "winrm", URL: "winrm://" + addr, Auth: protocol.ConnectionAuth{Username: `.\deploy`, Password: "wr-Secret1",
			Thumbprint: hex.EncodeToString(pin[:])}},
		"app02": {Kind: "winrm", URL: "winrm://app02.example", Auth: protocol.ConnectionAuth{Username: `APP02\ops`, Password: "wr-Secret2"}},
		"plain": {Kind: "winrm", URL: "winrm://app03.example", Auth: protocol.ConnectionAuth{Username: "ops", Password: "wr-Secret3",
			Authentication: "Kerberos", UseHTTPS: &off}},
		"wrong": {Kind: "winrm", URL: "winrm://" + addr, Auth: protocol.ConnectionAuth{Username: "ops", Password: "wr-Secret4",
			Thumbprint: strings.Repeat("AB", 32)}},
		"reg": {Kind: "registry", URL: "https://reg.example", Auth: protocol.ConnectionAuth{Username: "r", Password: "reg-pass"}},
	}
	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), m)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed,
		protocol.Failed, protocol.Succeeded, protocol.Failed, protocol.Failed)
	calls := winCalls(t, rec)
	if len(calls) != 4 {
		t.Fatalf("powershell calls %d, want 4", len(calls))
	}
	s1 := calls[0].script
	wantScript(t, "pinned", s1, "$cred = New-TaskCredential $env:REMOTE_TASK_USER", "$useSSL = $true", "$auth = 'Negotiate'",
		"@{ Name = '"+addr+"'; Host = '127.0.0.1'; Port = "+port+" }",
		"$opt.SkipCACheck = $true; $opt.SkipCNCheck = $true; $opt.SkipRevocationCheck = $true")
	noSecret(t, "pinned", s1, "wr-Secret1", `.\deploy`)
	wantEnv(t, "pinned", calls[0], "REMOTE_TASK_PASSWORD=wr-Secret1", `REMOTE_TASK_USER=.\deploy`)
	if hasLine(t, f, 2, "wr-Secret1") || !hasLine(t, f, 2, "leak ***") {
		t.Errorf("the password is not masked: %q", f.stepOutput(t, 2))
	}
	if issueWith(f, 2, "HTTPS certificates") {
		t.Errorf("a pinned certificate gets the skip warning: %q", issueTexts(f.record(2).Issues))
	}
	s2 := calls[1].script
	wantScript(t, "default", s2, "@{ Name = 'app02.example'; Host = 'app02.example'; Port = 5986 }", "$useSSL = $true", "$auth = 'Negotiate'")
	if strings.Contains(s2, "SkipCACheck") {
		t.Errorf("a connection without a thumbprint skips the CA check:\n%s", s2)
	}
	wantScript(t, "http", calls[2].script, "@{ Name = 'app03.example'; Host = 'app03.example'; Port = 5985 }", "$useSSL = $false",
		"$auth = 'Kerberos'")
	if !issueWith(f, 5, "did not show the pinned certificate, so no password was sent") || !issueWith(f, 5, "thumbprint is "+strings.ToUpper(hex.EncodeToString(sum256(ts)))) {
		t.Errorf("mismatch issues %q", issueTexts(f.record(5).Issues))
	}
	if !issueWith(f, 6, "winrmEndpoint and UserName are both set") || !issueWith(f, 7, "winrmEndpoint and Machines are both set") ||
		!issueWith(f, 9, "winrmEndpoint and AdminPassword are both set") || !issueWith(f, 10, "did not receive winrm connection 'reg'") {
		t.Errorf("issues %q / %q / %q / %q", issueTexts(f.record(6).Issues), issueTexts(f.record(7).Issues), issueTexts(f.record(9).Issues),
			issueTexts(f.record(10).Issues))
	}
	s4 := calls[3].script
	wantScript(t, "copy", s4, "$user = $env:REMOTE_TASK_USER", `Root = '\\127.0.0.1\D$'`)
	noSecret(t, "copy", s4, "wr-Secret1", `.\deploy`)
	wantEnv(t, "copy", calls[3], "REMOTE_TASK_PASSWORD=wr-Secret1", `REMOTE_TASK_USER=.\deploy`)
}

func sum256(ts *httptest.Server) []byte {
	s := sha256.Sum256(ts.Certificate().Raw)
	return s[:]
}

// TestCheckPin: the pin takes the SHA-1 or the SHA-256 thumbprint of the leaf certificate, in any
// letter case, and refuses any other certificate and a pin that is not 40 or 64 hex digits.
func TestCheckPin(t *testing.T) {
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	defer ts.Close()
	addr := ts.Listener.Addr().String()
	s1 := sha1.Sum(ts.Certificate().Raw)
	for _, pin := range []string{hex.EncodeToString(s1[:]), strings.ToUpper(hex.EncodeToString(sum256(ts)))} {
		if err := checkPin(t.Context(), addr, pin); err != nil {
			t.Errorf("pin %s: %v", pin, err)
		}
	}
	other := s1
	other[0] ^= 1
	for _, pin := range []string{hex.EncodeToString(other[:]), strings.Repeat("0", 64), "abc", strings.Repeat("Z", 40), ""} {
		if err := checkPin(t.Context(), addr, pin); err == nil {
			t.Errorf("pin %q accepted", pin)
		}
	}
}
