// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/mask"
)

// renderCmds shows each command as its words, "-" in front of one whose failure is only logged
// and the state it waits for after it.
func renderCmds(cmds []iisCmd) []string {
	var out []string
	for _, c := range cmds {
		l := strings.Join(c.argv, " ")
		if c.mayFail {
			l = "- " + l
		}
		if c.wait != nil {
			l += fmt.Sprintf(" [wait %s %s %s %s]", c.wait.kind, c.wait.id, c.wait.state, c.wait.limit)
		}
		out = append(out, l)
	}
	return out
}

// TestIISManageCmds covers R24 and KTD12: the appcmd command lines of each IISSiteManage kind
// and action, a create against an update that sets only what the step gives, listed bindings
// replacing the site's, a password kept for the masker, and AppCmdCommands last.
func TestIISManageCmds(t *testing.T) {
	const appid = "appid={4dc3e181-e14b-4a21-b022-59fc669b0914}"
	tests := []struct {
		name    string
		in      map[string]string
		exists  []string // "kind id" of the objects IIS already has
		want    []string
		secrets []string
	}{
		{name: "website create with pool, bindings and authentication", in: map[string]string{
			"IISDeploymentType": "IISWebsite", "ActionIISWebsite": "CreateOrUpdateWebsite", "WebsiteName": "Shop",
			"WebsitePhysicalPath": `D:\sites\shop`, "AddBinding": "true",
			"Bindings": `{"bindings":[{"protocol":"http","ipAddress":"All Unassigned","hostname":"","port":"8080","sslThumbprint":"","sniFlag":false},` +
				`{"protocol":"https","ipAddress":"*","hostname":"shop.example","port":443,"sslThumbprint":"AB12","sniFlag":true}]}`,
			"CreateOrUpdateAppPoolForWebsite": "true", "AppPoolNameForWebsite": "ShopPool", "AppPoolIdentityForWebsite": "SpecificUser",
			"AppPoolUsernameForWebsite": `DOM\svc`, "AppPoolPasswordForWebsite": "p@ss w0rd",
			"ConfigureAuthenticationForWebsite": "true", "AnonymousAuthenticationForWebsite": "true",
			"AppCmdCommands": "list site Shop\n\nset config Shop /section:x /y:z\n"},
			want: []string{
				"appcmd add apppool /name:ShopPool",
				`appcmd set apppool ShopPool /managedRuntimeVersion:v4.0 /managedPipelineMode:Integrated /processModel.identityType:SpecificUser /processModel.userName:DOM\svc /processModel.password:p@ss w0rd`,
				`appcmd add site /name:Shop /physicalPath:D:\sites\shop /bindings:http/*:8080:,https/*:443:shop.example`,
				"appcmd set site Shop /bindings.[protocol='https',bindingInformation='*:443:shop.example'].sslFlags:1",
				"- netsh http delete sslcert hostnameport=shop.example:443",
				"netsh http add sslcert hostnameport=shop.example:443 certhash=AB12 certstorename=MY " + appid,
				"appcmd set app Shop/ /applicationPool:ShopPool",
				"appcmd set config Shop /section:system.webServer/security/authentication/anonymousAuthentication /enabled:true /commit:apphost",
				"appcmd set config Shop /section:system.webServer/security/authentication/basicAuthentication /enabled:false /commit:apphost",
				"appcmd set config Shop /section:system.webServer/security/authentication/windowsAuthentication /enabled:true /commit:apphost",
				"appcmd list site Shop",
				"appcmd set config Shop /section:x /y:z",
			},
			secrets: []string{"p@ss w0rd"}},
		{name: "website update sets only the bindings given", exists: []string{"site Shop"}, in: map[string]string{
			"WebsiteName": "Shop", "AddBinding": "true",
			"Bindings": `{"bindings":[{"protocol":"http","ipAddress":"10.0.0.5","hostname":"shop.example","port":80}]}`},
			want: []string{"appcmd set site Shop /bindings:http/10.0.0.5:80:shop.example"}},
		{name: "website update of folder and its account", exists: []string{"site Shop"}, in: map[string]string{
			"WebsiteName": "Shop", "WebsitePhysicalPath": `E:\shop`, "WebsitePhysicalPathAuth": "WebsiteWindowsAuth",
			"WebsiteAuthUserName": `DOM\web`, "WebsiteAuthUserPassword": "pw1"},
			want:    []string{`appcmd set vdir Shop/ /physicalPath:E:\shop`, `appcmd set vdir Shop/ /userName:DOM\web /password:pw1`},
			secrets: []string{"pw1"}},
		{name: "start website", in: map[string]string{"ActionIISWebsite": "StartWebsite", "StartStopWebsiteName": "Shop"},
			want: []string{"appcmd start site Shop [wait site Shop Started 30s]"}},
		{name: "stop website", in: map[string]string{"ActionIISWebsite": "stopwebsite", "StartStopWebsiteName": "Shop"},
			want: []string{"appcmd stop site Shop [wait site Shop Stopped 30s]"}},
		{name: "restore backup runs only AppCmdCommands", in: map[string]string{"ActionIISWebsite": "RestoreBackup",
			"StartStopWebsiteName": "Shop", "backupPath": `D:\backups`, "AppCmdCommands": "list site Shop"},
			want: []string{"appcmd list site Shop"}},
		{name: "application create with an existing pool", exists: []string{"apppool ApiPool"}, in: map[string]string{
			"IISDeploymentType": "IISWebApplication", "ParentWebsiteNameForApplication": "Shop", "VirtualPathForApplication": "api",
			"PhysicalPathForApplication": `D:\api`, "ApplicationPhysicalPathAuth": "ApplicationWindowsAuth",
			"ApplicationAuthUserName": "u", "ApplicationAuthUserPassword": "pw2",
			"CreateOrUpdateAppPoolForApplication": "true", "AppPoolNameForApplication": "ApiPool", "DotNetVersionForApplication": "No Managed Code"},
			want: []string{
				"appcmd set apppool ApiPool /managedRuntimeVersion:",
				`appcmd add app /site.name:Shop /path:/api /physicalPath:D:\api`,
				"appcmd set vdir Shop/api/ /userName:u /password:pw2",
				"appcmd set app Shop/api /applicationPool:ApiPool",
			},
			secrets: []string{"pw2"}},
		{name: "virtual directory update back to pass-through", exists: []string{"vdir Shop/assets"}, in: map[string]string{
			"IISDeploymentType": "IISVirtualDirectory", "ParentWebsiteNameForVD": "Shop", "VirtualPathForVD": "/assets",
			"PhysicalPathForVD": `D:\assets`, "VDPhysicalPathAuth": "VDUserPassThrough"},
			want: []string{`appcmd set vdir Shop/assets /physicalPath:D:\assets`, "appcmd set vdir Shop/assets /userName: /password:"}},
		{name: "virtual directory create", in: map[string]string{
			"IISDeploymentType": "IISVirtualDirectory", "ParentWebsiteNameForVD": "Shop", "VirtualPathForVD": "/assets"},
			want: []string{`appcmd add vdir /app.name:Shop/ /path:/assets /physicalPath:%SystemDrive%\inetpub\wwwroot`}},
		{name: "app pool create", in: map[string]string{"IISDeploymentType": "IISApplicationPool", "AppPoolName": "P"},
			want: []string{"appcmd add apppool /name:P",
				"appcmd set apppool P /managedRuntimeVersion:v4.0 /managedPipelineMode:Integrated /processModel.identityType:ApplicationPoolIdentity"}},
		{name: "app pool update", exists: []string{"apppool P"}, in: map[string]string{"IISDeploymentType": "IISApplicationPool",
			"AppPoolName": "P", "PipeLineMode": "classic", "AppPoolIdentity": "networkservice"},
			want: []string{"appcmd set apppool P /managedPipelineMode:Classic /processModel.identityType:NetworkService"}},
		{name: "start app pool", in: map[string]string{"IISDeploymentType": "IISApplicationPool", "ActionIISApplicationPool": "StartAppPool",
			"StartStopRecycleAppPoolName": "P"}, want: []string{"appcmd start apppool P [wait apppool P Started 30s]"}},
		{name: "stop app pool", in: map[string]string{"IISDeploymentType": "IISApplicationPool", "ActionIISApplicationPool": "StopAppPool",
			"StartStopRecycleAppPoolName": "P"}, want: []string{"appcmd stop apppool P [wait apppool P Stopped 30s]"}},
		{name: "recycle app pool", in: map[string]string{"IISDeploymentType": "IISApplicationPool", "ActionIISApplicationPool": "RecycleAppPool",
			"StartStopRecycleAppPoolName": "P"}, want: []string{"appcmd recycle apppool P"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmds, secrets, err := iisManageCmds(iisIn(tt.in), func(kind, id string) bool { return slices.Contains(tt.exists, kind+" "+id) })
			if err != nil {
				t.Fatal(err)
			}
			got := renderCmds(cmds)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if !slices.Equal(secrets, tt.secrets) {
				t.Fatalf("secrets %q, want %q", secrets, tt.secrets)
			}
			m := mask.New(secrets...)
			for _, l := range got {
				for _, sec := range tt.secrets {
					if strings.Contains(m.Mask(l), sec) {
						t.Fatalf("the password is not masked in %q", m.Mask(l))
					}
				}
			}
		})
	}
	if _, _, err := iisManageCmds(iisIn{"ActionIISWebsite": "StartWebsite"}, func(string, string) bool { return false }); err == nil ||
		!strings.Contains(err.Error(), "'StartStopWebsiteName'") {
		t.Fatalf("a missing site name gave %v", err)
	}
}

// TestIISDeployActions covers R23: the order of IISSiteDeploy's work for a zip and a folder,
// with and without a backup, the offline page and the transforms.
func TestIISDeployActions(t *testing.T) {
	tests := []struct {
		zip, backup, offline, transform bool
		want                            []string
	}{
		{true, true, true, true, []string{"extract", "backup", "offline", "stopPool", "sync", "transform", "startPool", "online"}},
		{true, false, false, false, []string{"extract", "stopPool", "sync", "startPool"}},
		{false, true, false, true, []string{"backup", "stopPool", "sync", "transform", "startPool"}},
		{false, false, true, false, []string{"offline", "stopPool", "sync", "startPool", "online"}},
	}
	for _, tt := range tests {
		if got := deployActions(tt.zip, tt.backup, tt.offline, tt.transform); !slices.Equal(got, tt.want) {
			t.Errorf("zip %v backup %v offline %v transform %v: got %q, want %q", tt.zip, tt.backup, tt.offline, tt.transform, got, tt.want)
		}
	}
	o, ok := deployXform(iisIn{"XmlTransformation": "true", "XmlVariableSubstitution": "true", "JSONFiles": "appsettings.json"}, "Production")
	want := xformOpts{rules: "-transform **\\*.Release.config -xml **\\*.config\n-transform **\\*.Production.config -xml **\\*.config",
		xmlFiles: "**\\*.config\n**\\parameters.xml", jsonFiles: "appsettings.json"}
	if !ok || o != want {
		t.Fatalf("got %+v %v, want %+v", o, ok, want)
	}
	if o, ok := deployXform(iisIn{"XmlTransformation": "true"}, ""); !ok || o.rules != "-transform **\\*.Release.config -xml **\\*.config" {
		t.Fatalf("outside a deployment got %+v %v", o, ok)
	}
	if _, ok := deployXform(iisIn{"XmlTransformation": "false"}, "Production"); ok {
		t.Fatal("no transform input asked for a transform")
	}
}

// TestIISSync covers KTD12's file sync: a file of the same size and time is left alone, a
// changed one is copied, extras go only with removeExtra, and App_Data and app_offline.htm stay.
func TestIISSync(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeTree(t, src, map[string]string{"same.txt": "aaaa", "changed.txt": "new", "sub/b.txt": "b", "App_Data/new.db": "n"})
	writeTree(t, dst, map[string]string{"same.txt": "bbbb", "changed.txt": "old!", "old.txt": "o", "sub/c.txt": "c",
		"App_Data/keep.db": "k", "app_offline.htm": "off"})
	stamp := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	for _, p := range []string{filepath.Join(src, "same.txt"), filepath.Join(dst, "same.txt")} {
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	copied, removed, err := syncDir(context.Background(), src, dst, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := tree(t, dst), []string{"App_Data/", "App_Data/keep.db", "app_offline.htm", "changed.txt", "same.txt", "sub/", "sub/b.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tree %q, want %q", got, want)
	}
	if readFile(t, filepath.Join(dst, "same.txt")) != "bbbb" || readFile(t, filepath.Join(dst, "changed.txt")) != "new" {
		t.Fatal("the sync did not go by size and time")
	}
	if copied != 2 || removed != 2 {
		t.Fatalf("copied %d removed %d, want 2 and 2", copied, removed)
	}
	dst2 := t.TempDir()
	writeTree(t, dst2, map[string]string{"old.txt": "o", "App_Data/keep.db": "k"})
	if _, _, err := syncDir(context.Background(), src, dst2, false, false); err != nil {
		t.Fatal(err)
	}
	if got, want := tree(t, dst2), []string{"App_Data/", "App_Data/keep.db", "App_Data/new.db", "changed.txt", "old.txt", "same.txt", "sub/", "sub/b.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tree %q, want %q", got, want)
	}
}

// TestIISBackups covers KTD12's backups: the name, the zip of the folder, keeping the newest
// backups of the same site and application, the newest zip of a folder, and the offline page.
func TestIISBackups(t *testing.T) {
	prefix := backupPrefix("Shop", "/api/v1")
	if prefix != "Shop_api_v1" || backupPrefix("Shop", "") != "Shop" {
		t.Fatalf("prefix %q", prefix)
	}
	name := backupName(prefix, time.Date(2026, 10, 23, 9, 8, 7, 0, time.FixedZone("x", 3600)))
	if name != "Shop_api_v1_20261023-080807.zip" {
		t.Fatalf("name %q", name)
	}
	site, dir := t.TempDir(), t.TempDir()
	writeTree(t, site, map[string]string{"web.config": "<c/>", "bin/app.dll": "dll"})
	if err := zipFolder(context.Background(), site, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	for _, f := range zr.File {
		entries = append(entries, f.Name)
	}
	zr.Close()
	if want := []string{"bin/", "bin/app.dll", "web.config"}; !slices.Equal(entries, want) {
		t.Fatalf("entries %q, want %q", entries, want)
	}
	for _, n := range []string{"Shop_api_v1_20261021-000000.zip", "Shop_api_v1_20261022-000000.zip", "Shop_20260101-000000.zip", "other.zip"} {
		writeTree(t, dir, map[string]string{n: "z"})
	}
	gone, err := pruneBackups(dir, prefix, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(dir, "Shop_api_v1_20261021-000000.zip")}; !slices.Equal(gone, want) {
		t.Fatalf("deleted %q, want %q", gone, want)
	}
	if got, want := tree(t, dir), []string{"Shop_20260101-000000.zip", "Shop_api_v1_20261022-000000.zip", name, "other.zip"}; !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
	// A folder shared with Shop/api/v1 and other.zip, both written later, still gives Shop's own.
	for _, n := range []string{name, "other.zip"} {
		if err := os.Chtimes(filepath.Join(dir, n), time.Now().Add(time.Hour), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	newest := filepath.Join(dir, "Shop_20260101-000000.zip")
	if got, err := newestZip(dir, "Shop"); err != nil || got != newest {
		t.Fatalf("newest %q %v", got, err)
	}
	other := filepath.Join(dir, "other.zip")
	if got, err := newestZip(other, "Shop"); err != nil || got != other {
		t.Fatalf("a zip file gave %q %v", got, err)
	}
	if _, err := newestZip(t.TempDir(), "Shop"); err == nil {
		t.Fatal("an empty folder gave a zip")
	}
	if len(offlinePage) <= 512 {
		t.Fatalf("the offline page is %d bytes", len(offlinePage))
	}
}
