// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	machine "minzo.dev/plugins/internal/restart"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// category is one category an update belongs to, as the Windows Update Agent names it.
type category struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// update is one update the search found that is not installed.
type update struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	KB         []string   `json:"kb"`
	Categories []category `json:"categories"`
	Hidden     bool       `json:"hidden"`
	BrowseOnly bool       `json:"browseOnly"`
	Downloaded bool       `json:"downloaded"`
}

// found is what a search returns; RebootRequired is the machine's own flag, set before the run.
type found struct {
	RebootRequired bool     `json:"rebootRequired"`
	Updates        []update `json:"updates"`
}

// outcome is what happened to one update given to Apply. HResult is the error of a failed step, else 0.
type outcome struct {
	ID         string `json:"id"`
	Downloaded bool   `json:"downloaded"`
	Installed  bool   `json:"installed"`
	HResult    int64  `json:"hresult"`
}

type applied struct {
	RebootRequired bool      `json:"rebootRequired"`
	Updates        []outcome `json:"updates"`
}

// agent is the Windows Update Agent. Search only reads; Apply downloads the given updates that are not
// downloaded yet and, when install is true, installs them.
type agent interface {
	Elevated() bool
	Search(server string) (found, error)
	Apply(server string, ids []string, install bool) (applied, error)
}

// matcher is one accept or reject entry: a KB number, or a pattern for the title.
type matcher struct {
	kb string
	re *regexp.Regexp
}

func (m matcher) match(u update) bool {
	if m.kb != "" {
		for _, k := range u.KB {
			if strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(k)), "KB") == m.kb {
				return true
			}
		}
		return false
	}
	return m.re.MatchString(u.Title)
}

type options struct {
	categories   []string // lower case, without spaces
	all          bool     // * was given
	accept       []matcher
	reject       []matcher
	state        string
	server       string
	skipOptional bool
	logPath      string
	reboot       bool
}

var (
	defaultCategories = []string{"CriticalUpdates", "SecurityUpdates", "UpdateRollups"}
	kbRe              = regexp.MustCompile(`(?i)^(KB)?([0-9]{1,12})$`)
)

// inputs reads and checks every input; it only reads the machine to see that logPath's folder exists.
func inputs() (options, error) {
	var o options
	names := task.List("categoryNames")
	if len(names) == 0 {
		names = defaultCategories
	}
	for _, n := range names {
		if err := check.Line("categoryNames", n); err != nil {
			return o, err
		}
		if len(n) > 256 {
			return o, fmt.Errorf("the input categoryNames holds a name longer than 256 characters")
		}
		if n == "*" {
			o.all = true
		}
		o.categories = append(o.categories, squash(n))
	}
	var err error
	if o.accept, err = matchers("acceptList"); err != nil {
		return o, err
	}
	if o.reject, err = matchers("rejectList"); err != nil {
		return o, err
	}
	if o.state, err = task.Choice("state", "installed", "searched", "downloaded"); err != nil {
		return o, err
	}
	if o.state == "" {
		o.state = "installed"
	}
	if o.server, err = task.Choice("serverSelection", "default", "managedServer", "windowsUpdate", "microsoftUpdate"); err != nil {
		return o, err
	}
	if o.server == "" {
		o.server = "default"
	}
	if o.skipOptional, _, err = task.Bool("skipOptional"); err != nil {
		return o, err
	}
	if o.reboot, _, err = task.Bool("reboot"); err != nil {
		return o, err
	}
	if o.logPath = task.Input("logPath"); o.logPath != "" {
		if err := check.Path("logPath", o.logPath); err != nil {
			return o, err
		}
		if fi, err := os.Stat(filepath.Dir(o.logPath)); err != nil || !fi.IsDir() {
			return o, fmt.Errorf("the input logPath is %q; its folder does not exist", o.logPath)
		}
		if fi, err := os.Stat(o.logPath); err == nil && fi.IsDir() {
			return o, fmt.Errorf("the input logPath is %q, which is a folder; give a file", o.logPath)
		}
	}
	return o, nil
}

// matchers reads an accept or reject list. A pattern is compiled here, so a bad one fails before the search.
func matchers(input string) ([]matcher, error) {
	var out []matcher
	for _, e := range task.List(input) {
		if err := check.Line(input, e); err != nil {
			return nil, err
		}
		if len(e) > 1024 {
			return nil, fmt.Errorf("the input %s holds an entry longer than 1024 characters", input)
		}
		if m := kbRe.FindStringSubmatch(e); m != nil {
			out = append(out, matcher{kb: m[2]})
			continue
		}
		re, err := regexp.Compile("(?i)" + e)
		if err != nil {
			return nil, fmt.Errorf("the input %s holds %q, which is not a valid pattern: %v", input, e, err)
		}
		out = append(out, matcher{re: re})
	}
	return out, nil
}

// squash makes "Security Updates" and "SecurityUpdates" the same name.
func squash(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }

// reasons lists why an update is left out; none means it is taken.
func (o options) reasons(u update) []string {
	var why []string
	if u.Hidden {
		why = append(why, "hidden")
	}
	if !o.all && !o.inCategory(u) {
		why = append(why, "categoryNames")
	}
	if o.skipOptional && u.BrowseOnly {
		why = append(why, "skipOptional")
	}
	if len(o.accept) > 0 && !anyMatch(o.accept, u) {
		why = append(why, "acceptList")
	}
	if anyMatch(o.reject, u) {
		why = append(why, "rejectList")
	}
	return why
}

func (o options) inCategory(u update) bool {
	for _, c := range u.Categories {
		for _, want := range o.categories {
			if squash(c.Name) == want || c.ID != "" && strings.EqualFold(c.ID, want) {
				return true
			}
		}
	}
	return false
}

func anyMatch(ms []matcher, u update) bool {
	for _, m := range ms {
		if m.match(u) {
			return true
		}
	}
	return false
}

// entry is one update in the result file.
type entry struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	KB              []string `json:"kb"`
	Categories      []string `json:"categories"`
	Downloaded      bool     `json:"downloaded"`
	Installed       bool     `json:"installed"`
	FailureHResult  string   `json:"failureHResult,omitempty"`
	FilteredReasons []string `json:"filteredReasons,omitempty"`
}

type report struct {
	RebootRequired  bool    `json:"rebootRequired"`
	Updates         []entry `json:"updates"`
	FilteredUpdates []entry `json:"filteredUpdates"`
}

func newEntry(u update) entry {
	e := entry{ID: u.ID, Title: u.Title, KB: u.KB, Categories: []string{}, Downloaded: u.Downloaded}
	if e.KB == nil {
		e.KB = []string{}
	}
	for _, c := range u.Categories {
		e.Categories = append(e.Categories, c.Name)
	}
	return e
}

func run(r *task.Run, a agent) error {
	o, err := inputs()
	if err != nil {
		return err
	}
	lg, err := openLog(o.logPath, r.CheckOnly)
	if err != nil {
		return err
	}
	defer lg.close()
	lg.log("Searching for updates that are not installed (server: %s, state: %s)", o.server, o.state)
	f, err := a.Search(o.server)
	if err != nil {
		return fmt.Errorf("search for updates: %w", err)
	}
	rep := report{RebootRequired: f.RebootRequired, Updates: []entry{}, FilteredUpdates: []entry{}}
	var pending []int // indexes into rep.Updates of the updates to download or install
	for _, u := range f.Updates {
		e := newEntry(u)
		if why := o.reasons(u); len(why) > 0 {
			e.FilteredReasons = why
			rep.FilteredUpdates = append(rep.FilteredUpdates, e)
			lg.log("Left out %s (%s): %s", u.Title, u.ID, strings.Join(why, ", "))
			continue
		}
		lg.log("Found %s (%s)", u.Title, u.ID)
		if o.state == "installed" || o.state == "downloaded" && !u.Downloaded {
			pending = append(pending, len(rep.Updates))
		}
		rep.Updates = append(rep.Updates, e)
	}
	lg.log("%d updates found, %d left out", len(rep.Updates), len(rep.FilteredUpdates))
	if f.RebootRequired {
		lg.log("The machine is waiting for a restart from an earlier change")
	}
	installed, failed := 0, 0
	if len(pending) > 0 {
		verb := map[string]string{"installed": "install", "downloaded": "download"}[o.state]
		if !r.CheckOnly && !a.Elevated() {
			return errors.New("downloading or installing updates needs an agent running as administrator")
		}
		ids := make([]string, len(pending))
		for i, p := range pending {
			ids[i] = rep.Updates[p].ID
			if r.CheckOnly {
				lg.log("Would %s %s", verb, rep.Updates[p].Title)
			}
		}
		err = r.Change(fmt.Sprintf("%s %d updates", verb, len(pending)), func() error {
			res, err := a.Apply(o.server, ids, o.state == "installed")
			if err != nil {
				return err
			}
			rep.RebootRequired = rep.RebootRequired || res.RebootRequired
			by := map[string]outcome{}
			for _, x := range res.Updates {
				by[x.ID] = x
			}
			for _, p := range pending {
				e := &rep.Updates[p]
				x, ok := by[e.ID]
				e.Downloaded, e.Installed = x.Downloaded, x.Installed
				done := ok && (x.Installed || o.state == "downloaded" && x.Downloaded)
				switch {
				case done:
					installed++
					lg.log("%s: %s", map[string]string{"install": "Installed", "download": "Downloaded"}[verb], e.Title)
				case !ok:
					failed++
					lg.log("Not %sed: %s is no longer offered", verb, e.Title)
				default:
					failed++
					e.FailureHResult = hresult(x.HResult)
					lg.log("Failed to %s %s: error %s", verb, e.Title, e.FailureHResult)
				}
			}
			return nil
		})
	}
	if rep.RebootRequired && !o.reboot {
		lg.log("A restart is needed; the task does not restart the machine, as the input reboot is false")
	}
	task.SetOutput("rebootRequired", strconv.FormatBool(rep.RebootRequired))
	task.SetOutput("foundCount", strconv.Itoa(len(rep.Updates)))
	task.SetOutput("installedCount", strconv.Itoa(installed))
	task.SetOutput("failedCount", strconv.Itoa(failed))
	if werr := infoout.Write("updates", rep, nil); werr != nil {
		task.Warning("the update list was not written: " + werr.Error())
	}
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d updates failed; see the log and the failureHResult of each in resultFile", failed, len(pending))
	}
	switch {
	case !o.reboot || o.state != "installed":
	case r.CheckOnly && len(pending) > 0:
		task.Log("Would restart the machine after this job ends, if the updates need it (checkOnly)")
	case installed > 0 && rep.RebootRequired:
		// The agent restarts the machine once the job's result is sent (docs/logging-commands.md).
		lg.log("The updates need a restart: the agent restarts the machine after this job ends")
		machine.Ask(0, 0, "Restart after Windows updates")
	}
	return nil
}

// hresult writes a Windows error code as Windows tools show it, such as 0x80240022.
func hresult(h int64) string { return fmt.Sprintf("0x%08X", uint32(h)) }

// runLog writes each line to the step log and, when logPath is set and the run is not check-only, to that file.
type runLog struct{ w io.WriteCloser }

func openLog(path string, checkOnly bool) (*runLog, error) {
	if path == "" || checkOnly {
		return &runLog{}, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("the input logPath is %q, which cannot be opened: %v", path, err)
	}
	return &runLog{w: f}, nil
}

func (l *runLog) log(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	task.Log("%s", msg)
	if l.w != nil {
		// shortcut: a write error to the log file is ignored, as the step log has the same line.
		fmt.Fprintf(l.w, "%s %s\r\n", time.Now().UTC().Format(time.RFC3339), msg)
	}
}

func (l *runLog) close() {
	if l.w != nil {
		l.w.Close()
	}
}
