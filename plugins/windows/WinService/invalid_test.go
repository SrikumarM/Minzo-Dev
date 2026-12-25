// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Status is the only read; the opener, like OpenService, knows the service Spooler only,
// so a payload that is a valid name reaches it as data and fails as a service that does not exist.
func TestInvalidInputs(t *testing.T) {
	sp := func(k, v string) map[string]string { return map[string]string{"name": "Spooler", k: v} }
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "Spool\ner"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Spool\ter"}, "the input name"},
		{"name with a backslash", map[string]string{"name": `..\Spooler`}, "the input name"},
		{"name with a slash", map[string]string{"name": "/Spooler"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("s", 257)}, "the input name"},
		{"state unknown", sp("state", "pausing"), "the input state"},
		{"state yes", sp("state", "yes"), "the input state"},
		{"startMode boot", sp("startMode", "boot"), "the input startMode"},
		{"startMode automatic", sp("startMode", "automatic"), "the input startMode"},
		{"timeout word", sp("timeout", "abc"), "the input timeout"},
		{"timeout fraction", sp("timeout", "1.5"), "the input timeout"},
		{"timeout negative", sp("timeout", "-1"), "the input timeout"},
		{"timeout zero", sp("timeout", "0"), "the input timeout"},
		{"timeout overflow", sp("timeout", "99999999999999999999"), "the input timeout"},
		{"timeout above a day", sp("timeout", "9999999999"), "the input timeout"},
		{"displayName new line", sp("displayName", "a\nb"), "the input displayName"},
		{"displayName too long", sp("displayName", strings.Repeat("d", 257)), "the input displayName"},
		{"description NUL-like control", sp("description", "a\x01b"), "the input description"},
		{"path new line", sp("path", "C:\\a.exe\nC:\\b.exe"), "the input path"},
		{"path too long", sp("path", strings.Repeat("p", 2049)), "the input path"},
		{"loadOrderGroup tab", sp("loadOrderGroup", "a\tb"), "the input loadOrderGroup"},
		{"failureCommand new line", sp("failureCommand", "a\nb"), "the input failureCommand"},
		{"failureRebootMsg control", sp("failureRebootMsg", "a\x7fb"), "the input failureRebootMsg"},
		{"username with a slash", sp("username", "CORP/app"), "the input username"},
		{"username with a semicolon", sp("username", "app;echo INJECTED"), "the input username"},
		{"username with a quote", sp("username", `app"`), "the input username"},
		{"username with a pipe", sp("username", "a|b"), "the input username"},
		{"username new line", sp("username", "a\nb"), "the input username"},
		{"updatePassword unknown", sp("updatePassword", "never"), "the input updatePassword"},
		{"serviceType unknown", sp("serviceType", "kernel_driver"), "the input serviceType"},
		{"errorControl unknown", sp("errorControl", "fatal"), "the input errorControl"},
		{"sidInfo unknown", sp("sidInfo", "yes"), "the input sidInfo"},
		{"desktopInteract yes", sp("desktopInteract", "yes"), "the input desktopInteract"},
		{"forceDependentServices 1", sp("forceDependentServices", "1"), "the input forceDependentServices"},
		{"nonCrash word", sp("failureActionsOnNonCrashFailure", "on"), "the input failureActionsOnNonCrashFailure"},
		{"preShutdown word", sp("preShutdownTimeoutMs", "abc"), "the input preShutdownTimeoutMs"},
		{"preShutdown negative", sp("preShutdownTimeoutMs", "-1"), "the input preShutdownTimeoutMs"},
		{"preShutdown above uint32", sp("preShutdownTimeoutMs", "4294967296"), "the input preShutdownTimeoutMs"},
		{"reset period overflow", sp("failureResetPeriodSec", "99999999999999999999"), "the input failureResetPeriodSec"},
		{"reset period negative", sp("failureResetPeriodSec", "-5"), "the input failureResetPeriodSec"},
		{"dependencyAction unknown", sp("dependencyAction", "replace"), "the input dependencyAction"},
		{"dependency with a backslash", sp("dependencies", `..\x`), "the input dependencies"},
		{"dependency too long", sp("dependencies", strings.Repeat("d", 257)), "the input dependencies"},
		{"privilege unknown", sp("requiredPrivileges", "Backup"), "the input requiredPrivileges"},
		{"privilege injection", sp("requiredPrivileges", "SeBackupPrivilege;x"), "the input requiredPrivileges"},
		{"failure action unknown", sp("failureActions", "explode 10"), "the input failureActions"},
		{"failure action delay word", sp("failureActions", "restart soon"), "the input failureActions"},
		{"failure action delay negative", sp("failureActions", "restart -1"), "the input failureActions"},
		{"failure action delay above uint32", sp("failureActions", "restart 4294967296"), "the input failureActions"},
		{"failure action extra field", sp("failureActions", "restart 10 20"), "the input failureActions"},
		{"missing without path", map[string]string{"name": "MinzoTestSvc", "state": "stopped"}, "give the input path"},
		{"password for another account", map[string]string{"name": "Spooler", "username": "builder"}, "the input password is required"},
		{"interactive as another account", map[string]string{"name": "Spooler", "username": `NT AUTHORITY\LocalService`, "desktopInteract": "true"}, "the input desktopInteract"},
		{"run_command without command", sp("failureActions", "run_command 10"), "needs failureCommand"},
		{"create: reset period without actions", map[string]string{"name": "MinzoTestSvc", "path": `C:\x.exe`, "failureResetPeriodSec": "5"}, "the input failureResetPeriodSec"},
	}
	for _, p := range checktest.Injections {
		if !strings.ContainsAny(p, `\/`) {
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p, "state": "restarted", "startMode": "disabled"}, Want: "service " + p + " does not exist"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := fakeFor()
		err := run(r, f.open, f.create)
		return f.calls, err
	})
}

// fakeFor is the service the input name gives: only Spooler exists.
func fakeFor() *fake {
	if task.Input("name") == "Spooler" {
		return spooler()
	}
	return &fake{}
}

func FuzzInputs(f *testing.F) {
	f.Add("Spooler", "started", "auto", "", "", "", "", "")
	f.Add("MinzoTestSvc", "stopped", "manual", `"C:\minzo-plugin-test\svc.exe"`, "builder", "rpcss,+Group", "restart 1000\nreboot", "SeBackupPrivilege")
	f.Add("Spooler", "absent", "", "", "LocalSystem", "", "", "")
	f.Add("x;echo INJECTED", "paused", "delayed", "$(echo INJECTED)", "a|b", `..\x`, "explode", "Backup")
	f.Add("Spool\ner", "yes", "boot", "a\nb", "-x", "-x", "restart -1", "SeX;Privilege")
	f.Add("Spooler", "restarted", "disabled", "", "CORP\\gmsa$", "", "run_command 5", "")
	f.Fuzz(func(t *testing.T, name, state, startMode, path, username, deps, failureActions, privileges string) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "state": state, "startMode": startMode, "path": path, "username": username,
			"dependencies": deps, "failureActions": failureActions, "requiredPrivileges": privileges}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := fakeFor()
		r := &task.Run{}
		err := run(r, fk.open, fk.create)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
