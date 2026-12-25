// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// action is a program a task runs. Type is 0 for that; Task Scheduler numbers its other actions 5 to 7.
type action struct {
	Type                                 int `json:",omitempty"`
	Command, Arguments, WorkingDirectory string
}

// trigger is when a task runs, with Task Scheduler's own property names: they are read back and
// written as they are. Type is Task Scheduler's trigger type; DaysOfWeek has Sunday 1 up to Saturday 64,
// DaysOfMonth day n as bit n-1, WeeksOfMonth week n as bit n-1, MonthsOfYear January 1 up to December 2048.
type trigger struct {
	timeOnly bool // from the trigger input: compare the time of day, not the day a daily or weekly trigger began

	Type                                                                             int
	Enabled                                                                          bool
	StartBoundary, EndBoundary, ExecutionTimeLimit, Delay, RandomDelay, Subscription string      `json:",omitempty"`
	DaysInterval, WeeksInterval, DaysOfWeek, WeeksOfMonth, DaysOfMonth, MonthsOfYear int         `json:",omitempty"`
	RunOnLastWeekOfMonth, RunOnLastDayOfMonth                                        bool        `json:",omitempty"`
	UserId                                                                           string      `json:",omitempty"`
	StateChange                                                                      int         `json:",omitempty"`
	Repetition                                                                       *repetition `json:",omitempty"`
}

type repetition struct {
	Interval, Duration string `json:",omitempty"`
	StopAtDurationEnd  bool
}

// current is a task as the scheduler reports it: its principal's account or group, logon type and run
// level as Task Scheduler numbers them, its actions and triggers, and its Settings and RegistrationInfo
// properties by name.
type current struct {
	User, Group, DisplayName string
	LogonType, RunLevel      int
	Actions                  []action
	Triggers                 []trigger
	Settings, Info           map[string]any
}

// change holds the parts of a task to write; a nil or empty part keeps what the task has. Settings and
// Info hold Settings and RegistrationInfo properties by name; the names come from the tables below only.
type change struct {
	Actions     []action       `json:",omitempty"`
	Triggers    *[]trigger     `json:",omitempty"`
	User        string         `json:",omitempty"`
	LogonType   int            `json:",omitempty"`
	Group       string         `json:",omitempty"`
	DisplayName *string        `json:",omitempty"`
	RunLevel    *int           `json:",omitempty"`
	Settings    map[string]any `json:",omitempty"`
	Info        map[string]any `json:",omitempty"`

	merge          bool // the action is from the command input: its empty arguments and folder keep the task's own
	updatePassword bool
}

// scheduler is the machine's Task Scheduler. Folders are written as it does, \ or \Minzo, without a
// trailing backslash. Get returns nil for a task that does not exist. Save registers the task, a new
// one when create is set, with the parts of c applied to its definition.
type scheduler interface {
	Get(folder, name string) (*current, error)
	Save(folder, name string, create bool, c change, password string) error
	Remove(folder, name string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

const (
	logonPassword       = 1
	logonGroup          = 4
	logonServiceAccount = 5
	layout              = "2006-01-02T15:04:05"
)

// logonTypes are Task Scheduler's logon types by input name, in its order.
var logonTypes = []string{"none", "password", "s4u", "interactive_token", "group", "service_account", "interactive_token_or_password"}

// option is a Settings or RegistrationInfo property set from one input. kind is b for a boolean,
// i for a whole number from lo to hi, d for a duration, t for a date and time, s for one line of text.
type option struct {
	input, key string
	kind       byte
	lo, hi     int
}

var settingOptions = []option{
	{"allowDemandStart", "AllowDemandStart", 'b', 0, 0},
	{"allowHardTerminate", "AllowHardTerminate", 'b', 0, 0},
	{"compatibility", "Compatibility", 'i', 0, 6},
	{"deleteExpiredTaskAfter", "DeleteExpiredTaskAfter", 'd', 0, 0},
	{"disallowStartIfOnBatteries", "DisallowStartIfOnBatteries", 'b', 0, 0},
	{"enabled", "Enabled", 'b', 0, 0},
	{"executionTimeLimit", "ExecutionTimeLimit", 'd', 0, 0},
	{"hidden", "Hidden", 'b', 0, 0},
	{"multipleInstances", "MultipleInstances", 'i', 0, 3},
	{"priority", "Priority", 'i', 0, 10},
	{"restartCount", "RestartCount", 'i', 0, 999},
	{"restartInterval", "RestartInterval", 'd', 0, 0},
	{"runOnlyIfIdle", "RunOnlyIfIdle", 'b', 0, 0},
	{"runOnlyIfNetworkAvailable", "RunOnlyIfNetworkAvailable", 'b', 0, 0},
	{"startWhenAvailable", "StartWhenAvailable", 'b', 0, 0},
	{"stopIfGoingOnBatteries", "StopIfGoingOnBatteries", 'b', 0, 0},
	{"wakeToRun", "WakeToRun", 'b', 0, 0},
}

var infoOptions = []option{
	{"author", "Author", 's', 0, 0},
	{"date", "Date", 't', 0, 0},
	{"description", "Description", 's', 0, 0},
	{"source", "Source", 's', 0, 0},
	{"version", "Version", 's', 0, 0},
}

// builtins maps the ways of writing the service accounts to the name this task registers them with.
var builtins = map[string]string{
	"SYSTEM": "SYSTEM", "LOCALSYSTEM": "SYSTEM", "S-1-5-18": "SYSTEM",
	"LOCAL SERVICE": `NT AUTHORITY\LOCAL SERVICE`, "LOCALSERVICE": `NT AUTHORITY\LOCAL SERVICE`, "S-1-5-19": `NT AUTHORITY\LOCAL SERVICE`,
	"NETWORK SERVICE": `NT AUTHORITY\NETWORK SERVICE`, "NETWORKSERVICE": `NT AUTHORITY\NETWORK SERVICE`, "S-1-5-20": `NT AUTHORITY\NETWORK SERVICE`,
}

func builtin(user string) string {
	return builtins[strings.TrimPrefix(strings.ToUpper(user), `NT AUTHORITY\`)]
}

func run(r *task.Run, s scheduler) error {
	// The password is read exactly as given and masked before anything else is written.
	password := os.Getenv("INPUT_PASSWORD")
	if password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(password))
	}
	name, folder, state, want, err := read(password)
	if err != nil {
		return err
	}
	path := folder + name
	at := strings.TrimSuffix(folder, `\`)
	if at == "" {
		at = `\`
	}
	cur, err := s.Get(at, name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if cur == nil {
			task.Log("The task %s does not exist", path)
			return nil
		}
		return ready.Change(r, "delete the task "+path, s.Ready, func() error { return s.Remove(at, name) })
	}
	if err := refused(want, cur); err != nil {
		return err
	}
	if cur == nil {
		if want.Actions == nil {
			return fmt.Errorf("the task %s does not exist and creating it needs the input command or actions", path)
		}
		task.Log("The task %s does not exist", path)
		if want.User == "" && want.Group == "" {
			want.User, want.LogonType = "SYSTEM", logonServiceAccount
		}
		if want.RunLevel == nil {
			want.RunLevel = new(0)
		}
		if want.Settings == nil {
			want.Settings = map[string]any{}
		}
		if _, set := want.Settings["Enabled"]; !set {
			want.Settings["Enabled"] = true
		}
		what := fmt.Sprintf("create the task %s running %s as %s", path, commands(want.Actions), orNone(want.User+want.Group))
		if want.Triggers != nil && len(*want.Triggers) > 0 {
			what += ", " + triggersText(*want.Triggers)
		}
		return ready.Change(r, what, s.Ready, func() error { return s.Save(at, name, true, want, password) })
	}
	tidy(cur)
	task.Log("The task %s: %s", path, cur)
	c, what := diff(want, cur)
	if len(what) == 0 {
		return nil
	}
	return ready.Change(r, fmt.Sprintf("set %s on the task %s", strings.Join(what, ", "), path), s.Ready,
		func() error { return s.Save(at, name, false, c, password) })
}

// read checks every input, also for state absent, so a mistyped input fails the step before anything is read.
func read(password string) (name, folder, state string, want change, err error) {
	if name, err = task.Required("name"); err != nil {
		return
	}
	if err = checkName("name", name, name); err != nil {
		return
	}
	if folder = task.Input("folder"); folder == "" {
		folder = `\`
	}
	if err = checkFolder(folder); err != nil {
		return
	}
	if state, err = task.Choice("state", "present", "absent"); err != nil {
		return
	}
	if state == "" {
		state = "present"
	}
	if err = readActionInputs(&want); err != nil {
		return
	}
	if err = readTriggerInputs(&want); err != nil {
		return
	}
	if err = readPrincipal(password, &want); err != nil {
		return
	}
	level, err := task.Choice("runLevel", "limited", "highest")
	if err != nil {
		return
	}
	if level != "" {
		want.RunLevel = new(map[string]int{"limited": 0, "highest": 1}[level])
	}
	if want.Settings, err = readOptions(settingOptions); err != nil {
		return
	}
	want.Info, err = readOptions(infoOptions)
	return
}

func readActionInputs(want *change) error {
	a, err := readAction()
	if err != nil {
		return err
	}
	if want.Actions, err = readActions(); err != nil {
		return err
	}
	if a != nil {
		if want.Actions != nil {
			return errors.New("the inputs command and actions cannot both be set; put the program in actions")
		}
		want.Actions, want.merge = []action{*a}, true
	}
	return nil
}

func readTriggerInputs(want *change) error {
	t, err := readSimpleTrigger()
	if err != nil {
		return err
	}
	if want.Triggers, err = readTriggers(); err != nil {
		return err
	}
	if t != nil {
		if want.Triggers != nil {
			return errors.New("the inputs trigger and triggers cannot both be set; put the trigger in triggers")
		}
		want.Triggers = &[]trigger{*t}
	}
	return nil
}

// readOptions reads the inputs of a table into properties by name; an empty input is left out.
func readOptions(opts []option) (map[string]any, error) {
	m := map[string]any{}
	for _, o := range opts {
		v := task.Input(o.input)
		if v == "" {
			continue
		}
		switch o.kind {
		case 'b':
			b, _, err := task.Bool(o.input)
			if err != nil {
				return nil, err
			}
			m[o.key] = b
		case 'i':
			n, err := strconv.Atoi(v)
			if err != nil || n < o.lo || n > o.hi {
				return nil, fmt.Errorf("the input %s is %q, not a whole number from %d to %d", o.input, v, o.lo, o.hi)
			}
			m[o.key] = n
		case 'd':
			d, ok := parseDuration(v)
			if !ok {
				return nil, fmt.Errorf("the input %s is %q, not a duration such as PT5M, PT1H30M or P1D", o.input, v)
			}
			if o.key == "RestartInterval" && (d.approx() < 60 || d.approx() > 31*86400) {
				return nil, fmt.Errorf("the input restartInterval is %q; it must be from 1 minute (PT1M) to 31 days (P31D)", v)
			}
			m[o.key] = strings.ToUpper(v)
		case 't':
			if err := check.Line(o.input, v); err != nil {
				return nil, err
			}
			if !isDateTime(v) {
				return nil, fmt.Errorf("the input %s is %q, not a date and time such as 2027-01-31T03:30:00", o.input, v)
			}
			m[o.key] = v
		default:
			if err := check.Line(o.input, v); err != nil {
				return nil, err
			}
			m[o.key] = v
		}
	}
	return m, nil
}

// refused fails on settings Task Scheduler would refuse to register, before anything changes.
func refused(want change, cur *current) error {
	var have map[string]any
	var trigs []trigger
	if cur != nil {
		have, trigs = cur.Settings, cur.Triggers
	}
	if want.Triggers != nil {
		trigs = *want.Triggers
	}
	if d, _ := want.Settings["DeleteExpiredTaskAfter"].(string); d != "" && !slices.ContainsFunc(trigs, func(t trigger) bool { return t.EndBoundary != "" }) {
		return errors.New("the input deleteExpiredTaskAfter needs a trigger with an endBoundary; without one the task never expires")
	}
	_, count := want.Settings["RestartCount"]
	_, interval := want.Settings["RestartInterval"]
	get := func(k string) any {
		if v, ok := want.Settings[k]; ok {
			return v
		}
		return have[k]
	}
	n, _ := strconv.Atoi(fmt.Sprint(get("RestartCount")))
	if iv, _ := get("RestartInterval").(string); (count || interval) && n > 0 && iv == "" {
		return errors.New("the input restartCount needs the input restartInterval, the time to wait between restarts")
	}
	return nil
}

// checkName fails when seg, a task name or a folder name of input, is a name Task Scheduler would refuse
// or that starts with a dash; v is the whole value, for the message.
func checkName(input, seg, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	device := slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base) ||
		len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9'
	if seg == "" || strings.ContainsAny(seg, `\/:*?"<>|`) || strings.HasPrefix(seg, "-") || strings.TrimRight(seg, ". ") != seg ||
		strings.TrimLeft(seg, " ") != seg || len(seg) > 200 || device {
		return fmt.Errorf(`the input %s is %q; a name cannot be empty, hold \ / : * ? " < > |, start with a dash or a space, end with a dot or a space, be a device name such as CON, or be longer than 200 characters`, input, v)
	}
	return nil
}

func checkFolder(f string) error {
	if !strings.HasPrefix(f, `\`) || !strings.HasSuffix(f, `\`) {
		return fmt.Errorf(`the input folder is %q; it must start and end with a backslash, such as \ or \Minzo\`, f)
	}
	if f == `\` {
		return nil
	}
	for _, seg := range strings.Split(f[1:len(f)-1], `\`) {
		if err := checkName("folder", seg, f); err != nil {
			return err
		}
	}
	return nil
}

// checkPath fails when p is not a plain absolute path on a drive, such as C:\Tools\app.exe. It does not use
// filepath, so the checks are the same when the tests run on Linux.
func checkPath(input, p string, file bool) error {
	bad := func(why string) error { return fmt.Errorf("the input %s is %q; %s", input, p, why) }
	if err := check.Line(input, p); err != nil {
		return err
	}
	if len(p) < 3 || !('A' <= p[0]&^0x20 && p[0]&^0x20 <= 'Z') || p[1] != ':' || p[2] != '\\' && p[2] != '/' {
		return bad(`give a full path on a drive, such as C:\Tools\app.exe`)
	}
	segs := strings.FieldsFunc(p[3:], func(r rune) bool { return r == '\\' || r == '/' })
	if file && (len(segs) == 0 || strings.ContainsAny(p[len(p)-1:], `\/`)) {
		return bad("it names a folder, not a program")
	}
	for _, seg := range segs {
		if seg == "." || seg == ".." || strings.ContainsAny(seg, `<>:"|?*`) {
			return bad(`it cannot hold . or .. names or one of < > : " | ? *`)
		}
	}
	return nil
}

func readAction() (*action, error) {
	a := &action{Command: task.Input("command"), Arguments: task.Input("arguments"), WorkingDirectory: task.Input("workingDirectory")}
	if a.Command == "" {
		for _, in := range []string{"arguments", "workingDirectory"} {
			if task.Input(in) != "" {
				return nil, fmt.Errorf("the input %s needs the input command", in)
			}
		}
		return nil, nil
	}
	if err := checkPath("command", a.Command, true); err != nil {
		return nil, err
	}
	if err := check.Line("arguments", a.Arguments); err != nil {
		return nil, err
	}
	if a.WorkingDirectory != "" {
		if err := checkPath("workingDirectory", a.WorkingDirectory, false); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// readSimpleTrigger reads the one trigger the trigger input describes, or nil when it is empty.
func readSimpleTrigger() (*trigger, error) {
	kind, err := task.Choice("trigger", "once", "daily", "weekly", "startup", "logon")
	if err != nil {
		return nil, err
	}
	needs := map[string][]string{"once": {"startTime", "startDate"}, "daily": {"startTime"}, "weekly": {"startTime", "daysOfWeek"}}[kind]
	for _, in := range []string{"startTime", "startDate", "daysOfWeek"} {
		given, need := task.Input(in) != "", slices.Contains(needs, in)
		switch {
		case need && !given:
			return nil, fmt.Errorf("the input %s is required for the trigger %s", in, kind)
		case given && kind == "":
			return nil, fmt.Errorf("the input %s needs the input trigger", in)
		case given && !need:
			return nil, fmt.Errorf("the input %s does not apply to the trigger %s", in, kind)
		}
	}
	if kind == "" {
		return nil, nil
	}
	t := &trigger{Type: map[string]int{"once": 1, "daily": 2, "weekly": 3, "startup": 8, "logon": 9}[kind], Enabled: true}
	if len(needs) == 0 {
		return t, nil
	}
	clock := task.Input("startTime")
	if _, err := time.Parse("15:04", clock); err != nil || len(clock) != 5 {
		return nil, fmt.Errorf("the input startTime is %q, not a time as HH:mm such as 03:30", clock)
	}
	day := time.Now().Format("2006-01-02")
	if kind == "once" {
		day = task.Input("startDate")
		if _, err := time.Parse("2006-01-02", day); err != nil || len(day) != 10 {
			return nil, fmt.Errorf("the input startDate is %q, not a date as yyyy-MM-dd such as 2027-01-31", day)
		}
	} else {
		t.timeOnly = true
	}
	t.StartBoundary = day + "T" + clock + ":00"
	switch kind {
	case "daily":
		t.DaysInterval = 1
	case "weekly":
		t.WeeksInterval = 1
	}
	for _, d := range task.List("daysOfWeek") {
		bit := dayBit(d)
		if bit == 0 {
			return nil, fmt.Errorf("the input daysOfWeek holds %q, not a day from Monday to Sunday", d)
		}
		t.DaysOfWeek |= bit
	}
	return t, nil
}

// validAccount reports an account written as name or DOMAIN\name, of letters, digits, spaces and . _ - $.
func validAccount(u string) bool {
	domain, account, found := strings.Cut(u, `\`)
	if !found {
		domain, account = ".", u
	}
	valid := func(p string) bool {
		return !strings.HasPrefix(p, "-") && strings.Trim(p, ". ") != "" && len(p) <= 64 && !strings.ContainsFunc(p, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-$", r)
		})
	}
	return (domain == "." || valid(domain)) && valid(account)
}

// readPrincipal reads who the task runs as: an account and its logon type, or a group, or "" to keep the task's own.
func readPrincipal(password string, want *change) error {
	user, group := task.Input("user"), task.Input("group")
	lt, err := task.Choice("logonType", logonTypes...)
	if err != nil {
		return err
	}
	up, _, err := task.Bool("updatePassword")
	if err != nil {
		return err
	}
	if up && password == "" {
		return errors.New("the input updatePassword needs the input password")
	}
	want.updatePassword = up
	if d := task.Input("displayName"); d != "" {
		if err := check.Line("displayName", d); err != nil {
			return err
		}
		want.DisplayName = &d
	}
	notFor := func(who string) error {
		return fmt.Errorf("the input password is only for an account in the input user, not for %q", who)
	}
	if group != "" {
		// Run as defaults to SYSTEM, so SYSTEM there gives way to the group.
		switch {
		case user != "" && builtin(user) != "SYSTEM":
			return fmt.Errorf("the input group cannot be set with the input user %q; leave user empty or at SYSTEM", user)
		case lt != "" && lt != "group":
			return fmt.Errorf("the input logonType is %q; with the input group it can only be group", lt)
		case password != "":
			return notFor(group)
		case builtin(group) != "" || !validAccount(group):
			return fmt.Errorf(`the input group is %q; give a group as name or DOMAIN\name of letters, digits, spaces and . _ - $`, group)
		}
		want.Group = group
		return nil
	}
	switch {
	case lt == "group":
		return errors.New("the input logonType group needs the input group")
	case user == "" && lt != "":
		return fmt.Errorf("the input logonType needs the input user")
	case user == "" || builtin(user) != "":
		if password != "" {
			return notFor(user)
		}
		if user == "" {
			return nil
		}
		if lt != "" && lt != "service_account" {
			return fmt.Errorf("the input logonType is %q; SYSTEM, LOCAL SERVICE and NETWORK SERVICE run as service_account", lt)
		}
		want.User, want.LogonType = builtin(user), logonServiceAccount
		return nil
	case !validAccount(user):
		return fmt.Errorf(`the input user is %q; give SYSTEM, LOCAL SERVICE, NETWORK SERVICE, or an account as name, .\name or DOMAIN\name of letters, digits, spaces and . _ - $`, user)
	case lt == "service_account":
		return fmt.Errorf("the input logonType service_account is only for SYSTEM, LOCAL SERVICE and NETWORK SERVICE, not %q", user)
	}
	if lt == "" {
		lt = "password"
	}
	n := slices.Index(logonTypes, lt)
	// shortcut: a group managed service account (name$) also needs a password here; add a gMSA logon when one is used.
	switch {
	case n == logonPassword && strings.TrimSpace(password) == "":
		return fmt.Errorf("the input password is required to run as the account %s", user)
	case n != logonPassword && n != 6 && password != "":
		return fmt.Errorf("the input password is only for the logon types password and interactive_token_or_password, not %s", lt)
	}
	want.User, want.LogonType = user, n
	return nil
}

// tidy brings what the scheduler reports into the form this task compares.
func tidy(c *current) {
	for i, a := range c.Actions {
		if a.Type != 0 {
			a.Command = "(" + map[int]string{5: "ComHandler", 6: "SendEmail", 7: "ShowMessage"}[a.Type] + " action)"
		}
		a.Command = strings.Trim(a.Command, `"`)
		c.Actions[i] = a
	}
	for i, t := range c.Triggers {
		if r := t.Repetition; r != nil && r.Interval == "" && r.Duration == "" && !r.StopAtDurationEnd {
			c.Triggers[i].Repetition = nil
		}
	}
}

func (c *current) String() string {
	as := c.User
	if c.LogonType == logonGroup {
		as = "the group " + c.Group
	}
	return fmt.Sprintf("runs %s; triggers %s; as %s; run level %s; enabled %v", orNone(commands(c.Actions)), orNone(triggersText(c.Triggers)),
		orNone(as), map[int]string{0: "limited", 1: "highest"}[c.RunLevel], c.Settings["Enabled"] != false)
}

func commands(as []action) string {
	var s []string
	for _, a := range as {
		s = append(s, strings.TrimSpace(a.Command+" "+a.Arguments))
	}
	return strings.Join(s, " and ")
}

func triggersText(ts []trigger) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.String())
	}
	return strings.Join(s, " and ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func (t trigger) String() string {
	start := localTime(t.StartBoundary)
	clock := start
	if len(start) >= 16 {
		clock = start[11:16]
	}
	days := func(mask int) string {
		var d []string
		for i := time.Sunday; i <= time.Saturday; i++ {
			if mask&(1<<i) != 0 {
				d = append(d, i.String())
			}
		}
		return strings.Join(d, ", ")
	}
	numbers := func(mask int, last bool) string {
		var n []string
		for i := range 31 {
			if mask&(1<<i) != 0 {
				n = append(n, strconv.Itoa(i+1))
			}
		}
		if last {
			n = append(n, "last")
		}
		return strings.Join(n, ", ")
	}
	var s string
	switch t.Type {
	case 0:
		s = "on an event"
	case 1:
		s = "once at " + strings.Replace(start[:min(16, len(start))], "T", " ", 1)
	case 2:
		s = "daily at " + clock
		if t.DaysInterval > 1 {
			s = fmt.Sprintf("every %d days at %s", t.DaysInterval, clock)
		}
	case 3:
		s = fmt.Sprintf("weekly on %s at %s", days(t.DaysOfWeek), clock)
		if t.WeeksInterval > 1 {
			s = fmt.Sprintf("every %d weeks on %s at %s", t.WeeksInterval, days(t.DaysOfWeek), clock)
		}
	case 4:
		s = fmt.Sprintf("monthly on day %s at %s", numbers(t.DaysOfMonth, t.RunOnLastDayOfMonth), clock)
	case 5:
		s = fmt.Sprintf("monthly on %s of week %s at %s", days(t.DaysOfWeek), numbers(t.WeeksOfMonth, t.RunOnLastWeekOfMonth), clock)
	case 6:
		s = "when idle"
	case 7:
		s = "when registered"
	case 8:
		s = "at startup"
	case 9:
		s = "at logon of " + orNone(t.UserId)
		if t.UserId == "" {
			s = "at logon of any user"
		}
	case 11:
		s = "on a session change"
		if t.StateChange > 0 && t.StateChange < len(stateChanges) {
			s = "on " + stateChanges[t.StateChange]
		}
	default:
		s = fmt.Sprintf("trigger type %d", t.Type)
	}
	if !t.Enabled {
		s += " (disabled)"
	}
	return s
}

// sameAccount matches want, a name as the input gives it, with have, as the task reports it. A name
// without a domain, or with . for the local machine, matches the same name in any domain.
func sameAccount(want, have string) bool {
	if b := builtin(want); b != "" {
		return b == builtin(have)
	}
	split := func(u string) (string, string) {
		if d, n, ok := strings.Cut(u, `\`); ok {
			return d, n
		}
		return "", u
	}
	wd, wn := split(want)
	hd, hn := split(have)
	return strings.EqualFold(wn, hn) && (wd == "" || wd == "." || hd == "" || hd == "." || strings.EqualFold(wd, hd))
}

// diff returns the parts of want that h does not have, and a description of each.
func diff(want change, h *current) (c change, what []string) {
	if want.Actions != nil {
		next := want.Actions
		if want.merge {
			var cur action
			if len(h.Actions) > 0 {
				cur = h.Actions[0]
			}
			a := next[0]
			if a.Arguments == "" {
				a.Arguments = cur.Arguments
			}
			if a.WorkingDirectory == "" {
				a.WorkingDirectory = cur.WorkingDirectory
			}
			next = []action{a}
		}
		if !slices.EqualFunc(next, h.Actions, func(a, b action) bool {
			return b.Type == 0 && strings.EqualFold(a.Command, b.Command) && a.Arguments == b.Arguments && strings.EqualFold(a.WorkingDirectory, b.WorkingDirectory)
		}) {
			c.Actions = next
			what = append(what, plural(len(next), "the action", "the actions")+" to "+commands(next))
		}
	}
	if t := want.Triggers; t != nil && !slices.EqualFunc(*t, h.Triggers, sameTrigger) {
		c.Triggers = t
		what = append(what, plural(len(*t), "the trigger", "the triggers")+" to "+orNone(triggersText(*t)))
	}
	if want.Group != "" && !(h.LogonType == logonGroup && sameAccount(want.Group, h.Group)) {
		c.Group = want.Group
		what = append(what, "the group to "+want.Group)
	}
	if want.User != "" {
		// The service accounts are compared by name only: Windows may report another logon type for them.
		same := sameAccount(want.User, h.User) && h.LogonType != logonGroup && (want.LogonType == logonServiceAccount || want.LogonType == h.LogonType)
		switch {
		case !same:
			c.User, c.LogonType = want.User, want.LogonType
			what = append(what, "the user to "+want.User+" with logon type "+logonTypes[want.LogonType])
		case want.updatePassword:
			c.User, c.LogonType = want.User, want.LogonType
			what = append(what, "the password of "+want.User)
		}
	}
	if want.DisplayName != nil && *want.DisplayName != h.DisplayName {
		c.DisplayName = want.DisplayName
		what = append(what, fmt.Sprintf("the display name to %q", *want.DisplayName))
	}
	if want.RunLevel != nil && *want.RunLevel != h.RunLevel {
		c.RunLevel = want.RunLevel
		what = append(what, "the run level to "+map[int]string{0: "limited", 1: "highest"}[*want.RunLevel])
	}
	var w []string
	c.Settings, w = diffOptions(settingOptions, want.Settings, h.Settings)
	what = append(what, w...)
	c.Info, w = diffOptions(infoOptions, want.Info, h.Info)
	return c, append(what, w...)
}

func plural(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return more
}

// diffOptions returns the properties of want that have holds with another value.
func diffOptions(opts []option, want, have map[string]any) (map[string]any, []string) {
	var out map[string]any
	var what []string
	for _, o := range opts {
		w, ok := want[o.key]
		if !ok {
			continue
		}
		h := have[o.key]
		hs, _ := h.(string)
		same := fmt.Sprint(w) == fmt.Sprint(h)
		switch o.kind {
		case 'd':
			same = sameDuration(w.(string), hs)
		case 't':
			same = localTime(w.(string)) == localTime(hs)
		}
		if same {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[o.key] = w
		if s, ok := w.(string); ok {
			what = append(what, fmt.Sprintf("%s to %q", o.input, s))
		} else {
			what = append(what, fmt.Sprintf("%s to %v", o.input, w))
		}
	}
	return out, what
}

// sameTrigger compares every property. A trigger from the trigger input is compared by its time of day,
// as the day a daily or weekly trigger began does not matter.
func sameTrigger(w, h trigger) bool {
	canon := func(t trigger) trigger {
		t.StartBoundary, t.EndBoundary = localTime(t.StartBoundary), localTime(t.EndBoundary)
		t.Subscription = strings.TrimSpace(t.Subscription)
		for _, p := range []*string{&t.ExecutionTimeLimit, &t.Delay, &t.RandomDelay} {
			*p = canonDuration(*p)
		}
		if r := t.Repetition; r != nil {
			t.Repetition = &repetition{canonDuration(r.Interval), canonDuration(r.Duration), r.StopAtDurationEnd}
		}
		return t
	}
	w, h = canon(w), canon(h)
	if w.UserId != "" && h.UserId != "" && sameAccount(w.UserId, h.UserId) {
		h.UserId = w.UserId
	}
	if w.timeOnly {
		h.timeOnly = true
		cut := func(s string) string { return s[min(11, len(s)):min(16, len(s))] }
		w.StartBoundary, h.StartBoundary = cut(w.StartBoundary), cut(h.StartBoundary)
	}
	return reflect.DeepEqual(w, h)
}

func canonDuration(s string) string {
	if d, ok := parseDuration(s); ok {
		return fmt.Sprint(d)
	}
	return strings.ToUpper(s)
}
