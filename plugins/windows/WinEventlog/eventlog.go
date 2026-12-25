// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// source is an event source with its resource files; an empty file is not set.
type source struct{ Name, Category, Message, Parameter string }

// logState is a classic event log as the registry holds it: its size limit in bytes, its Retention value
// and its sources.
type logState struct {
	Name      string
	MaxSize   uint32
	Retention uint32
	Sources   []source
}

// eventlogs is the machine's classic event logs. Get reports found=false for a log that does not exist
// and the stored name when it does; SourceOwner names the log a source belongs to, if any.
type eventlogs interface {
	Get(name string) (logState, bool, error)
	SourceOwner(source string) (log string, found bool, err error)
	Entries(log string) (uint64, error)
	CreateLog(name string, own source) error
	SetSource(log string, s source, isNew bool) error
	RemoveSource(log, source string) error
	DeleteLog(name string) error
	SetMaxSize(log string, bytes uint32) error
	SetRetention(log string, value uint32) error
	Clear(log string) error
}

// Retention values: 0 overwrites as needed, all bits set never overwrites, anything else is seconds.
const (
	retainNever    = 0xFFFFFFFF
	daySeconds     = 86400
	defaultDays    = 7
	defaultMaxSize = 512 * 1024 // what a new log gets, as the .NET event log API gives it
)

// builtin are the logs Windows itself owns: never cleared or removed, nor their sources.
var builtin = []string{"Application", "System", "Security", "Setup", "ForwardedEvents", "HardwareEvents",
	"Internet Explorer", "Key Management Service", "Windows PowerShell"}

var sizeRe = regexp.MustCompile(`(?i)^([0-9]{1,10})\s*(KB|MB|GB)$`)

// inputs are the checked inputs.
type inputs struct {
	name, state string
	sources     []string
	files       source // Name unused
	maxSize     uint32 // 0 = leave
	overflow    string
	days        int // 0 = leave
}

func readInputs() (in inputs, err error) {
	if in.name, err = task.Required("name"); err != nil {
		return in, err
	}
	if err := logName("name", in.name); err != nil {
		return in, err
	}
	// Beside the logs, the EventLog key holds the service's own keys; deleting Parameters breaks the service.
	if slices.ContainsFunc([]string{"Parameters", "State"}, func(k string) bool { return strings.EqualFold(k, in.name) }) {
		return in, fmt.Errorf("the input name is %s, a key that holds the Event Log service's own settings, not a log", in.name)
	}
	if in.state, err = task.Choice("state", "present", "absent", "clear"); err != nil {
		return in, err
	}
	if in.state == "" {
		in.state = "present"
	}
	for _, s := range task.List("sources") {
		if err := logName("sources", s); err != nil {
			return in, err
		}
		if !slices.ContainsFunc(in.sources, func(x string) bool { return strings.EqualFold(x, s) }) {
			in.sources = append(in.sources, s)
		}
	}
	for _, f := range []struct {
		input string
		to    *string
	}{{"categoryFile", &in.files.Category}, {"messageFile", &in.files.Message}, {"parameterFile", &in.files.Parameter}} {
		if v := task.Input(f.input); v != "" {
			if err := check.Path(f.input, v); err != nil {
				return in, err
			}
			*f.to = v
		}
	}
	if v := task.Input("maximumSize"); v != "" {
		if in.maxSize, err = parseSize(v); err != nil {
			return in, err
		}
	}
	if in.overflow, err = task.Choice("overflowAction", "OverwriteAsNeeded", "OverwriteOlder", "DoNotOverwrite"); err != nil {
		return in, err
	}
	if task.Input("retentionDays") != "" {
		if in.days, err = task.Int("retentionDays", 0); err != nil {
			return in, err
		}
		if in.days < 1 || in.days > 365 {
			return in, fmt.Errorf("the input retentionDays is %d; give 1 to 365 days", in.days)
		}
		if in.overflow != "OverwriteOlder" {
			return in, fmt.Errorf("the input retentionDays needs overflowAction OverwriteOlder")
		}
	}
	if in.state != "present" {
		for _, set := range []struct {
			input string
			on    bool
		}{{"categoryFile", in.files.Category != ""}, {"messageFile", in.files.Message != ""}, {"parameterFile", in.files.Parameter != ""},
			{"maximumSize", in.maxSize != 0}, {"overflowAction", in.overflow != ""}, {"retentionDays", in.days != 0}, {"sources", in.state == "clear" && len(in.sources) > 0}} {
			if set.on {
				return in, fmt.Errorf("the input %s does not apply to state %s", set.input, in.state)
			}
		}
		if isBuiltin(in.name) {
			return in, fmt.Errorf("the input name is %s, a log Windows owns; it is never cleared or removed, nor its sources", in.name)
		}
	}
	return in, nil
}

// logName checks a log or source name: a registry key name of one line, at most 255 characters,
// without \ / * ? " < > |, not starting with - and not only dots and spaces.
func logName(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.ContainsAny(v, `\/*?"<>|`) || strings.HasPrefix(v, "-") || utf8.RuneCountInString(v) > 255 || strings.Trim(v, ". ") == "" {
		return fmt.Errorf(`the input %s holds %q, which is not valid: at most 255 characters, none of \ / * ? " < > |, not starting with - and not only dots and spaces`, input, v)
	}
	return nil
}

// parseSize reads a size such as 16MB into bytes: a multiple of 64KB, from 64KB to 4194240KB.
func parseSize(v string) (uint32, error) {
	m := sizeRe.FindStringSubmatch(v)
	bad := fmt.Errorf("the input maximumSize is %q; give a multiple of 64KB from 64KB to 4194240KB, such as 512KB, 16MB or 1GB", v)
	if m == nil {
		return 0, bad
	}
	n, _ := strconv.ParseUint(m[1], 10, 64)
	kb := n * map[string]uint64{"KB": 1, "MB": 1024, "GB": 1024 * 1024}[strings.ToUpper(m[2])]
	if kb < 64 || kb > 4194240 || kb%64 != 0 {
		return 0, bad
	}
	return uint32(kb * 1024), nil
}

func isBuiltin(name string) bool {
	return slices.ContainsFunc(builtin, func(b string) bool { return strings.EqualFold(b, name) })
}

func run(r *task.Run, open func() (eventlogs, error)) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	e, err := open()
	if err != nil {
		return err
	}
	st, found, err := e.Get(in.name)
	if err != nil {
		return err
	}
	out := outputs{exists: found}
	defer out.set()
	if found {
		in.name = st.Name
		out.state = st
		if out.entries, err = e.Entries(st.Name); err != nil {
			if in.state == "clear" {
				return err
			}
			task.Warning(fmt.Sprintf("Could not count the entries of %s: %v", st.Name, err))
		}
	}
	switch in.state {
	case "clear":
		if !found {
			return fmt.Errorf("the input name: the event log %s does not exist, so it cannot be cleared", in.name)
		}
		if out.entries == 0 {
			task.Log("The event log %s has no entries", in.name)
			return nil
		}
		err := r.Change(fmt.Sprintf("clear the %d entries of the event log %s", out.entries, in.name), func() error { return e.Clear(in.name) })
		if err == nil {
			out.entries = 0
		}
		return err
	case "absent":
		return absent(r, e, in, st, found, &out)
	}
	return present(r, e, in, st, found, &out)
}

func absent(r *task.Run, e eventlogs, in inputs, st logState, found bool, out *outputs) error {
	if !found {
		task.Log("The event log %s does not exist", in.name)
		return nil
	}
	if len(in.sources) == 0 {
		err := r.Change(fmt.Sprintf("remove the event log %s and its %d sources", in.name, len(st.Sources)), func() error { return e.DeleteLog(in.name) })
		if err == nil {
			out.exists = false
			out.entries = 0
			for _, s := range st.Sources {
				out.changed = append(out.changed, s.Name)
			}
			out.state = logState{}
		}
		return err
	}
	var remove []string
	for _, s := range in.sources {
		i := index(st.Sources, s)
		if i < 0 {
			continue
		}
		if strings.EqualFold(s, st.Name) {
			return fmt.Errorf("the input sources: the source %s has the log's own name; remove the log instead", s)
		}
		remove = append(remove, st.Sources[i].Name)
	}
	for _, s := range remove {
		if err := r.Change(fmt.Sprintf("remove the source %s from the event log %s", s, in.name), func() error { return e.RemoveSource(in.name, s) }); err != nil {
			return err
		}
		out.changed = append(out.changed, s)
		out.state.Sources = slices.DeleteFunc(out.state.Sources, func(x source) bool { return x.Name == s })
	}
	return nil
}

func present(r *task.Run, e eventlogs, in inputs, st logState, found bool, out *outputs) error {
	if !found && len(in.sources) == 0 {
		return fmt.Errorf("the input sources: the event log %s does not exist, and creating it needs at least one source", in.name)
	}
	// A source belongs to one log on the whole machine; check every one before any change. A new log
	// also gets a source of its own name.
	owned := in.sources
	if !found {
		owned = append([]string{in.name}, owned...)
	}
	for _, s := range owned {
		owner, ok, err := e.SourceOwner(s)
		if err != nil {
			return err
		}
		if ok && !strings.EqualFold(owner, in.name) {
			return fmt.Errorf("the input sources: the source %s already belongs to the event log %s", s, owner)
		}
	}
	if !found {
		own := in.files
		own.Name = in.name
		if err := r.Change(fmt.Sprintf("create the event log %s", in.name), func() error { return e.CreateLog(in.name, own) }); err != nil {
			return err
		}
		out.exists = true
		st = logState{Name: in.name, MaxSize: defaultMaxSize, Sources: []source{own}}
		out.state = st
	}
	for _, name := range in.sources {
		i := index(st.Sources, name)
		if i < 0 {
			s := in.files
			s.Name = name
			if err := r.Change(fmt.Sprintf("add the source %s to the event log %s", name, in.name), func() error { return e.SetSource(in.name, s, true) }); err != nil {
				return err
			}
			out.changed = append(out.changed, name)
			out.state.Sources = append(out.state.Sources, s)
			continue
		}
		cur := st.Sources[i]
		upd := source{Name: cur.Name}
		var what []string
		for _, f := range []struct {
			kind      string
			cur, want string
			to        *string
		}{{"category", cur.Category, in.files.Category, &upd.Category}, {"message", cur.Message, in.files.Message, &upd.Message}, {"parameter", cur.Parameter, in.files.Parameter, &upd.Parameter}} {
			if f.want != "" && !strings.EqualFold(f.cur, f.want) {
				*f.to = f.want
				what = append(what, fmt.Sprintf("the %s file to %s", f.kind, f.want))
			}
		}
		if len(what) == 0 {
			continue
		}
		if err := r.Change(fmt.Sprintf("set %s for the source %s", strings.Join(what, " and "), cur.Name), func() error { return e.SetSource(in.name, upd, false) }); err != nil {
			return err
		}
		out.changed = append(out.changed, cur.Name)
	}
	if in.maxSize != 0 && in.maxSize != st.MaxSize {
		if err := r.Change(fmt.Sprintf("set the maximum size of %s to %dKB (now %dKB)", in.name, in.maxSize/1024, st.MaxSize/1024), func() error { return e.SetMaxSize(in.name, in.maxSize) }); err != nil {
			return err
		}
		out.state.MaxSize = in.maxSize
	}
	if in.overflow != "" {
		want := retention(in.overflow, in.days, st.Retention)
		if want != st.Retention {
			action, days := overflow(want)
			if days > 0 {
				action = fmt.Sprintf("%s %d days", action, days)
			}
			if err := r.Change(fmt.Sprintf("set what %s does when full to %s", in.name, action), func() error { return e.SetRetention(in.name, want) }); err != nil {
				return err
			}
			out.state.Retention = want
		}
	}
	return nil
}

// retention is the Retention value for an overflow action; OverwriteOlder without days keeps the
// current days, or takes 7.
func retention(action string, days int, cur uint32) uint32 {
	switch action {
	case "OverwriteAsNeeded":
		return 0
	case "DoNotOverwrite":
		return retainNever
	}
	if days == 0 {
		if a, d := overflow(cur); a == "OverwriteOlder" && d > 0 {
			return cur
		}
		days = defaultDays
	}
	return uint32(days) * daySeconds
}

// overflow reads a Retention value as an overflow action and its days.
func overflow(v uint32) (string, int) {
	switch v {
	case 0:
		return "OverwriteAsNeeded", 0
	case retainNever:
		return "DoNotOverwrite", 0
	}
	return "OverwriteOlder", int(v / daySeconds)
}

func index(list []source, name string) int {
	return slices.IndexFunc(list, func(s source) bool { return strings.EqualFold(s.Name, name) })
}

// outputs are the values a later step reads: the log as a real run leaves it.
type outputs struct {
	exists  bool
	entries uint64
	state   logState
	changed []string
}

func (o *outputs) set() {
	task.SetOutput("exists", strconv.FormatBool(o.exists))
	task.SetOutput("entries", strconv.FormatUint(o.entries, 10))
	action, days := "", 0
	if o.exists {
		action, days = overflow(o.state.Retention)
	}
	task.SetOutput("maximumSizeKb", strconv.FormatUint(uint64(o.state.MaxSize)/1024, 10))
	task.SetOutput("overflowAction", action)
	task.SetOutput("retentionDays", strconv.Itoa(days))
	var names []string
	for _, s := range o.state.Sources {
		names = append(names, s.Name)
	}
	listOutput("sources", names)
	listOutput("sourcesChanged", o.changed)
}

// maxListOutput keeps a list output far below the agent's limits: 32 KiB a line once escaped, 64 KiB for
// all outputs of a job, over which every output is dropped. Application can have hundreds of sources.
const maxListOutput = 8 << 10

// listOutput sets a list output joined by commas, cut after the last name that fits maxListOutput.
func listOutput(name string, list []string) {
	v := strings.Join(list, ",")
	if len(v) > maxListOutput {
		v = v[:max(strings.LastIndex(v[:maxListOutput+1], ","), 0)]
		task.Log("The output %s holds only the first %d of the %d names, to stay within the agent's limits on outputs", name, strings.Count(v, ",")+1, len(list))
	}
	task.SetOutput(name, v)
}
