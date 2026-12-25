// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
	"minzo.dev/plugins/windows/internal/check"
)

// The actions and triggers inputs are YAML or JSON lists of mappings. A key may be written as the
// module writes it (start_boundary) or in camelCase (startBoundary): keys match without case and _.

const (
	maxActions  = 32 // Task Scheduler's own limits
	maxTriggers = 48
)

// item is one mapping of a list input, with its keys folded; n counts from 1.
type item struct {
	input string
	n     int
	m     map[string]any
}

func fold(k string) string { return strings.ToLower(strings.ReplaceAll(k, "_", "")) }

func (it item) errf(format string, a ...any) error {
	return fmt.Errorf("the input %s, item %d: "+format, append([]any{it.input, it.n}, a...)...)
}

// readList parses a list input. It returns nil for an empty input and refuses unknown keys, by keys,
// a space-separated list of folded names.
func readList(input string, max int, keys func(it item) (string, error)) ([]item, error) {
	v := task.Input(input)
	if v == "" {
		return nil, nil
	}
	doc, err := yamlite.Parse([]byte(v))
	if err != nil {
		return nil, fmt.Errorf("the input %s is not a YAML or JSON list: %v", input, err)
	}
	list, ok := doc.([]any)
	if !ok {
		return nil, fmt.Errorf("the input %s must be a list, such as [] or lines starting with -", input)
	}
	if len(list) > max {
		return nil, fmt.Errorf("the input %s holds %d items; Task Scheduler takes at most %d", input, len(list), max)
	}
	items := []item{}
	for i, e := range list {
		it := item{input: input, n: i + 1, m: map[string]any{}}
		m, ok := e.(map[string]any)
		if !ok {
			return nil, it.errf("each item must be a mapping of keys and values")
		}
		for k, v := range m {
			if _, dup := it.m[fold(k)]; dup {
				return nil, it.errf("the key %s is given twice", k)
			}
			it.m[fold(k)] = v
		}
		allowed, err := keys(it)
		if err != nil {
			return nil, err
		}
		for k := range m {
			if !slices.Contains(strings.Fields(allowed), fold(k)) {
				return nil, it.errf("the key %s is unknown or does not apply here", k)
			}
		}
		items = append(items, it)
	}
	return items, nil
}

// str returns the scalar at k as text, or "" when it is missing or null.
func (it item) str(k string) (string, error) {
	var s string
	switch v := it.m[k].(type) {
	case nil:
		return "", nil
	case string:
		s = strings.TrimSpace(v)
	case bool, int64, float64:
		s = fmt.Sprint(v)
	default:
		return "", it.errf("%s must be a single value", k)
	}
	if err := check.Line(it.input, s); err != nil {
		return "", it.errf("%s cannot hold a new line or another control character", k)
	}
	return s, nil
}

func (it item) boolean(k string, def bool) (bool, error) {
	switch v := it.m[k].(type) {
	case nil:
		return def, nil
	case bool:
		return v, nil
	case string:
		if v == "true" || v == "false" {
			return v == "true", nil
		}
	}
	return false, it.errf("%s is %v, not true or false", k, it.m[k])
}

func (it item) integer(k string, def, lo, hi int) (int, error) {
	s, err := it.str(k)
	if err != nil || s == "" {
		return def, err
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, it.errf("%s is %q, not a whole number from %d to %d", k, s, lo, hi)
	}
	return n, nil
}

// names returns the values at k, given as one text with commas or as a list.
func (it item) names(k string) ([]string, error) {
	var raw []string
	switch v := it.m[k].(type) {
	case nil:
	case []any:
		for _, e := range v {
			sub := item{it.input, it.n, map[string]any{k: e}}
			s, err := sub.str(k)
			if err != nil {
				return nil, err
			}
			raw = append(raw, s)
		}
	default:
		s, err := it.str(k)
		if err != nil {
			return nil, err
		}
		raw = strings.Split(s, ",")
	}
	var out []string
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// bits turns the values at k into a bit mask; bit returns 0 for a value it does not know.
func (it item) bits(k, what string, bit func(string) int) (int, error) {
	vs, err := it.names(k)
	mask := 0
	for _, v := range vs {
		b := bit(v)
		if b == 0 {
			return 0, it.errf("%s holds %q, not %s", k, v, what)
		}
		mask |= b
	}
	return mask, err
}

func readActions() ([]action, error) {
	items, err := readList("actions", maxActions, func(item) (string, error) { return "path arguments workingdirectory", nil })
	if items == nil || err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("the input actions is an empty list; a task needs at least one action")
	}
	var out []action
	for _, it := range items {
		var a action
		for k, p := range map[string]*string{"path": &a.Command, "arguments": &a.Arguments, "workingdirectory": &a.WorkingDirectory} {
			if *p, err = it.str(k); err != nil {
				return nil, err
			}
		}
		if a.Command == "" {
			return nil, it.errf("path is required")
		}
		if err := checkPath("actions", a.Command, true); err != nil {
			return nil, it.errf("path: %v", err)
		}
		if a.WorkingDirectory != "" {
			if err := checkPath("actions", a.WorkingDirectory, false); err != nil {
				return nil, it.errf("workingDirectory: %v", err)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// Task Scheduler's trigger type numbers, by the names the triggers input takes.
var triggerTypes = map[string]int{"event": 0, "time": 1, "daily": 2, "weekly": 3, "monthly": 4, "monthlydow": 5, "idle": 6,
	"registration": 7, "boot": 8, "logon": 9, "session_state_change": 11}

// triggerKeys are the keys each trigger type takes besides those every trigger takes.
var triggerKeys = map[int]string{0: "delay subscription", 1: "randomdelay", 2: "randomdelay daysinterval",
	3: "randomdelay daysofweek weeksinterval", 4: "randomdelay daysofmonth runonlastdayofmonth monthsofyear",
	5: "randomdelay daysofweek weeksofmonth runonlastweekofmonth monthsofyear", 6: "", 7: "delay", 8: "delay",
	9: "delay userid", 11: "delay userid statechange"}

const commonTriggerKeys = "type enabled startboundary endboundary executiontimelimit repetition "

// stateChanges are the session state changes by input name; their numbers count from 1 and skip 5 and 6.
var stateChanges = []string{1: "console_connect", 2: "console_disconnect", 3: "remote_connect", 4: "remote_disconnect", 7: "session_lock", 8: "session_unlock"}

const allMonths = 1<<12 - 1

// readTriggers returns nil when the input is empty, and an empty list for [], a task that runs only on demand.
func readTriggers() (*[]trigger, error) {
	items, err := readList("triggers", maxTriggers, func(it item) (string, error) {
		name, err := it.str("type")
		if err != nil {
			return "", err
		}
		typ, ok := triggerTypes[strings.ToLower(name)]
		if !ok {
			return "", it.errf("type is %q; give one of boot, daily, event, idle, logon, monthly, monthlydow, registration, session_state_change, time or weekly", name)
		}
		return commonTriggerKeys + triggerKeys[typ], nil
	})
	if items == nil || err != nil {
		return nil, err
	}
	out := []trigger{}
	for _, it := range items {
		t, err := readTrigger(it)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return &out, nil
}

func readTrigger(it item) (t trigger, err error) {
	name, _ := it.str("type")
	t.Type = triggerTypes[strings.ToLower(name)]
	if t.Enabled, err = it.boolean("enabled", true); err != nil {
		return
	}
	for k, p := range map[string]*string{"startboundary": &t.StartBoundary, "endboundary": &t.EndBoundary} {
		if *p, err = it.str(k); err != nil {
			return
		}
		if *p != "" && !isDateTime(*p) {
			return t, it.errf("%s is %q, not a date and time such as 2027-01-31T03:30:00", k, *p)
		}
	}
	if t.Type >= 1 && t.Type <= 5 && t.StartBoundary == "" {
		return t, it.errf("startBoundary is required for a %s trigger", name)
	}
	if t.StartBoundary != "" && t.EndBoundary != "" && localTime(t.EndBoundary) <= localTime(t.StartBoundary) {
		return t, it.errf("endBoundary must be after startBoundary")
	}
	for k, p := range map[string]*string{"executiontimelimit": &t.ExecutionTimeLimit, "delay": &t.Delay, "randomdelay": &t.RandomDelay} {
		if *p, err = it.duration(k); err != nil {
			return
		}
	}
	if t.Repetition, err = readRepetition(it); err != nil {
		return
	}
	if t.Subscription, err = readSubscription(it); err != nil {
		return
	}
	if t.Type == 0 && t.Subscription == "" {
		return t, it.errf("subscription is required for an event trigger")
	}
	if t.UserId, err = it.str("userid"); err != nil {
		return
	}
	if t.UserId != "" && builtin(t.UserId) == "" && !validAccount(t.UserId) {
		return t, it.errf("userId is %q, not an account such as DOMAIN\\name or .\\name", t.UserId)
	}
	switch t.Type {
	case 2:
		t.DaysInterval, err = it.integer("daysinterval", 1, 1, 365)
	case 3:
		if t.WeeksInterval, err = it.integer("weeksinterval", 1, 1, 52); err == nil {
			t.DaysOfWeek, err = it.bits("daysofweek", "a day from Monday to Sunday", dayBit)
		}
	case 4:
		if t.DaysOfMonth, err = it.bits("daysofmonth", "a day of the month from 1 to 31", numberBit(31)); err == nil {
			t.RunOnLastDayOfMonth, err = it.boolean("runonlastdayofmonth", false)
		}
	case 5:
		if t.DaysOfWeek, err = it.bits("daysofweek", "a day from Monday to Sunday", dayBit); err == nil {
			if t.WeeksOfMonth, err = it.bits("weeksofmonth", "a week of the month from 1 to 4", numberBit(4)); err == nil {
				t.RunOnLastWeekOfMonth, err = it.boolean("runonlastweekofmonth", false)
			}
		}
	case 11:
		s, _ := it.str("statechange")
		if t.StateChange = slices.Index(stateChanges, strings.ToLower(s)); s == "" || t.StateChange < 1 {
			return t, it.errf("stateChange is %q; give one of console_connect, console_disconnect, remote_connect, remote_disconnect, session_lock or session_unlock", s)
		}
	}
	if err != nil {
		return
	}
	if t.Type == 4 || t.Type == 5 {
		if t.MonthsOfYear, err = it.bits("monthsofyear", "a month from January to December", monthBit); err != nil {
			return
		}
		if t.MonthsOfYear == 0 {
			t.MonthsOfYear = allMonths
		}
	}
	switch {
	case (t.Type == 3 || t.Type == 5) && t.DaysOfWeek == 0:
		return t, it.errf("daysOfWeek is required for a %s trigger", name)
	case t.Type == 4 && t.DaysOfMonth == 0 && !t.RunOnLastDayOfMonth:
		return t, it.errf("daysOfMonth or runOnLastDayOfMonth is required for a monthly trigger")
	case t.Type == 5 && t.WeeksOfMonth == 0 && !t.RunOnLastWeekOfMonth:
		return t, it.errf("weeksOfMonth or runOnLastWeekOfMonth is required for a monthlydow trigger")
	}
	return t, nil
}

func readRepetition(it item) (*repetition, error) {
	v, ok := it.m["repetition"]
	if !ok || v == nil {
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, it.errf("repetition must be a mapping with interval, duration and stopAtDurationEnd")
	}
	sub := item{it.input, it.n, map[string]any{}}
	for k, e := range m {
		if !slices.Contains([]string{"interval", "duration", "stopatdurationend"}, fold(k)) {
			return nil, it.errf("the key repetition.%s is unknown", k)
		}
		sub.m[fold(k)] = e
	}
	r := &repetition{}
	var err error
	if r.Interval, err = sub.duration("interval"); err != nil {
		return nil, err
	}
	if r.Duration, err = sub.duration("duration"); err != nil {
		return nil, err
	}
	if r.StopAtDurationEnd, err = sub.boolean("stopatdurationend", false); err != nil {
		return nil, err
	}
	iv, _ := parseDuration(r.Interval)
	if iv.approx() < 60 || iv.approx() > 31*86400 {
		return nil, it.errf("repetition.interval is required and must be from 1 minute (PT1M) to 31 days (P31D)")
	}
	if d, _ := parseDuration(r.Duration); r.Duration != "" && d.approx() < iv.approx() {
		return nil, it.errf("repetition.duration must be at least repetition.interval")
	}
	return r, nil
}

// readSubscription takes an event query, which may span lines, and checks that it is well-formed XML.
func readSubscription(it item) (string, error) {
	s, ok := it.m["subscription"].(string)
	if !ok {
		if it.m["subscription"] != nil {
			return "", it.errf("subscription must be an event query as XML text")
		}
		return "", nil
	}
	s = strings.TrimSpace(s)
	if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\r' && r != '\t' || r == 0x7f }) {
		return "", it.errf("subscription cannot hold a control character")
	}
	d := xml.NewDecoder(strings.NewReader(s))
	var root bool
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", it.errf("subscription is not well-formed XML: %v", err)
		}
		if _, ok := tok.(xml.StartElement); ok {
			root = true
		}
	}
	if !root || !strings.HasPrefix(s, "<") {
		return "", it.errf("subscription must be an event query as XML, such as <QueryList>...</QueryList>")
	}
	return s, nil
}

func dayBit(name string) int {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(d.String(), name) {
			return 1 << d
		}
	}
	return 0
}

func monthBit(name string) int {
	for m := time.January; m <= time.December; m++ {
		if strings.EqualFold(m.String(), name) {
			return 1 << (m - 1)
		}
	}
	return 0
}

// numberBit returns a bit function for 1 up to max, where n is bit n-1.
func numberBit(max int) func(string) int {
	return func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > max {
			return 0
		}
		return 1 << (n - 1)
	}
}

func isDateTime(s string) bool {
	_, e1 := time.Parse(layout, s)
	_, e2 := time.Parse(time.RFC3339, s)
	return e1 == nil || e2 == nil
}

// localTime writes a date and time in local time; tasks made by other tools may hold UTC or an offset.
func localTime(s string) string {
	if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
		return t.Format(layout)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local().Format(layout)
	}
	return s
}

// span is an ISO 8601 duration as Task Scheduler takes them: years, months, and the rest in seconds.
type span struct{ years, months, secs int64 }

var durationRe = regexp.MustCompile(`^P(?:(\d{1,4})Y)?(?:(\d{1,4})M)?(?:(\d{1,5})D)?(?:T(?:(\d{1,6})H)?(?:(\d{1,7})M)?(?:(\d{1,9})S)?)?$`)

func parseDuration(s string) (span, bool) {
	m := durationRe.FindStringSubmatch(strings.ToUpper(s))
	if m == nil || s == "P" || strings.HasSuffix(strings.ToUpper(s), "T") || strings.Join(m[1:], "") == "" {
		return span{}, false
	}
	n := func(i int) int64 { v, _ := strconv.ParseInt(m[i], 10, 64); return v }
	return span{n(1), n(2), n(3)*86400 + n(4)*3600 + n(5)*60 + n(6)}, true
}

// approx is the length in seconds, with a month as 30 days, for range checks only.
func (d span) approx() int64 { return d.years*365*86400 + d.months*30*86400 + d.secs }

// sameDuration compares two durations by length, so PT60M is PT1H; an empty one equals only an empty one.
func sameDuration(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	x, ok1 := parseDuration(a)
	y, ok2 := parseDuration(b)
	if !ok1 || !ok2 {
		return strings.EqualFold(a, b)
	}
	return x == y
}

func (it item) duration(k string) (string, error) {
	s, err := it.str(k)
	if err == nil && s != "" {
		if _, ok := parseDuration(s); !ok {
			return "", it.errf("%s is %q, not a duration such as PT5M, PT1H30M or P1D", k, s)
		}
	}
	return strings.ToUpper(s), err
}
