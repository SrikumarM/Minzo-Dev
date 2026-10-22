// SPDX-License-Identifier: Apache-2.0

//go:build windows

package executor

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/batikair/pipelines/internal/protocol"
)

// TestIISWindows covers R23, R24 and R30 against a real IIS: it creates a site and its app pool
// over a folder under %TEMP%, deploys a folder into it with a backup, stops and starts it, and
// restores the backup. It needs IIS and an elevated process (TD-13).
func TestIISWindows(t *testing.T) {
	if _, err := os.Stat(appcmdPath()); err != nil {
		t.Skipf("IIS is not installed: %s is missing (TD-13)", appcmdPath())
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("the test process is not elevated, so it cannot change IIS (TD-13)")
	}
	dir := t.TempDir()
	name := fmt.Sprintf("ci-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_ = exec.Command(appcmdPath(), "delete", "site", name).Run()
		_ = exec.Command(appcmdPath(), "delete", "apppool", name).Run()
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	site, pkg, backups := filepath.Join(dir, "site"), filepath.Join(dir, "pkg"), filepath.Join(dir, "backups")
	writeTree(t, site, map[string]string{"old.txt": "old"})
	writeTree(t, pkg, map[string]string{"index.html": "new",
		"web.config": `<configuration><appSettings><add key="Greeting" value="dev"/></appSettings></configuration>`})
	state := func() string {
		out, _ := exec.Command(appcmdPath(), "list", "site", name, "/text:state").Output()
		return strings.TrimSpace(string(out))
	}

	f := &fakeReports{}
	runInWork(t, f, t.TempDir(), transformMessage(map[string]string{"Greeting": "prod"}, nil,
		fileStep("IISSiteManage", map[string]string{"WebsiteName": name, "WebsitePhysicalPath": site, "AddBinding": "true",
			"Bindings":                        fmt.Sprintf(`{"bindings":[{"protocol":"http","ipAddress":"All Unassigned","hostname":"","port":"%d"}]}`, port),
			"CreateOrUpdateAppPoolForWebsite": "true", "AppPoolNameForWebsite": name, "DotNetVersionForWebsite": "No Managed Code"}),
		fileStep("IISSiteDeploy", map[string]string{"WebSiteName": name, "Package": pkg, "TakeAppOfflineFlag": "true",
			"RemoveAdditionalFilesFlag": "true", "XmlVariableSubstitution": "true", "backupPath": backups}),
		fileStep("IISSiteManage", map[string]string{"ActionIISWebsite": "StopWebsite", "StartStopWebsiteName": name}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if got := tree(t, site); !slices.Equal(got, []string{"index.html", "web.config"}) {
		t.Fatalf("deployed %q", got)
	}
	if got := readFile(t, filepath.Join(site, "web.config")); !strings.Contains(got, `value="prod"`) {
		t.Fatalf("web.config %s", got)
	}
	if got := tree(t, backups); len(got) != 1 || !strings.HasPrefix(got[0], name+"_") {
		t.Fatalf("backups %q", got)
	}
	if s := state(); s != "Stopped" {
		t.Fatalf("the site is %q after StopWebsite", s)
	}

	f = &fakeReports{}
	runInWork(t, f, t.TempDir(), fakeMessage(
		fileStep("IISSiteManage", map[string]string{"ActionIISWebsite": "StartWebsite", "StartStopWebsiteName": name}),
		fileStep("IISSiteManage", map[string]string{"ActionIISWebsite": "RestoreBackup", "StartStopWebsiteName": name, "backupPath": backups}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if s := state(); s != "Started" {
		t.Fatalf("the site is %q after StartWebsite", s)
	}
	if got := tree(t, site); !slices.Equal(got, []string{"old.txt"}) {
		t.Fatalf("restored %q", got)
	}
}
