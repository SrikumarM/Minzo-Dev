// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// config is the part of a service's settings the task reads and writes, with Windows' codes turned into
// the names the inputs use. Username is written as account() gives it.
type config struct {
	DisplayName, Description, Path, Username, LoadOrderGroup string
	ServiceType, ErrorControl, SidInfo                       string
	Dependencies, RequiredPrivileges                         []string
	DesktopInteract                                          bool
	PreShutdownTimeoutMs                                     uint32
	FailureActions                                           []action
	FailureResetPeriodSec                                    uint32
	FailureCommand, FailureRebootMsg                         string
	FailureNonCrash                                          bool
}

// action is one failure action: none, restart, reboot or run_command, after DelayMs milliseconds.
type action struct {
	Type    string
	DelayMs uint32
}

// service is one Windows service. Status reports running, stopped or paused once a pending change
// settles, and a start mode of auto, delayed, manual, disabled, boot or system. Start, Stop, Pause and
// Continue wait for the change to finish.
type service interface {
	Status() (state, startMode string, err error)
	Config() (config, error)
	SetStartMode(mode string) error
	// Set writes one setting, named as its input, from c; username also writes password.
	Set(setting string, c config, password string) error
	Start() error
	// Stop stops the running services that depend on this one first when dependents is true.
	Stop(dependents bool) error
	Pause() error
	Continue() error
	Delete() error
	Close()
}

// errNoService is what an opener returns when the service does not exist.
var errNoService = errors.New("no such service")

// opener opens a service by name, with the timeout every wait uses; readOnly asks for query rights only.
type opener func(name string, timeout time.Duration, readOnly bool) (service, error)

// creator installs a stopped service from the settings Windows takes at creation: path, display name,
// type, start mode, error control, load order group, dependencies and account.
type creator func(name string, c config, startMode, password string) error

type inputs struct {
	name, state, startMode, path, password, updatePassword string
	timeout                                                time.Duration
	force, resetGiven                                      bool
	edits                                                  []func(*config) // one per given setting
}

var (
	serviceTypes   = []string{"win32_own_process", "win32_share_process", "user_own_service", "user_share_service"}
	privilegeName  = regexp.MustCompile(`^Se[A-Za-z]{1,60}Privilege$`)
	actionTypes    = []string{"none", "restart", "reboot", "run_command"}
	badAccountChar = `/[]:|<>+=;?*,"`
)

func read() (in inputs, err error) {
	if in.name, err = task.Required("name"); err != nil {
		return in, err
	}
	if err := check.Line("name", in.name); err != nil {
		return in, err
	}
	if strings.ContainsAny(in.name, `\/`) || len(in.name) > 256 {
		return in, fmt.Errorf("the input name is %q; a service name has no \\ or / and at most 256 characters", in.name)
	}
	// The password is read exactly as given and masked before anything else is written.
	if in.password = os.Getenv("INPUT_PASSWORD"); in.password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(in.password))
	}
	if in.state, err = task.Choice("state", "started", "stopped", "restarted", "paused", "absent"); err != nil {
		return in, err
	}
	if in.startMode, err = task.Choice("startMode", "auto", "delayed", "manual", "disabled"); err != nil {
		return in, err
	}
	if in.updatePassword, err = task.Choice("updatePassword", "on_create", "always"); err != nil {
		return in, err
	}
	secs, err := task.Int("timeout", 60)
	if err != nil {
		return in, err
	}
	if secs < 1 || secs > 86400 {
		return in, fmt.Errorf("the input timeout is %d; it must be 1 second or more, and at most 86400 (a day)", secs)
	}
	in.timeout = time.Duration(secs) * time.Second
	if in.force, _, err = task.Bool("forceDependentServices"); err != nil {
		return in, err
	}
	edit := func(f func(*config)) { in.edits = append(in.edits, f) }

	for _, t := range []struct {
		input string
		max   int
		set   func(*config, string)
	}{
		{"displayName", 256, func(c *config, v string) { c.DisplayName = v }},
		{"description", 2048, func(c *config, v string) { c.Description = v }},
		{"path", 2048, func(c *config, v string) { c.Path = v }},
		{"loadOrderGroup", 256, func(c *config, v string) { c.LoadOrderGroup = v }},
		{"failureCommand", 2048, func(c *config, v string) { c.FailureCommand = v }},
		{"failureRebootMsg", 2048, func(c *config, v string) { c.FailureRebootMsg = v }},
		{"username", 256, func(c *config, v string) { c.Username = account(v) }},
	} {
		v := task.Input(t.input)
		if v == "" {
			continue
		}
		if err := check.Line(t.input, v); err != nil {
			return in, err
		}
		if len(v) > t.max {
			return in, fmt.Errorf("the input %s has %d characters; at most %d", t.input, len(v), t.max)
		}
		if t.input == "username" && strings.ContainsAny(v, badAccountChar) {
			return in, fmt.Errorf("the input username is %q; an account name has none of %s", v, badAccountChar)
		}
		if t.input == "path" {
			in.path = v
			if strings.Contains(v, " ") && !strings.HasPrefix(v, `"`) {
				task.Warning("the path " + v + " holds a space and is not in quotes, so Windows may run another program first; put the program's path in quotes")
			}
		}
		set := t.set
		edit(func(c *config) { set(c, v) })
	}

	for _, t := range []struct {
		input   string
		options []string
		set     func(*config, string)
	}{
		{"serviceType", serviceTypes, func(c *config, v string) { c.ServiceType = v }},
		{"errorControl", []string{"ignore", "normal", "severe", "critical"}, func(c *config, v string) { c.ErrorControl = v }},
		{"sidInfo", []string{"none", "unrestricted", "restricted"}, func(c *config, v string) { c.SidInfo = v }},
	} {
		v, err := task.Choice(t.input, t.options...)
		if err != nil {
			return in, err
		}
		if v != "" {
			set := t.set
			edit(func(c *config) { set(c, v) })
		}
	}

	for _, t := range []struct {
		input string
		set   func(*config, bool)
	}{
		{"desktopInteract", func(c *config, v bool) { c.DesktopInteract = v }},
		{"failureActionsOnNonCrashFailure", func(c *config, v bool) { c.FailureNonCrash = v }},
	} {
		v, given, err := task.Bool(t.input)
		if err != nil {
			return in, err
		}
		if given {
			set := t.set
			edit(func(c *config) { set(c, v) })
		}
	}

	for _, t := range []struct {
		input string
		set   func(*config, uint32)
	}{
		{"preShutdownTimeoutMs", func(c *config, v uint32) { c.PreShutdownTimeoutMs = v }},
		{"failureResetPeriodSec", func(c *config, v uint32) { c.FailureResetPeriodSec = v }},
	} {
		if task.Input(t.input) == "" {
			continue
		}
		v, err := task.Int(t.input, 0)
		if err != nil {
			return in, err
		}
		if v < 0 || v > math.MaxUint32 {
			return in, fmt.Errorf("the input %s is %d; it must be 0 or more, and at most %d", t.input, v, uint32(math.MaxUint32))
		}
		in.resetGiven = in.resetGiven || t.input == "failureResetPeriodSec"
		set := t.set
		edit(func(c *config) { set(c, uint32(v)) })
	}

	depAction, err := task.Choice("dependencyAction", "set", "add", "remove")
	if err != nil {
		return in, err
	}
	var deps []string
	for _, d := range task.List("dependencies") {
		if err := check.Line("dependencies", d); err != nil {
			return in, err
		}
		if strings.ContainsAny(d, `\/`) || len(d) > 256 {
			return in, fmt.Errorf("the input dependencies holds %q; a service or group name (a group starts with +) has no \\ or / and at most 256 characters", d)
		}
		if !has(deps, d) {
			deps = append(deps, d)
		}
	}
	if deps != nil {
		edit(func(c *config) { c.Dependencies = applyAction(c.Dependencies, deps, depAction) })
	}

	var privs []string
	for _, p := range task.List("requiredPrivileges") {
		if !privilegeName.MatchString(p) {
			return in, fmt.Errorf("the input requiredPrivileges holds %q; give privilege names such as SeBackupPrivilege", p)
		}
		if !has(privs, p) {
			privs = append(privs, p)
		}
	}
	if privs != nil {
		edit(func(c *config) { c.RequiredPrivileges = privs })
	}

	var actions []action
	for _, a := range task.List("failureActions") {
		f := strings.Fields(a)
		typ := strings.ToLower(f[0])
		var delay uint64
		var bad error
		if len(f) == 2 {
			delay, bad = strconv.ParseUint(f[1], 10, 32)
		}
		if len(f) > 2 || bad != nil || !slices.Contains(actionTypes, typ) {
			return in, fmt.Errorf("the input failureActions holds %q; write each action as a type (none, restart, reboot or run_command) and an optional delay in milliseconds, such as restart 60000", a)
		}
		actions = append(actions, action{typ, uint32(delay)})
	}
	if actions != nil {
		edit(func(c *config) { c.FailureActions = actions })
	}
	return in, nil
}

// has reports whether list holds s, without case.
func has(list []string, s string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

func applyAction(cur, names []string, action string) []string {
	switch action {
	case "add":
		out := slices.Clone(cur)
		for _, n := range names {
			if !has(out, n) {
				out = append(out, n)
			}
		}
		return out
	case "remove":
		return slices.DeleteFunc(slices.Clone(cur), func(x string) bool { return has(names, x) })
	}
	return names
}

// sameSet compares two lists as sets, without case.
func sameSet(a, b []string) bool {
	return !slices.ContainsFunc(a, func(x string) bool { return !has(b, x) }) && !slices.ContainsFunc(b, func(x string) bool { return !has(a, x) })
}

// account writes the built-in accounts the way the service manager reports them, and a bare name as a local account.
// shortcut: other accounts compare as text, so COMPUTER\user and .\user differ; compare SIDs if that bites.
func account(u string) string {
	switch strings.TrimPrefix(strings.ToLower(u), `nt authority\`) {
	case "localsystem", "local system", "system":
		return "LocalSystem"
	case "localservice", "local service":
		return `NT AUTHORITY\LocalService`
	case "networkservice", "network service":
		return `NT AUTHORITY\NetworkService`
	}
	if !strings.ContainsAny(u, `\@`) {
		return `.\` + u
	}
	return u
}

// noPassword reports an account Windows runs a service as without a password: built-in, managed (name$) or virtual.
func noPassword(u string) bool {
	return u == "LocalSystem" || strings.HasPrefix(u, `NT AUTHORITY\`) || strings.HasSuffix(u, "$") || strings.HasPrefix(strings.ToLower(u), `nt service\`)
}

// newConfig is what a service created by the task starts with, before the inputs are applied.
func newConfig(name, path string) config {
	return config{DisplayName: name, Path: path, Username: "LocalSystem", ServiceType: "win32_own_process", ErrorControl: "normal", SidInfo: "none"}
}

func merge(c config, edits []func(*config)) config {
	c.Dependencies, c.RequiredPrivileges, c.FailureActions = slices.Clone(c.Dependencies), slices.Clone(c.RequiredPrivileges), slices.Clone(c.FailureActions)
	for _, e := range edits {
		e(&c)
	}
	return c
}

// checkWanted refuses settings Windows would refuse, before anything changes.
func checkWanted(in inputs, cur, w config) error {
	switch {
	case w.DesktopInteract && (w.Username != "LocalSystem" || !strings.HasPrefix(w.ServiceType, "win32_")):
		return errors.New("the input desktopInteract needs a service of type win32_own_process or win32_share_process that runs as LocalSystem")
	case in.resetGiven && len(w.FailureActions) == 0:
		return errors.New("the input failureResetPeriodSec needs failureActions, here or already on the service")
	case w.FailureCommand == "" && slices.ContainsFunc(w.FailureActions, func(a action) bool { return a.Type == "run_command" }):
		return errors.New("the input failureActions holds run_command, which needs failureCommand")
	case !strings.EqualFold(cur.Username, w.Username) && !noPassword(w.Username) && in.password == "":
		return fmt.Errorf("the input password is required to run the service as %s", w.Username)
	}
	return nil
}

func run(r *task.Run, open opener, create creator) error {
	in, err := read()
	if err != nil {
		return err
	}
	s, err := open(in.name, in.timeout, r.CheckOnly)
	if err != nil && !errors.Is(err, errNoService) {
		return err
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	exists, created := err == nil, false
	if in.state == "absent" {
		return remove(r, s, exists, in)
	}
	if !exists {
		if in.path == "" {
			return fmt.Errorf("the service %s does not exist on this machine; give the input path to create it", in.name)
		}
		def := newConfig(in.name, in.path)
		w := merge(def, in.edits)
		if err := checkWanted(in, def, w); err != nil {
			return err
		}
		mode, pw := in.startMode, in.password
		if mode == "" {
			mode = "manual"
		}
		if noPassword(w.Username) {
			pw = ""
		}
		if err := r.Change(fmt.Sprintf("create the service %s running %s", in.name, in.path), func() error { return create(in.name, w, mode, pw) }); err != nil {
			return err
		}
		if r.CheckOnly {
			setOutputs(true, after("stopped", in.state), mode)
			return nil
		}
		if s, err = open(in.name, in.timeout, false); err != nil {
			return err
		}
		created = true
	}
	cur, mode, err := s.Status()
	if err != nil {
		return err
	}
	task.Log("Service %s: %s, start mode %s", in.name, cur, mode)

	if len(in.edits) > 0 || in.updatePassword == "always" && in.password != "" {
		c, err := s.Config()
		if err != nil {
			return err
		}
		if err := configure(r, s, in, c, created); err != nil {
			return err
		}
	}
	// The start mode goes first, so a service set to disabled is not started afterwards by accident.
	if in.startMode != "" && in.startMode != mode {
		if err := r.Change(fmt.Sprintf("set the start mode of %s to %s", in.name, in.startMode), func() error { return s.SetStartMode(in.startMode) }); err != nil {
			return err
		}
		mode = in.startMode
	}
	do := map[string]func() error{"start": s.Start, "stop": func() error { return s.Stop(in.force) }, "pause": s.Pause, "continue": s.Continue}
	for _, a := range actions(cur, in.state) {
		if err := r.Change(a+" "+in.name, do[a]); err != nil {
			return err
		}
	}
	setOutputs(true, after(cur, in.state), mode)
	return nil
}

// configure changes each setting that differs from c, the service's current settings.
func configure(r *task.Run, s service, in inputs, c config, created bool) error {
	w := merge(c, in.edits)
	if err := checkWanted(in, c, w); err != nil {
		return err
	}
	set := func(setting string, same bool, show string) error {
		if same {
			return nil
		}
		return r.Change(fmt.Sprintf("set %s of %s to %s", setting, in.name, show), func() error { return s.Set(setting, w, "") })
	}
	user := func() error {
		if !strings.EqualFold(c.Username, w.Username) {
			pw := in.password
			if noPassword(w.Username) {
				pw = ""
			}
			return r.Change(fmt.Sprintf("run %s as %s", in.name, w.Username), func() error { return s.Set("username", w, pw) })
		}
		if in.updatePassword == "always" && in.password != "" && !noPassword(w.Username) && !created {
			return r.Change(fmt.Sprintf("set the password of %s, which %s runs as", w.Username, in.name), func() error { return s.Set("username", w, in.password) })
		}
		return nil
	}
	// The type can only be interactive while the account is LocalSystem, so the account goes first when it will be.
	if w.DesktopInteract {
		if err := user(); err != nil {
			return err
		}
	}
	for _, t := range []struct {
		setting string
		same    bool
		show    string
	}{
		{"displayName", c.DisplayName == w.DisplayName, w.DisplayName},
		{"description", c.Description == w.Description, w.Description},
		{"path", strings.EqualFold(c.Path, w.Path), w.Path},
		{"serviceType", c.ServiceType == w.ServiceType, w.ServiceType},
		{"desktopInteract", c.DesktopInteract == w.DesktopInteract, strconv.FormatBool(w.DesktopInteract)},
		{"errorControl", c.ErrorControl == w.ErrorControl, w.ErrorControl},
		{"loadOrderGroup", strings.EqualFold(c.LoadOrderGroup, w.LoadOrderGroup), w.LoadOrderGroup},
		{"dependencies", sameSet(c.Dependencies, w.Dependencies), list(w.Dependencies)},
		{"sidInfo", c.SidInfo == w.SidInfo, w.SidInfo},
		{"requiredPrivileges", sameSet(c.RequiredPrivileges, w.RequiredPrivileges), list(w.RequiredPrivileges)},
		{"preShutdownTimeoutMs", c.PreShutdownTimeoutMs == w.PreShutdownTimeoutMs, fmt.Sprint(w.PreShutdownTimeoutMs)},
		{"failureActions", slices.Equal(c.FailureActions, w.FailureActions) && c.FailureResetPeriodSec == w.FailureResetPeriodSec,
			fmt.Sprintf("%s, reset after %d seconds", showActions(w.FailureActions), w.FailureResetPeriodSec)},
		{"failureCommand", c.FailureCommand == w.FailureCommand, w.FailureCommand},
		{"failureRebootMsg", c.FailureRebootMsg == w.FailureRebootMsg, w.FailureRebootMsg},
		{"failureActionsOnNonCrashFailure", c.FailureNonCrash == w.FailureNonCrash, strconv.FormatBool(w.FailureNonCrash)},
	} {
		if err := set(t.setting, t.same, t.show); err != nil {
			return err
		}
	}
	if !w.DesktopInteract {
		return user()
	}
	return nil
}

func showActions(as []action) string {
	var l []string
	for _, a := range as {
		l = append(l, fmt.Sprintf("%s %d", a.Type, a.DelayMs))
	}
	return list(l)
}

func list(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// remove stops the service when it runs and deletes it.
func remove(r *task.Run, s service, exists bool, in inputs) error {
	if !exists {
		task.Log("Service %s does not exist", in.name)
		setOutputs(false, "", "")
		return nil
	}
	cur, _, err := s.Status()
	if err != nil {
		return err
	}
	if cur != "stopped" {
		if err := r.Change("stop "+in.name, func() error { return s.Stop(in.force) }); err != nil {
			return err
		}
	}
	if err := r.Change("delete the service "+in.name, s.Delete); err != nil {
		return err
	}
	setOutputs(false, "", "")
	return nil
}

func setOutputs(exists bool, state, startMode string) {
	task.SetOutput("exists", strconv.FormatBool(exists))
	task.SetOutput("state", state)
	task.SetOutput("startMode", startMode)
}

// after is the state a service in cur is in once state is reached.
func after(cur, state string) string {
	switch state {
	case "started", "restarted":
		return "running"
	case "stopped", "paused":
		return state
	}
	return cur
}

// actions lists what brings a service from cur (running, stopped or paused) to want.
func actions(cur, want string) []string {
	switch {
	case want == "paused" && cur == "running":
		return []string{"pause"}
	case want == "paused" && cur == "stopped":
		return []string{"start", "pause"}
	case want == "started" && cur == "paused":
		return []string{"continue"}
	case want == "started" && cur == "stopped", want == "restarted" && cur == "stopped":
		return []string{"start"}
	case want == "stopped" && cur != "stopped":
		return []string{"stop"}
	case want == "restarted":
		return []string{"stop", "start"}
	}
	return nil
}
