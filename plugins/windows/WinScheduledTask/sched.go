// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// action is the program a task runs.
type action struct{ Command, Arguments, WorkingDirectory string }

// trigger is when a task runs. Kind is once, daily, weekly, startup or logon, or for a trigger this task
// does not write, what the task has, such as CalendarTrigger. Type is the Task Scheduler trigger type,
// Start the local start as yyyy-MM-ddTHH:mm:ss, Days the weekly days with Sunday 1 up to Saturday 64.
type trigger struct {
	Kind  string `json:"-"`
	Type  int
	Start string
	Days  int
}

// current is a task as the scheduler reports it: its XML definition, and its principal's account,
// logon type and run level as Task Scheduler numbers them.
type current struct {
	Xml                 string
	User                string
	LogonType, RunLevel int
}

// change holds the parts of a task to write; a nil or empty part keeps what the task has.
type change struct {
	Action      *action  `json:",omitempty"`
	Trigger     *trigger `json:",omitempty"`
	User        string   `json:",omitempty"`
	LogonType   int      `json:",omitempty"`
	RunLevel    *int     `json:",omitempty"`
	Enabled     *bool    `json:",omitempty"`
	Description *string  `json:",omitempty"`
}

// scheduler is the machine's Task Scheduler. Folders are written as it does, \ or \Minzo, without a
// trailing backslash. Get returns nil for a task that does not exist. Save registers the task, a new
// one when create is set, with the parts of c applied to its definition.
type scheduler interface {
	Get(folder, name string) (*current, error)
	Save(folder, name string, create bool, c change, password string) error
	Remove(folder, name string) error
}

const (
	logonPassword       = 1
	logonServiceAccount = 5
	layout              = "2006-01-02T15:04:05"
)

var triggerTypes = map[string]int{"once": 1, "daily": 2, "weekly": 3, "startup": 8, "logon": 9}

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
		return r.Change("delete the task "+path, func() error { return s.Remove(at, name) })
	}
	if cur == nil {
		if want.Action == nil {
			return fmt.Errorf("the task %s does not exist and creating it needs the input command", path)
		}
		task.Log("The task %s does not exist", path)
		if want.User == "" {
			want.User, want.LogonType = "SYSTEM", logonServiceAccount
		}
		if want.RunLevel == nil {
			want.RunLevel = new(0)
		}
		if want.Enabled == nil {
			want.Enabled = new(true)
		}
		what := fmt.Sprintf("create the task %s running %s as %s", path, want.Action.Command, want.User)
		if want.Trigger != nil {
			what += ", " + want.Trigger.String()
		}
		return r.Change(what, func() error { return s.Save(at, name, true, want, password) })
	}
	have, err := parse(cur)
	if err != nil {
		return fmt.Errorf("read the task %s: %w", path, err)
	}
	task.Log("The task %s: %s", path, have)
	c, what := diff(want, have)
	if len(what) == 0 {
		return nil
	}
	return r.Change(fmt.Sprintf("set %s on the task %s", strings.Join(what, ", "), path),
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
	if want.Action, err = readAction(); err != nil {
		return
	}
	if want.Trigger, err = readTrigger(); err != nil {
		return
	}
	if want.User, want.LogonType, err = readUser(password); err != nil {
		return
	}
	level, err := task.Choice("runLevel", "limited", "highest")
	if err != nil {
		return
	}
	if level != "" {
		want.RunLevel = new(map[string]int{"limited": 0, "highest": 1}[level])
	}
	enabled, set, err := task.Bool("enabled")
	if err != nil {
		return
	}
	if set {
		want.Enabled = &enabled
	}
	if d := task.Input("description"); d != "" {
		if err = check.Line("description", d); err != nil {
			return
		}
		want.Description = &d
	}
	return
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
	a := &action{task.Input("command"), task.Input("arguments"), task.Input("workingDirectory")}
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

func readTrigger() (*trigger, error) {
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
	t := &trigger{Kind: kind, Type: triggerTypes[kind]}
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
	}
	t.Start = day + "T" + clock + ":00"
	for _, d := range task.List("daysOfWeek") {
		bit := dayBit(d)
		if bit == 0 {
			return nil, fmt.Errorf("the input daysOfWeek holds %q, not a day from Monday to Sunday", d)
		}
		t.Days |= bit
	}
	return t, nil
}

func dayBit(name string) int {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(d.String(), name) {
			return 1 << d
		}
	}
	return 0
}

// readUser returns the account to run as and its logon type, or "" to keep the task's own.
func readUser(password string) (string, int, error) {
	user := task.Input("user")
	if user == "" || builtin(user) != "" {
		if password != "" {
			return "", 0, fmt.Errorf("the input password is only for an account in the input user, not for %q", user)
		}
		if user == "" {
			return "", 0, nil
		}
		return builtin(user), logonServiceAccount, nil
	}
	domain, account, found := strings.Cut(user, `\`)
	if !found {
		domain, account = ".", user
	}
	valid := func(p string) bool {
		return !strings.HasPrefix(p, "-") && strings.Trim(p, ". ") != "" && len(p) <= 64 && !strings.ContainsFunc(p, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-$", r)
		})
	}
	if domain != "." && !valid(domain) || !valid(account) {
		return "", 0, fmt.Errorf(`the input user is %q; give SYSTEM, LOCAL SERVICE, NETWORK SERVICE, or an account as name, .\name or DOMAIN\name of letters, digits, spaces and . _ - $`, user)
	}
	// shortcut: a group managed service account (name$) also needs a password here; add a gMSA logon when one is used.
	if strings.TrimSpace(password) == "" {
		return "", 0, fmt.Errorf("the input password is required to run as the account %s", user)
	}
	return user, logonPassword, nil
}

// job is the part of a task's definition this task compares.
type job struct {
	Actions             []action
	Triggers            []trigger
	User                string
	LogonType, RunLevel int
	Enabled             bool
	Description         string
}

func (j job) String() string {
	var acts, trigs []string
	for _, a := range j.Actions {
		acts = append(acts, strings.TrimSpace(a.Command+" "+a.Arguments))
	}
	for _, t := range j.Triggers {
		trigs = append(trigs, t.String())
	}
	return fmt.Sprintf("runs %s; triggers %s; as %s; run level %s; enabled %v",
		orNone(strings.Join(acts, " and ")), orNone(strings.Join(trigs, " and ")), j.User, map[int]string{0: "limited", 1: "highest"}[j.RunLevel], j.Enabled)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func (t trigger) String() string {
	clock := t.Start
	if len(clock) >= 16 {
		clock = clock[11:16]
	}
	switch t.Kind {
	case "once":
		return "once at " + strings.Replace(t.Start[:min(16, len(t.Start))], "T", " ", 1)
	case "daily":
		return "daily at " + clock
	case "weekly":
		var days []string
		for d := time.Sunday; d <= time.Saturday; d++ {
			if t.Days&(1<<d) != 0 {
				days = append(days, d.String())
			}
		}
		return fmt.Sprintf("weekly on %s at %s", strings.Join(days, ", "), clock)
	case "startup":
		return "at startup"
	case "logon":
		return "at logon of any user"
	}
	return t.Kind
}

type xmlTrigger struct {
	XMLName                        xml.Name
	StartBoundary, Enabled, UserId string
	ByDay                          *struct{ DaysInterval string } `xml:"ScheduleByDay"`
	ByWeek                         *struct {
		WeeksInterval string
		Days          struct {
			List []struct{ XMLName xml.Name } `xml:",any"`
		} `xml:"DaysOfWeek"`
	} `xml:"ScheduleByWeek"`
}

// parse reads the parts of cur's definition that this task compares.
func parse(cur *current) (job, error) {
	var x struct {
		Description string `xml:"RegistrationInfo>Description"`
		Enabled     string `xml:"Settings>Enabled"`
		Triggers    struct {
			List []xmlTrigger `xml:",any"`
		} `xml:"Triggers"`
		Actions struct {
			List []struct {
				XMLName                              xml.Name
				Command, Arguments, WorkingDirectory string
			} `xml:",any"`
		} `xml:"Actions"`
	}
	d := xml.NewDecoder(strings.NewReader(cur.Xml))
	// The XML says UTF-16, but it reaches the task as UTF-8.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&x); err != nil {
		return job{}, err
	}
	j := job{User: cur.User, LogonType: cur.LogonType, RunLevel: cur.RunLevel, Enabled: x.Enabled != "false", Description: x.Description}
	for _, a := range x.Actions.List {
		if a.XMLName.Local != "Exec" {
			a.Command = "(" + a.XMLName.Local + " action)"
		}
		j.Actions = append(j.Actions, action{strings.Trim(a.Command, `"`), a.Arguments, a.WorkingDirectory})
	}
	for _, t := range x.Triggers.List {
		tr := trigger{Kind: t.XMLName.Local, Start: localTime(t.StartBoundary)}
		one := func(n string) bool { return n == "" || n == "1" }
		switch {
		case tr.Kind == "TimeTrigger":
			tr.Kind = "once"
		case tr.Kind == "BootTrigger":
			tr.Kind = "startup"
		case tr.Kind == "LogonTrigger" && t.UserId == "":
			tr.Kind = "logon"
		case tr.Kind == "LogonTrigger":
			tr.Kind = "at logon of " + t.UserId
		case t.ByDay != nil && one(t.ByDay.DaysInterval):
			tr.Kind = "daily"
		case t.ByWeek != nil && one(t.ByWeek.WeeksInterval):
			tr.Kind = "weekly"
			for _, d := range t.ByWeek.Days.List {
				tr.Days |= dayBit(d.XMLName.Local)
			}
		}
		if t.Enabled == "false" {
			tr.Kind += " (disabled)"
		}
		j.Triggers = append(j.Triggers, tr)
	}
	return j, nil
}

// localTime writes a start boundary in local time; tasks made by other tools may hold UTC or an offset.
func localTime(s string) string {
	if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
		return t.Format(layout)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local().Format(layout)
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
func diff(want change, h job) (c change, what []string) {
	if a := want.Action; a != nil {
		var cur action
		if len(h.Actions) > 0 {
			cur = h.Actions[0]
		}
		next := *a
		if next.Arguments == "" {
			next.Arguments = cur.Arguments
		}
		if next.WorkingDirectory == "" {
			next.WorkingDirectory = cur.WorkingDirectory
		}
		if len(h.Actions) != 1 || !strings.EqualFold(next.Command, cur.Command) || next.Arguments != cur.Arguments ||
			!strings.EqualFold(next.WorkingDirectory, cur.WorkingDirectory) {
			c.Action = &next
			what = append(what, "the action to "+strings.TrimSpace(next.Command+" "+next.Arguments))
		}
	}
	if t := want.Trigger; t != nil && !(len(h.Triggers) == 1 && sameTrigger(*t, h.Triggers[0])) {
		c.Trigger = t
		what = append(what, "the trigger to "+t.String())
	}
	if want.User != "" && !(sameAccount(want.User, h.User) && (want.LogonType != logonPassword || h.LogonType == logonPassword)) {
		c.User, c.LogonType = want.User, want.LogonType
		what = append(what, "the user to "+want.User)
	}
	if want.RunLevel != nil && *want.RunLevel != h.RunLevel {
		c.RunLevel = want.RunLevel
		what = append(what, "the run level to "+map[int]string{0: "limited", 1: "highest"}[*want.RunLevel])
	}
	if want.Enabled != nil && *want.Enabled != h.Enabled {
		c.Enabled = want.Enabled
		what = append(what, fmt.Sprintf("enabled to %v", *want.Enabled))
	}
	if want.Description != nil && *want.Description != h.Description {
		c.Description = want.Description
		what = append(what, fmt.Sprintf("the description to %q", *want.Description))
	}
	return c, what
}

// sameTrigger compares the time of day, and the date for once, but not the date a daily or weekly trigger began.
func sameTrigger(w, h trigger) bool {
	if w.Kind != h.Kind {
		return false
	}
	n := 16
	if w.Kind != "once" {
		n = 5
	}
	cut := func(s string) string {
		if w.Kind != "once" && len(s) >= 16 {
			s = s[11:]
		}
		return s[:min(n, len(s))]
	}
	return cut(w.Start) == cut(h.Start) && w.Days == h.Days
}
