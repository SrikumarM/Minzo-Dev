// SPDX-License-Identifier: Apache-2.0

//go:build windows

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// appcmdPath is IIS's appcmd.exe.
func appcmdPath() string {
	return filepath.Join(os.Getenv("windir"), "system32", "inetsrv", "appcmd.exe")
}

// iisExe is the program of an iisCmd's argv[0]: appcmd, or netsh or dism in system32.
func iisExe(name string) string {
	if name == "appcmd" {
		return appcmdPath()
	}
	return filepath.Join(os.Getenv("windir"), "system32", name+".exe")
}

func needIIS() error {
	if _, err := os.Stat(appcmdPath()); err != nil {
		return fmt.Errorf("IIS is not installed on this agent: %s is missing", appcmdPath())
	}
	return nil
}

// appcmdOut runs appcmd with args and returns its output, trimmed, and its exit code. The
// output is not logged.
func appcmdOut(s *stepRun, args ...string) (string, int, error) {
	var mu sync.Mutex
	var lines []string
	p, err := s.procs.start(append([]string{appcmdPath()}, args...), "", s.env, func(l string, _ bool) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, l)
	}, s.lineLimit)
	if err != nil {
		return "", 0, err
	}
	r := s.wait(p)
	switch {
	case r.err != nil:
		return "", 0, r.err
	case r.stopped:
		return "", 0, errors.New("appcmd was stopped")
	}
	mu.Lock()
	defer mu.Unlock()
	return strings.TrimSpace(strings.Join(lines, "\n")), r.exitCode, nil
}

// iisHas reports whether IIS has the object id of the appcmd kind: list exits non-zero for none.
func iisHas(s *stepRun, kind, id string) (bool, error) {
	_, code, err := appcmdOut(s, "list", kind, id)
	return code == 0, err
}

func iisNoun(kind string) string {
	if kind == "apppool" {
		return "app pool"
	}
	return "IIS " + kind
}

// runIISCmd runs c, its line logged through the masker. A command with a state to reach is
// skipped when the object is in that state already, and otherwise waits for it.
func runIISCmd(s *stepRun, c iisCmd) error {
	if w := c.wait; w != nil {
		state, code, err := appcmdOut(s, "list", w.kind, w.id, "/text:state")
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("the %s '%s' does not exist", iisNoun(w.kind), w.id)
		}
		if strings.EqualFold(state, w.state) {
			s.log(fmt.Sprintf("The %s '%s' is %s already", iisNoun(w.kind), w.id, state))
			return nil
		}
	}
	s.command(c.argv)
	r, err := s.exec(append([]string{iisExe(c.argv[0])}, c.argv[1:]...), "", s.env)
	switch {
	case err != nil:
		return err
	case r.stopped:
		return fmt.Errorf("%s was stopped", c.argv[0])
	case r.exitCode != 0 && c.mayFail:
		s.log(fmt.Sprintf("%s exited with code %d, which the task allows", c.argv[0], r.exitCode))
	case r.exitCode != 0:
		return fmt.Errorf("%s %s exited with code %d", c.argv[0], strings.Join(c.argv[1:min(3, len(c.argv))], " "), r.exitCode)
	}
	if c.wait != nil {
		return waitState(s, *c.wait)
	}
	return nil
}

// waitState polls the state of the site or app pool until it is w.state, for up to w.limit.
func waitState(s *stepRun, w iisWait) error {
	deadline := time.Now().Add(w.limit)
	for {
		state, _, err := appcmdOut(s, "list", w.kind, w.id, "/text:state")
		if err != nil {
			return err
		}
		if strings.EqualFold(state, w.state) {
			s.log(fmt.Sprintf("The %s '%s' is %s", iisNoun(w.kind), w.id, state))
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the %s '%s' is %s, not %s, after %s", iisNoun(w.kind), w.id, state, w.state, w.limit)
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

var percentVar = regexp.MustCompile(`%([^%]+)%`)

// expandPercent expands the %NAME% environment variables IIS allows in a physical path.
func expandPercent(p string) string {
	return percentVar.ReplaceAllStringFunc(p, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
}

// iisTarget is the folder and app pool of the site, or of the application app under it. A
// missing site or application is an error.
func iisTarget(s *stepRun, site, app string) (folder, pool string, err error) {
	if site == "" {
		return "", "", errors.New("the site name is empty")
	}
	ok, err := iisHas(s, "site", site)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", fmt.Errorf("the IIS site '%s' does not exist", site)
	}
	appID := site + app
	if app == "" {
		appID = site + "/"
	}
	pool, code, err := appcmdOut(s, "list", "app", appID, "/text:applicationPool")
	if err != nil {
		return "", "", err
	}
	if code != 0 {
		return "", "", fmt.Errorf("the application '%s' does not exist in the IIS site '%s'", app, site)
	}
	folder, code, err = appcmdOut(s, "list", "vdir", site+app+"/", "/text:physicalPath")
	if err != nil {
		return "", "", err
	}
	if code != 0 || folder == "" || pool == "" {
		return "", "", fmt.Errorf("IIS gives no folder or app pool for '%s'", appID)
	}
	return expandPercent(folder), pool, nil
}

// runIISSiteDeploy deploys a zip or a folder into a site or application (R23, KTD12).
func runIISSiteDeploy(ctx context.Context, s *stepRun) (string, error) {
	if err := needIIS(); err != nil {
		return "", err
	}
	in := iisIn(s.inputs)
	site, app := in.get("WebSiteName", ""), appPath(in.get("VirtualApplication", ""))
	retain, err := wholeInput(s, "retainBackups", 5)
	if err != nil {
		return "", err
	}
	if retain < 1 {
		return "", errors.New("the input 'retainBackups' is 0: use 1 or more")
	}
	pkgs, err := globFind(s.workDir, inputOr(s, "Package", `$(System.DefaultWorkingDirectory)\**\*.zip`), true, true)
	if err != nil {
		return "", err
	}
	if len(pkgs) != 1 {
		return "", fmt.Errorf("'Package' matches %d items: it must match exactly one zip file or folder", len(pkgs))
	}
	pkg := pkgs[0]
	fi, err := os.Stat(pkg)
	if err != nil {
		return "", err
	}
	isZip := false
	if !fi.IsDir() {
		f, err := os.Open(pkg)
		if err != nil {
			return "", err
		}
		kind, err := sniffArchive(f)
		f.Close()
		if err != nil {
			return "", err
		}
		if kind != "zip" {
			return "", fmt.Errorf("the package %s is neither a folder nor a zip file", pkg)
		}
		isZip = true
	}
	// Before anything changes: a missing site or application fails here (R23).
	folder, pool, err := iisTarget(s, site, app)
	if err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Deploying %s into %s (app pool '%s')", pkg, folder, pool))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	backupDir := ""
	if v := in.get("backupPath", ""); v != "" {
		backupDir = s.underWorkDir(v)
	}
	env, _ := s.j.vars.get("Environment.Name")
	xo, transform := deployXform(in, env)
	s.setOutput("backupFile", "")
	s.setOutput("changed", "false") // set by the file sync and the transforms, not the backup or app_offline.htm
	src := pkg
	for _, a := range deployActions(isZip, backupDir != "", in.is("TakeAppOfflineFlag", false), transform) {
		switch a {
		case "extract":
			tmp, err := os.MkdirTemp(s.temp, "iis-*")
			if err != nil {
				return "", err
			}
			defer os.RemoveAll(tmp)
			root, err := os.OpenRoot(tmp)
			if err != nil {
				return "", err
			}
			_, err = extractInto(ctx, s, pkg, root, true)
			root.Close()
			if err != nil {
				return "", fmt.Errorf("extract %s: %w", pkg, err)
			}
			src = tmp
		case "backup":
			prefix := backupPrefix(site, app)
			file := filepath.Join(backupDir, backupName(prefix, time.Now()))
			if err := zipFolder(ctx, folder, file); err != nil {
				return "", fmt.Errorf("back up %s: %w", folder, err)
			}
			s.log("Backed up " + folder + " to " + file)
			s.setOutput("backupFile", file)
			gone, err := pruneBackups(backupDir, prefix, retain)
			for _, g := range gone {
				s.log("Deleted the old backup " + g)
			}
			if err != nil {
				return "", err
			}
		case "offline":
			if err := os.WriteFile(filepath.Join(folder, appOffline), offlinePage, 0o644); err != nil {
				return "", err
			}
			s.log("Took the application offline with " + appOffline)
		case "stopPool":
			if err := runIISCmd(s, stateCmd("stop", "apppool", pool, iisPoolWait)); err != nil {
				return "", err
			}
		case "sync":
			copied, removed, err := syncDir(ctx, src, folder, in.is("RemoveAdditionalFilesFlag", false), in.is("ExcludeFilesFromAppDataFlag", false))
			if err != nil {
				return "", err
			}
			s.log(fmt.Sprintf("Copied %d files and deleted %d items in %s", copied, removed, folder))
			if copied+removed > 0 {
				s.setOutput("changed", "true")
			}
		case "transform":
			changed, err := transformFolder(s, folder, xo)
			if err != nil {
				return "", err
			}
			if changed {
				s.setOutput("changed", "true")
			}
		case "startPool":
			if err := runIISCmd(s, stateCmd("start", "apppool", pool, iisPoolWait)); err != nil {
				return "", err
			}
		case "online":
			if err := os.Remove(filepath.Join(folder, appOffline)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			s.log("Removed " + appOffline)
		}
	}
	return protocol.Succeeded, nil
}

// runIISSiteManage creates, updates, starts, stops and recycles IIS objects, or restores a site
// from an IISSiteDeploy backup, then runs AppCmdCommands (R24, KTD12).
func runIISSiteManage(ctx context.Context, s *stepRun) (string, error) {
	in := iisIn(s.inputs)
	if in.is("EnableIIS", false) {
		if err := enableIIS(s); err != nil {
			return "", err
		}
	}
	if err := needIIS(); err != nil {
		return "", err
	}
	var qerr error
	cmds, secrets, err := iisManageCmds(in, func(kind, id string) bool {
		ok, err := iisHas(s, kind, id)
		if qerr == nil {
			qerr = err
		}
		return ok
	})
	s.m.Add(secrets...) // before any command line reaches the log
	if err == nil {
		err = qerr
	}
	if err != nil {
		return "", err
	}
	if in.pick("IISDeploymentType", "IISWebsite", "IISWebsite") == "IISWebsite" &&
		in.pick("ActionIISWebsite", "CreateOrUpdateWebsite", "RestoreBackup") == "RestoreBackup" {
		if err := restoreBackup(ctx, s, in.get("StartStopWebsiteName", ""), s.underWorkDir(in.get("backupPath", ""))); err != nil {
			return "", err
		}
	}
	for _, c := range cmds {
		if err := runIISCmd(s, c); err != nil {
			return "", err
		}
	}
	return protocol.Succeeded, nil
}

// restoreBackup puts the backup zip, or the newest zip in the folder backup, back as the files
// of site, with its app pool stopped. The zip is extracted before the site changes.
func restoreBackup(ctx context.Context, s *stepRun, site, backup string) error {
	folder, pool, err := iisTarget(s, site, "")
	if err != nil {
		return err
	}
	file, err := newestZip(backup, backupPrefix(site, ""))
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.temp, "iis-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	_, err = extractInto(ctx, s, file, root, true)
	root.Close()
	if err != nil {
		return fmt.Errorf("extract %s: %w", file, err)
	}
	if err := runIISCmd(s, stateCmd("stop", "apppool", pool, iisManageWait)); err != nil {
		return err
	}
	if _, _, err := syncDir(ctx, tmp, folder, true, false); err != nil {
		return err
	}
	// syncDir keeps app_offline.htm, which a failed deployment can leave behind.
	if _, err := os.Stat(filepath.Join(tmp, appOffline)); errors.Is(err, os.ErrNotExist) {
		if err := os.Remove(filepath.Join(folder, appOffline)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.log("Restored " + file + " into " + folder)
	return runIISCmd(s, stateCmd("start", "apppool", pool, iisManageWait))
}

// enableIIS installs the IIS role and its management console when appcmd is missing. Exit code
// 3010 means Windows wants a restart, which the task leaves to the operator.
func enableIIS(s *stepRun) error {
	if needIIS() == nil {
		s.log("IIS is installed")
		return nil
	}
	argv := []string{iisExe("dism"), "/Online", "/Enable-Feature", "/FeatureName:IIS-WebServerRole", "/FeatureName:IIS-WebServer",
		"/FeatureName:IIS-ManagementConsole", "/All", "/NoRestart"}
	s.log("Installing IIS: " + strings.Join(argv, " "))
	r, err := s.exec(argv, "", s.env)
	switch {
	case err != nil:
		return err
	case r.stopped:
		return errors.New("dism was stopped")
	case r.exitCode == 3010:
		s.warn("IIS was installed, and Windows asks for a restart to finish")
	case r.exitCode != 0:
		return fmt.Errorf("installing IIS failed: dism exited with code %d", r.exitCode)
	}
	return nil
}
