// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

// runner runs argv (no shell), its output going to the step log, and returns the exit code; err is set
// only when it could not run. daemonize detaches it. Tests pass a fake.
type runner func(argv []string, daemonize bool) (code int, err error)

// system is the machine the task works on; root is "/" except in tests.
type system struct {
	root   string
	isRoot bool
	self   int // the task's own process, never matched by pattern
	look   func(string) (string, error)
	run    runner
	sleep  func(time.Duration)
}

// validName is a script file name: no slash, not starting with - or a dot.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+:-]{0,254}$`)

// allLevels are the runlevels, in the order they are reported.
const allLevels = "S0123456"

// bootLevels count when no runlevels are given: the ones a service starts in at boot.
var bootLevels = []string{"S", "2", "3", "4", "5"}

type opts struct {
	name, state         string
	enabled, enabledSet bool
	levels              []string
	sleep               int
	pattern             string
	args                []string
	daemonize           bool
}

func readOpts() (opts, error) {
	var o opts
	var err error
	if o.name, err = task.Required("name"); err != nil {
		return o, err
	}
	if !validName.MatchString(o.name) || strings.Contains(o.name, "..") {
		return o, fmt.Errorf("the input name %q is not a valid script name: use letters, digits and _ . @ + : -, not starting with - or a dot, at most 255", o.name)
	}
	if o.state, err = task.Choice("state", "started", "stopped", "restarted", "reloaded"); err != nil {
		return o, err
	}
	if o.enabled, o.enabledSet, err = task.Bool("enabled"); err != nil {
		return o, err
	}
	seen := map[string]bool{}
	for _, item := range task.List("runlevels") {
		for _, c := range strings.ToUpper(item) {
			l := string(c)
			if !strings.Contains(allLevels, l) {
				return o, fmt.Errorf("the input runlevels has %q: each runlevel is 0 to 6 or S, such as 2,3,4,5", item)
			}
			if !seen[l] {
				seen[l] = true
				o.levels = append(o.levels, l)
			}
		}
	}
	if o.sleep, err = task.Int("sleep", 1); err != nil {
		return o, err
	}
	if o.sleep < 0 || o.sleep > 3600 {
		return o, fmt.Errorf("the input sleep is %d: give 0 to 3600 seconds", o.sleep)
	}
	o.pattern = task.Input("pattern")
	if i := strings.IndexFunc(o.pattern, isControl); i >= 0 {
		return o, errors.New("the input pattern holds a line break or another control character: give text on one line")
	}
	if len(o.pattern) > 4096 {
		return o, errors.New("the input pattern is longer than 4096 bytes")
	}
	a := task.Input("arguments")
	if strings.IndexFunc(a, func(r rune) bool { return isControl(r) && r != ' ' && r != '\t' }) >= 0 {
		return o, errors.New("the input arguments holds a line break or another control character: give the words on one line")
	}
	o.args = strings.Fields(a)
	if o.daemonize, _, err = task.Bool("daemonize"); err != nil {
		return o, err
	}
	switch {
	case len(o.levels) > 0 && !o.enabledSet:
		return o, errors.New("the input runlevels needs enabled: it says where enabled applies")
	case o.state == "" && !o.enabledSet:
		return o, errors.New("nothing to do: set the input state or enabled")
	}
	return o, nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func run(r *task.Run, s *system) error {
	o, err := readOpts()
	if err != nil {
		return err
	}
	script, err := s.script(o.name)
	if err != nil {
		return err
	}
	service, _ := s.look("service")

	// Plan everything before the first change, so a missing tool fails before anything is changed.
	links, err := s.links(o.name)
	if err != nil {
		return err
	}
	enableNeeded := o.enabledSet && !asWanted(links, o.levels, o.enabled)
	var boot *bootTool
	if enableNeeded {
		if boot, err = s.bootTool(o, script); err != nil {
			return err
		}
	}
	running, known := false, false
	if o.state != "" || o.pattern != "" {
		if running, err = s.running(o, script, service); err != nil {
			return err
		}
		known = true
	} else if v, err := s.running(o, script, service); err == nil {
		running, known = v, true // only for the output; a script without status is fine here
	}
	if known {
		task.Log("Service %s: %s", o.name, map[bool]string{true: "running", false: "stopped"}[running])
	}

	if enableNeeded {
		what := map[bool]string{true: "enable", false: "disable"}[o.enabled] + " " + o.name + " at boot"
		if len(o.levels) > 0 {
			what += " in runlevels " + strings.Join(o.levels, ",")
		}
		if !r.CheckOnly && !s.isRoot {
			return errors.New("needs root: run the agent as root")
		}
		err := r.Change(what, func() error {
			if err := boot.apply(s, o, links); err != nil {
				return err
			}
			// The tool's exit code alone is not enough: an LSB header that lacks a runlevel is skipped quietly.
			if links, err = s.links(o.name); err != nil {
				return err
			}
			if !asWanted(links, o.levels, o.enabled) {
				return fmt.Errorf("%s ran, but the service still starts at boot in runlevels %s, not what enabled %v asks for: check the input runlevels and the script's LSB header (Default-Start)",
					boot.name, orAny(levelsWith(links, 'S')), o.enabled)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}

	action := func(verb string) []string {
		var argv []string
		if service != "" {
			argv = []string{service, o.name, verb}
		} else {
			argv = []string{script, verb}
		}
		return append(argv, o.args...)
	}
	do := func(verb string) error {
		code, err := s.run(action(verb), o.daemonize)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("%s exited with %d", strings.Join(action(verb), " "), code)
		}
		return nil
	}
	steps := []string(nil)
	switch {
	case o.state == "started" && !running, o.state == "reloaded" && !running, o.state == "restarted" && !running:
		steps = []string{"start"}
	case o.state == "stopped" && running:
		steps = []string{"stop"}
	case o.state == "restarted":
		steps = []string{"stop", "sleep", "start"}
	case o.state == "reloaded":
		steps = []string{"reload"}
	}
	if steps != nil {
		what := map[string]string{"started": "start", "stopped": "stop", "restarted": "restart", "reloaded": "reload"}[o.state] + " " + o.name
		if steps[0] == "start" && o.state != "started" {
			what += " (it is stopped, so start it)"
		}
		if !r.CheckOnly && !s.isRoot {
			return errors.New("needs root: run the agent as root")
		}
		err := r.Change(what, func() error {
			for _, st := range steps {
				if st == "sleep" {
					s.sleep(time.Duration(o.sleep) * time.Second)
					continue
				}
				if err := do(st); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if !r.CheckOnly {
			running, known = o.state != "stopped", true
		}
	}

	if known {
		task.SetOutput("running", strconv.FormatBool(running))
	}
	task.SetOutput("enabled", strconv.FormatBool(isEnabled(links, o.levels)))
	task.SetOutput("runlevels", strings.Join(levelsWith(links, 'S'), ","))
	return nil
}

// script finds the init script; it must be an executable file.
func (s *system) script(name string) (string, error) {
	for _, dir := range []string{"etc/init.d", "etc/rc.d/init.d"} {
		p := filepath.Join(s.root, dir, name)
		fi, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a file", p)
		}
		if fi.Mode().Perm()&0o111 == 0 {
			return "", fmt.Errorf("the init script %s is not executable", p)
		}
		return p, nil
	}
	return "", fmt.Errorf("the service %s has no script in /etc/init.d on this machine", name)
}

// links maps each runlevel to the kinds of link the service has there: 'S' (start) and 'K' (kill).
// Debian keeps them in /etc/rcN.d, Red Hat in /etc/rc.d/rcN.d with /etc/rcN.d as links to them.
func (s *system) links(name string) (map[string]string, error) {
	re := regexp.MustCompile(`^([SK])[0-9]{2}` + regexp.QuoteMeta(name) + `$`)
	out := map[string]string{}
	for _, l := range allLevels {
		for _, dir := range []string{"etc/rc" + string(l) + ".d", "etc/rc.d/rc" + string(l) + ".d"} {
			ents, err := os.ReadDir(filepath.Join(s.root, dir))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, e := range ents {
				if m := re.FindStringSubmatch(e.Name()); m != nil && !strings.Contains(out[string(l)], m[1]) {
					out[string(l)] += m[1]
				}
			}
		}
	}
	return out, nil
}

// isEnabled: with runlevels given, a start link in every one; without, a start link in any boot runlevel.
func isEnabled(links map[string]string, levels []string) bool {
	if len(levels) == 0 {
		return countStart(links, bootLevels) > 0
	}
	return countStart(links, levels) == len(levels)
}

// isDisabled: no start link in the runlevels given, or in any boot runlevel.
func isDisabled(links map[string]string, levels []string) bool {
	if len(levels) == 0 {
		levels = bootLevels
	}
	return countStart(links, levels) == 0
}

// asWanted tells whether the links already say what enabled asks for.
func asWanted(links map[string]string, levels []string, enabled bool) bool {
	if enabled {
		return isEnabled(links, levels)
	}
	return isDisabled(links, levels)
}

func countStart(links map[string]string, levels []string) int {
	n := 0
	for _, l := range levels {
		if strings.Contains(links[l], "S") {
			n++
		}
	}
	return n
}

func levelsWith(links map[string]string, kind byte) []string {
	var out []string
	for _, l := range allLevels {
		if strings.IndexByte(links[string(l)], kind) >= 0 {
			out = append(out, string(l))
		}
	}
	return out
}

func orAny(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ",")
}

// running tells whether the service runs: by pattern in the process list, else by the script's
// status action and its LSB exit code (0 runs; 1, 2 and 3 do not).
func (s *system) running(o opts, script, service string) (bool, error) {
	if o.pattern != "" {
		return s.findProcess(o.pattern)
	}
	argv := []string{script, "status"}
	if service != "" {
		argv = []string{service, o.name, "status"}
	}
	code, err := s.run(argv, false)
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 1, 2, 3:
		return false, nil
	}
	return false, fmt.Errorf("cannot tell whether %s runs: %s exited with %d, not an LSB status code; set the input pattern to look for its process instead",
		o.name, strings.Join(argv, " "), code)
}

// findProcess looks for pattern in the command line of every process but this one.
func (s *system) findProcess(pattern string) (bool, error) {
	dir := filepath.Join(s.root, "proc")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("read the process list: %w", err)
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == s.self {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "cmdline"))
		if err != nil {
			continue // the process ended, or is not ours to read
		}
		if cmd := strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " ")); strings.Contains(cmd, pattern) {
			// Only the program: the arguments of any process may hold a password or token.
			prog, _, _ := strings.Cut(string(b), "\x00")
			task.Log("Process %d matches the pattern: %s", pid, prog)
			return true, nil
		}
	}
	return false, nil
}

// bootTool is the program that switches the boot links.
type bootTool struct{ name, path string }

func (s *system) bootTool(o opts, script string) (*bootTool, error) {
	if p, err := s.look("update-rc.d"); err == nil {
		header, found := defaultStart(script)
		for _, l := range o.levels {
			if !slices.Contains(bootLevels, l) {
				return nil, fmt.Errorf("the input runlevels has %s: update-rc.d can only switch runlevels S, 2, 3, 4 and 5", l)
			}
			// update-rc.d makes links only where the header says; it cannot enable another runlevel.
			if o.enabled && found && !slices.Contains(header, l) {
				return nil, fmt.Errorf("the input runlevels has %s, which the LSB header of %s does not list in Default-Start (%s): update-rc.d cannot enable it there",
					l, script, orAny(header))
			}
		}
		return &bootTool{"update-rc.d", p}, nil
	}
	if p, err := s.look("chkconfig"); err == nil {
		if slices.Contains(o.levels, "S") {
			return nil, errors.New("the input runlevels has S: chkconfig can only switch runlevels 0 to 6")
		}
		return &bootTool{"chkconfig", p}, nil
	}
	return nil, errors.New("the input enabled needs update-rc.d or chkconfig, and neither is on PATH")
}

// defaultStart reads the runlevels in the Default-Start line of the script's LSB header.
func defaultStart(script string) ([]string, bool) {
	f, err := os.Open(script)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	for line := range strings.Lines(string(b)) {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "#")
		if !ok {
			continue
		}
		if v, ok := strings.CutPrefix(strings.TrimSpace(rest), "Default-Start:"); ok {
			return strings.Fields(strings.ToUpper(v)), true
		}
	}
	return nil, false
}

// apply runs the tool. A script with no links at all is first added with its LSB defaults.
func (b *bootTool) apply(s *system, o opts, links map[string]string) error {
	exec := func(args ...string) error {
		code, err := s.run(append([]string{b.path}, args...), false)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("%s %s exited with %d", b.name, strings.Join(args, " "), code)
		}
		return nil
	}
	none := len(links) == 0
	if b.name == "update-rc.d" {
		if !o.enabled {
			if none {
				return nil
			}
			return exec(append([]string{o.name, "disable"}, o.levels...)...)
		}
		if none {
			if err := exec(o.name, "defaults"); err != nil {
				return err
			}
			if len(o.levels) == 0 {
				return nil
			}
		}
		return exec(append([]string{o.name, "enable"}, o.levels...)...)
	}
	onOff := map[bool]string{true: "on", false: "off"}[o.enabled]
	if none {
		if !o.enabled {
			return nil
		}
		if err := exec("--add", o.name); err != nil {
			return err
		}
	}
	if len(o.levels) > 0 {
		return exec("--level", strings.Join(o.levels, ""), o.name, onOff)
	}
	return exec(o.name, onOff)
}
