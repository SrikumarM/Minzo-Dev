// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The IIS tasks (R23, R24, KTD12). This file holds what every platform builds and tests: the
// appcmd command lines, the input decoding and IISSiteDeploy's file work. iis_windows.go runs
// them, and iis_other.go fails the tasks on other agents.

// iisCmd is one command an IIS task runs. argv[0] is appcmd, netsh or dism, which the Windows
// runner finds under %windir%.
type iisCmd struct {
	argv    []string
	mayFail bool     // a failure is logged and the task goes on
	wait    *iisWait // the state to wait for after the command; it is skipped when already there
}

// iisWait is the state a site or app pool is to reach within limit.
type iisWait struct {
	kind, id, state string // kind is the appcmd object: site or apppool
	limit           time.Duration
}

const (
	iisManageWait = 30 * time.Second // IISSiteManage's start and stop
	iisPoolWait   = 60 * time.Second // IISSiteDeploy's app pool stop and start
	iisDefaultDir = `%SystemDrive%\inetpub\wwwroot`
	// iisAppID is the application id IIS's own certificate bindings use.
	iisAppID = "appid={4dc3e181-e14b-4a21-b022-59fc669b0914}"
)

// stateCmd is appcmd's start, stop or recycle of the site or apppool id. Start and stop wait up
// to limit for the new state.
func stateCmd(verb, kind, id string, limit time.Duration) iisCmd {
	c := iisCmd{argv: []string{"appcmd", verb, kind, id}}
	switch verb {
	case "start":
		c.wait = &iisWait{kind, id, "Started", limit}
	case "stop":
		c.wait = &iisWait{kind, id, "Stopped", limit}
	}
	return c
}

// iisIn are the inputs of an IIS task. The compiler leaves manifest defaults to the runner, and
// an empty input counts as not given.
type iisIn map[string]string

func (in iisIn) given(name string) bool { return strings.TrimSpace(in[name]) != "" }

// get is the input name, or def when it is not given.
func (in iisIn) get(name, def string) string {
	if v := strings.TrimSpace(in[name]); v != "" {
		return v
	}
	return def
}

func (in iisIn) is(name string, def bool) bool {
	if !in.given(name) {
		return def
	}
	return strings.EqualFold(in.get(name, ""), "true")
}

// pick is the pickList input name, or def, as the option it names: values match without case.
func (in iisIn) pick(name, def string, options ...string) string {
	return pick(in.get(name, def), options...)
}

// appPath is a virtual path as IIS writes it, /api or /app/assets, or "" for none.
func appPath(v string) string {
	v = strings.Trim(strings.ReplaceAll(strings.TrimSpace(v), `\`, "/"), "/")
	if v == "" {
		return ""
	}
	return "/" + v
}

// iisManageCmds builds IISSiteManage's appcmd commands for its kind and action, then each line
// of AppCmdCommands (R24). exists says whether IIS has the object of an appcmd kind and id: a
// missing one is added, and an existing one gets only the settings the step gives, so the others
// stay. RestoreBackup builds nothing here; the runner restores. The second result holds the
// passwords on the command lines, for the masker (KTD12).
func iisManageCmds(in iisIn, exists func(kind, id string) bool) ([]iisCmd, []string, error) {
	b := &iisBuild{in: in, exists: exists}
	switch kind := in.pick("IISDeploymentType", "IISWebsite", "IISWebsite", "IISWebApplication", "IISVirtualDirectory", "IISApplicationPool"); kind {
	case "IISWebsite":
		switch action := in.pick("ActionIISWebsite", "CreateOrUpdateWebsite", "CreateOrUpdateWebsite", "StartWebsite", "StopWebsite", "RestoreBackup"); action {
		case "CreateOrUpdateWebsite":
			b.website()
		case "StartWebsite":
			b.add(stateCmd("start", "site", b.need("StartStopWebsiteName"), iisManageWait))
		case "StopWebsite":
			b.add(stateCmd("stop", "site", b.need("StartStopWebsiteName"), iisManageWait))
		case "RestoreBackup":
			b.need("StartStopWebsiteName")
			b.need("backupPath")
		default:
			return nil, nil, fmt.Errorf("the input 'ActionIISWebsite' is '%s': use CreateOrUpdateWebsite, StartWebsite, StopWebsite or RestoreBackup", action)
		}
	case "IISWebApplication":
		b.application()
	case "IISVirtualDirectory":
		site, path := b.need("ParentWebsiteNameForVD"), appPath(b.need("VirtualPathForVD"))
		id := site + path
		create := !exists("vdir", id)
		if create {
			b.cmd("add", "vdir", "/app.name:"+site+"/", "/path:"+path, "/physicalPath:"+in.get("PhysicalPathForVD", iisDefaultDir))
		} else if in.given("PhysicalPathForVD") {
			b.cmd("set", "vdir", id, "/physicalPath:"+in.get("PhysicalPathForVD", ""))
		}
		b.folderAccount(id, create, "VDPhysicalPathAuth", "VDWindowsAuth", "VDAuthUserName", "VDAuthUserPassword")
	case "IISApplicationPool":
		switch action := in.pick("ActionIISApplicationPool", "CreateOrUpdateAppPool", "CreateOrUpdateAppPool", "StartAppPool", "StopAppPool", "RecycleAppPool"); action {
		case "CreateOrUpdateAppPool":
			b.pool(b.need("AppPoolName"), "")
		case "StartAppPool", "StopAppPool", "RecycleAppPool":
			verb := strings.ToLower(strings.TrimSuffix(action, "AppPool"))
			b.add(stateCmd(verb, "apppool", b.need("StartStopRecycleAppPoolName"), iisManageWait))
		default:
			return nil, nil, fmt.Errorf("the input 'ActionIISApplicationPool' is '%s': use CreateOrUpdateAppPool, StartAppPool, StopAppPool or RecycleAppPool", action)
		}
	default:
		return nil, nil, fmt.Errorf("the input 'IISDeploymentType' is '%s': use IISWebsite, IISWebApplication, IISVirtualDirectory or IISApplicationPool", kind)
	}
	if b.err != nil {
		return nil, nil, b.err
	}
	for _, l := range lines(in["AppCmdCommands"]) {
		args, err := splitArgs(l)
		if err != nil {
			return nil, nil, fmt.Errorf("an AppCmdCommands line cannot be read: %w", err)
		}
		b.cmd(args...)
	}
	return b.cmds, b.secrets, nil
}

// iisBuild collects IISSiteManage's commands, the passwords on them, and the first missing
// input.
type iisBuild struct {
	in      iisIn
	exists  func(kind, id string) bool
	cmds    []iisCmd
	secrets []string
	err     error
}

func (b *iisBuild) add(c iisCmd) { b.cmds = append(b.cmds, c) }

// cmd adds the appcmd command args.
func (b *iisBuild) cmd(args ...string) { b.add(iisCmd{argv: append([]string{"appcmd"}, args...)}) }

// need is the input name; a missing one fails the task (docs/tasks/IISSiteManage.md step 2).
func (b *iisBuild) need(name string) string {
	v := b.in.get(name, "")
	if v == "" && b.err == nil {
		b.err = fmt.Errorf("task 'IISSiteManage' needs input '%s'", name)
	}
	return v
}

// pool creates or updates the app pool name from the inputs AppPoolName's group with suffix suf
// (none, ForWebsite or ForApplication).
func (b *iisBuild) pool(name, suf string) {
	in := b.in
	create := !b.exists("apppool", name)
	if create {
		b.cmd("add", "apppool", "/name:"+name)
	}
	set := []string{"set", "apppool", name}
	if create || in.given("DotNetVersion"+suf) {
		v := in.pick("DotNetVersion"+suf, "v4.0", "v4.0", "v2.0", "No Managed Code")
		if v == "No Managed Code" {
			v = ""
		}
		set = append(set, "/managedRuntimeVersion:"+v)
	}
	if create || in.given("PipeLineMode"+suf) {
		set = append(set, "/managedPipelineMode:"+in.pick("PipeLineMode"+suf, "Integrated", "Integrated", "Classic"))
	}
	identity := in.pick("AppPoolIdentity"+suf, "ApplicationPoolIdentity",
		"ApplicationPoolIdentity", "LocalService", "LocalSystem", "NetworkService", "SpecificUser")
	if create || in.given("AppPoolIdentity"+suf) {
		set = append(set, "/processModel.identityType:"+identity)
	}
	if identity == "SpecificUser" {
		set = append(set, "/processModel.userName:"+b.need("AppPoolUsername"+suf))
		if pw := in["AppPoolPassword"+suf]; pw != "" {
			set = append(set, "/processModel.password:"+pw)
			b.secrets = append(b.secrets, pw)
		}
	}
	if len(set) > 3 {
		b.cmd(set...)
	}
}

// folderAccount sets the account IIS reaches the folder of the virtual directory vdir with:
// a named Windows account, or pass-through, which clears it. A new directory is pass-through
// already.
func (b *iisBuild) folderAccount(vdir string, create bool, mode, windows, user, pass string) {
	switch {
	case strings.EqualFold(b.in.get(mode, ""), windows):
		args := []string{"set", "vdir", vdir, "/userName:" + b.need(user)}
		if pw := b.in[pass]; pw != "" {
			args = append(args, "/password:"+pw)
			b.secrets = append(b.secrets, pw)
		}
		b.cmd(args...)
	case !create && b.in.given(mode):
		b.cmd("set", "vdir", vdir, "/userName:", "/password:")
	}
}

// website creates or updates the site WebsiteName, its bindings, app pool and authentication.
func (b *iisBuild) website() {
	in := b.in
	name := b.need("WebsiteName")
	pool := ""
	if in.is("CreateOrUpdateAppPoolForWebsite", false) {
		pool = b.need("AppPoolNameForWebsite")
		b.pool(pool, "ForWebsite")
	}
	var list string
	var extra []iisCmd
	if in.is("AddBinding", false) {
		var err error
		if list, extra, err = bindingCmds(name, b.need("Bindings")); err != nil && b.err == nil {
			b.err = err
		}
	}
	create := !b.exists("site", name)
	if create {
		args := []string{"add", "site", "/name:" + name, "/physicalPath:" + in.get("WebsitePhysicalPath", iisDefaultDir)}
		if list != "" {
			args = append(args, "/bindings:"+list)
		}
		b.cmd(args...)
	} else {
		if in.given("WebsitePhysicalPath") {
			b.cmd("set", "vdir", name+"/", "/physicalPath:"+in.get("WebsitePhysicalPath", ""))
		}
		if list != "" {
			b.cmd("set", "site", name, "/bindings:"+list) // the listed bindings replace the site's
		}
	}
	b.cmds = append(b.cmds, extra...)
	b.folderAccount(name+"/", create, "WebsitePhysicalPathAuth", "WebsiteWindowsAuth", "WebsiteAuthUserName", "WebsiteAuthUserPassword")
	if pool != "" {
		b.cmd("set", "app", name+"/", "/applicationPool:"+pool)
	}
	if in.is("ConfigureAuthenticationForWebsite", false) {
		for _, a := range [][3]string{{"anonymousAuthentication", "AnonymousAuthenticationForWebsite", "false"},
			{"basicAuthentication", "BasicAuthenticationForWebsite", "false"}, {"windowsAuthentication", "WindowsAuthenticationForWebsite", "true"}} {
			b.cmd("set", "config", name, "/section:system.webServer/security/authentication/"+a[0],
				"/enabled:"+strconv.FormatBool(in.is(a[1], a[2] == "true")), "/commit:apphost")
		}
	}
}

// application creates or updates an application under a site, and its app pool.
func (b *iisBuild) application() {
	in := b.in
	site, path := b.need("ParentWebsiteNameForApplication"), appPath(b.need("VirtualPathForApplication"))
	id := site + path
	pool := ""
	if in.is("CreateOrUpdateAppPoolForApplication", false) {
		pool = b.need("AppPoolNameForApplication")
		b.pool(pool, "ForApplication")
	}
	create := !b.exists("app", id)
	if create {
		b.cmd("add", "app", "/site.name:"+site, "/path:"+path, "/physicalPath:"+in.get("PhysicalPathForApplication", iisDefaultDir))
	} else if in.given("PhysicalPathForApplication") {
		b.cmd("set", "vdir", id+"/", "/physicalPath:"+in.get("PhysicalPathForApplication", ""))
	}
	b.folderAccount(id+"/", create, "ApplicationPhysicalPathAuth", "ApplicationWindowsAuth", "ApplicationAuthUserName", "ApplicationAuthUserPassword")
	if pool != "" {
		b.cmd("set", "app", id, "/applicationPool:"+pool)
	}
}

// iisBinding is one entry of the Bindings input.
type iisBinding struct {
	Protocol      string `json:"protocol"`
	IPAddress     string `json:"ipAddress"`
	Hostname      string `json:"hostname"`
	Port          any    `json:"port"`
	SSLThumbprint string `json:"sslThumbprint"`
	SNIFlag       any    `json:"sniFlag"`
}

// bindingCmds reads the Bindings input of site: the appcmd /bindings list, which replaces the
// site's bindings, and the commands that set each SNI flag and bind each certificate.
func bindingCmds(site, text string) (string, []iisCmd, error) {
	var v struct {
		Bindings []iisBinding `json:"bindings"`
	}
	if err := json.Unmarshal([]byte(text), &v); err != nil || len(v.Bindings) == 0 {
		return "", nil, fmt.Errorf("the input 'Bindings' is not a JSON object with a bindings list")
	}
	var list []string
	var cmds []iisCmd
	for _, bd := range v.Bindings {
		port := strings.TrimSpace(fmt.Sprint(bd.Port))
		if bd.Port == nil || port == "" || bd.Protocol == "" {
			return "", nil, fmt.Errorf("each entry of the input 'Bindings' needs a protocol and a port")
		}
		ip := strings.TrimSpace(bd.IPAddress)
		if ip == "" || strings.EqualFold(ip, "All Unassigned") {
			ip = "*"
		}
		info := ip + ":" + port + ":" + bd.Hostname
		list = append(list, bd.Protocol+"/"+info)
		sni := strings.EqualFold(fmt.Sprint(bd.SNIFlag), "true")
		if sni {
			cmds = append(cmds, iisCmd{argv: []string{"appcmd", "set", "site", site,
				"/bindings.[protocol='" + bd.Protocol + "',bindingInformation='" + info + "'].sslFlags:1"}})
		}
		if bd.SSLThumbprint != "" && strings.EqualFold(bd.Protocol, "https") {
			key := "ipport=" + strings.Replace(ip, "*", "0.0.0.0", 1) + ":" + port
			if sni {
				key = "hostnameport=" + bd.Hostname + ":" + port
			}
			cmds = append(cmds, iisCmd{argv: []string{"netsh", "http", "delete", "sslcert", key}, mayFail: true},
				iisCmd{argv: []string{"netsh", "http", "add", "sslcert", key, "certhash=" + bd.SSLThumbprint, "certstorename=MY", iisAppID}})
		}
	}
	return strings.Join(list, ","), cmds, nil
}

// deployActions is the order of IISSiteDeploy's work (R23). A zip is extracted into the temp
// folder before anything on the site changes; the transforms run on the deployed files.
func deployActions(zip, backup, offline, transform bool) []string {
	var a []string
	add := func(on bool, names ...string) {
		if on {
			a = append(a, names...)
		}
	}
	add(zip, "extract")
	add(backup, "backup")
	add(offline, "offline")
	add(true, "stopPool", "sync")
	add(transform, "transform")
	add(true, "startPool")
	add(offline, "online")
	return a
}

// deployXform is what IISSiteDeploy asks of the ConfigTransform engine, and whether it asks
// anything (R23). env is Environment.Name, empty outside a deployment job.
func deployXform(in iisIn, env string) (xformOpts, bool) {
	var o xformOpts
	if in.is("XmlTransformation", false) {
		o.rules = `-transform **\*.Release.config -xml **\*.config`
		if env != "" && !strings.EqualFold(env, "Release") {
			o.rules += "\n" + `-transform **\*.` + env + `.config -xml **\*.config`
		}
	}
	if in.is("XmlVariableSubstitution", false) {
		o.xmlFiles = "**\\*.config\n**\\parameters.xml"
	}
	o.jsonFiles = in.get("JSONFiles", "")
	return o, o.rules != "" || o.xmlFiles != "" || o.jsonFiles != ""
}

// syncDir makes dst hold the files of src (KTD12). A file whose size or modification time
// differs is copied with its time kept, so an unchanged file is skipped next time. With
// removeExtra, what src lacks is deleted, except app_offline.htm at the top. With keepAppData,
// the App_Data folder at the top is neither changed nor deleted. Folder links are not followed.
func syncDir(ctx context.Context, src, dst string, removeExtra, keepAppData bool) (copied, removed int, err error) {
	appData := func(rel string) bool {
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		return keepAppData && strings.EqualFold(first, "App_Data")
	}
	inSrc := map[string]bool{}
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == src {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if appData(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		inSrc[foldCase(rel)] = true
		target := filepath.Join(dst, rel)
		old, oldErr := os.Lstat(target)
		if d.IsDir() {
			if oldErr == nil && !old.IsDir() {
				if err := removeAll(target); err != nil {
					return err
				}
			}
			return os.MkdirAll(target, 0o755)
		}
		fi, err := os.Stat(p) // a file link copies its content
		if err != nil || fi.IsDir() {
			return err
		}
		if oldErr == nil {
			if old.Mode().IsRegular() && old.Size() == fi.Size() && old.ModTime().Equal(fi.ModTime()) {
				return nil
			}
			if old.IsDir() {
				if err := removeAll(target); err != nil {
					return err
				}
			}
		}
		if err := copyFile(ctx, p, target, fi, true); err != nil {
			return fmt.Errorf("copy %s: %w", rel, err)
		}
		copied++
		return nil
	})
	if err != nil || !removeExtra {
		return copied, 0, err
	}
	err = filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dst {
			return err
		}
		rel, err := filepath.Rel(dst, p)
		if err != nil {
			return err
		}
		if appData(rel) || inSrc[foldCase(rel)] || strings.EqualFold(rel, appOffline) {
			return nil
		}
		if err := removeAll(p); err != nil {
			return fmt.Errorf("delete %s: %w", rel, err)
		}
		removed++
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	return copied, removed, err
}

const (
	appOffline  = "app_offline.htm"
	backupStamp = "20060102-150405"
)

// offlinePage is app_offline.htm. It is padded past 512 bytes, below which some browsers show
// their own error page in its place.
var offlinePage = []byte("<!DOCTYPE html>\n<html><head><title>Updating</title></head>\n" +
	"<body><p>This application is being updated. Please try again in a moment.</p></body></html>\n" +
	"<!-- " + strings.Repeat("padding ", 60) + "-->\n")

// backupPrefix is the start of the backup names of a site, or of an application under it.
func backupPrefix(site, app string) string {
	if app = strings.Trim(app, "/"); app != "" {
		return site + "_" + strings.ReplaceAll(app, "/", "_")
	}
	return site
}

// backupName is <site>[_<app>]_<yyyyMMdd-HHmmss>.zip. The time is UTC, so the names sort in
// time order across a clock change.
func backupName(prefix string, t time.Time) string {
	return prefix + "_" + t.UTC().Format(backupStamp) + ".zip"
}

// zipFolder writes the files and folders under folder into the zip dst. Links are left out.
func zipFolder(ctx context.Context, folder, dst string) error {
	return writeAtomic(dst, func(w io.Writer) error {
		out := newArchiveOut(w, "zip")
		err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == folder || !d.IsDir() && !d.Type().IsRegular() {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(folder, p)
			if err != nil {
				return err
			}
			return out.add(ctx, p, filepath.ToSlash(rel), fi)
		})
		if err != nil {
			return err
		}
		return out.close()
	})
}

// pruneBackups deletes all but the keep newest backups named <prefix>_<stamp>.zip in dir, by
// the time in their names, and returns the deleted paths. Other files stay.
func pruneBackups(dir, prefix string, keep int) ([]string, error) {
	names, err := backups(dir, prefix)
	if err != nil {
		return nil, err
	}
	var gone []string
	for _, n := range names[:max(0, len(names)-keep)] {
		p := filepath.Join(dir, n)
		if err := os.Remove(p); err != nil {
			return gone, err
		}
		gone = append(gone, p)
	}
	return gone, nil
}

// backups returns the names of the backups named <prefix>_<stamp>.zip in dir, oldest first.
func backups(dir, prefix string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix+"_")
		stamp, zip := strings.CutSuffix(rest, ".zip")
		if _, err := time.Parse(backupStamp, stamp); ok && zip && err == nil && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// newestZip is p when it is a file, else the newest backup of prefix in the folder p, by the
// time in its name, so a folder that other sites or applications share gives only prefix's.
func newestZip(p, prefix string) (string, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return p, nil
	}
	names, err := backups(p, prefix)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", fmt.Errorf("the folder %s holds no backup named %s_<yyyyMMdd-HHmmss>.zip", p, prefix)
	}
	return filepath.Join(p, names[len(names)-1]), nil
}
