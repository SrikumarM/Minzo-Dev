// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs snap with args and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

var errNoSnap = errors.New("snap is not on PATH: LinuxSnap needs snapd installed and running")

// validName is a snap name: lower-case letters, digits and single inner dashes, so never an option.
// shortcut: no instance keys (name_key); allow the _key suffix if parallel installs are ever needed.
var validName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)

// validPart is one track or branch of a channel.
var validPart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

var risks = []string{"stable", "candidate", "beta", "edge"}

// installed is one row of snap list.
type installed struct{ version, rev, tracking string }

func run(r *task.Run, sn runner) error {
	var names []string
	for _, n := range task.List("names") {
		if len(n) > 40 || !validName.MatchString(n) || strings.Contains(n, "--") {
			return fmt.Errorf("the input names holds %q, which is not a snap name: use lower-case letters, digits and single dashes, at most 40, not starting or ending with a dash", n)
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return errors.New("the input names is required")
	}
	state, err := task.Choice("state", "present", "absent", "latest")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	channel, err := normChannel(task.Input("channel"))
	if err != nil {
		return err
	}
	classic, _, err := task.Bool("classic")
	if err != nil {
		return err
	}
	devmode, _, err := task.Bool("devmode")
	if err != nil {
		return err
	}
	if classic && devmode {
		return errors.New("the inputs classic and devmode cannot both be true")
	}
	if state == "absent" && channel != "" {
		return errors.New("the input channel applies only when state is present or latest, not absent")
	}

	sn = explained(sn)
	out, err := sn("list", "--unicode=never", "--color=never")
	switch {
	case errors.Is(err, errNoSnap) && r.CheckOnly:
		// Without snap no snap is installed, so report what a real run would do; it fails at its first change.
		task.Warning("snap is not on PATH, so snapd is not installed: a real run fails unless it is installed first")
	case err != nil:
		return err
	}
	have := parseList(out)
	var here, missing []string
	for _, n := range names {
		if s, ok := have[n]; ok {
			here = append(here, n)
			task.Log("Installed: %s %s (revision %s, tracking %s)", n, s.version, s.rev, s.tracking)
		} else {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		task.Log("Not installed: %s", strings.Join(missing, ", "))
	}

	if state == "absent" {
		if len(here) == 0 {
			return nil
		}
		return r.Change("remove "+strings.Join(here, " "), func() error {
			_, err := sn(append([]string{"remove", "--"}, here...)...)
			return err
		})
	}

	// Read the updates before changing anything.
	var updates []string
	if state == "latest" && len(here) > 0 {
		out, err := sn("refresh", "--list")
		if err != nil {
			return err
		}
		for line := range strings.Lines(out) {
			if f := strings.Fields(line); len(f) > 0 && slices.Contains(here, f[0]) {
				updates = append(updates, f[0])
			}
		}
	}

	// One call per snap: snap takes --channel, --classic and --devmode with a single name only.
	for _, n := range missing {
		args, what := []string{"install"}, "install "+n
		if channel != "" {
			args, what = append(args, "--channel="+channel), what+" from "+channel
		}
		if classic {
			args, what = append(args, "--classic"), what+" (classic)"
		}
		if devmode {
			args, what = append(args, "--devmode"), what+" (devmode)"
		}
		if err := r.Change(what, func() error { _, err := sn(append(args, "--", n)...); return err }); err != nil {
			return err
		}
	}
	for _, n := range here {
		// shortcut: a tracking channel snap list shortens with "..." never matches; read snap info if one shows up.
		if tracking := have[n].tracking; channel != "" && normTracking(tracking) != channel {
			if err := r.Change("switch "+n+" from "+tracking+" to "+channel, func() error {
				_, err := sn("refresh", "--channel="+channel, "--", n)
				return err
			}); err != nil {
				return err
			}
		} else if slices.Contains(updates, n) {
			if err := r.Change("refresh "+n, func() error { _, err := sn("refresh", "--", n); return err }); err != nil {
				return err
			}
		}
	}
	return nil
}

// explained turns snapd's terse failures into what to fix on the agent's machine.
func explained(sn runner) runner {
	return func(args ...string) (string, error) {
		out, err := sn(args...)
		switch {
		case err == nil, errors.Is(err, errNoSnap):
		case strings.Contains(err.Error(), "cannot communicate with server"):
			err = fmt.Errorf("snapd is not running on this machine (start it with systemctl start snapd.socket): %w", err)
		case strings.Contains(err.Error(), "access denied"):
			err = fmt.Errorf("this change needs root: run the agent as root: %w", err)
		}
		return out, err
	}
}

// parseList reads snap list: a header, then name, version, revision, tracking, publisher and notes.
// Nothing installed prints only a message on stderr, so an empty output is an empty list.
func parseList(out string) map[string]installed {
	m := map[string]installed{}
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) >= 4 && f[0] != "Name" {
			m[f[0]] = installed{f[1], f[2], f[3]}
		}
	}
	return m
}

// normChannel writes a channel in full as track/risk[/branch]: stable is latest/stable, 1.2 is
// 1.2/stable and edge/fix is latest/edge/fix, as snapd reads them.
func normChannel(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	bad := fmt.Errorf("the input channel is %q, not a channel such as latest/stable, 1.2/edge or stable", s)
	risk := func(x string) bool { return slices.Contains(risks, x) }
	p := strings.Split(s, "/")
	switch {
	case len(p) == 1 && risk(p[0]):
		p = []string{"latest", p[0]}
	case len(p) == 1:
		p = []string{p[0], "stable"}
	case len(p) == 2 && risk(p[0]) && !risk(p[1]):
		p = []string{"latest", p[0], p[1]}
	case len(p) > 3:
		return "", bad
	}
	if !risk(p[1]) {
		return "", bad
	}
	for _, x := range p {
		if !validPart.MatchString(x) {
			return "", bad
		}
	}
	return strings.Join(p, "/"), nil
}

// normTracking is the tracking column in full; "-" (a snap installed from a file) matches no channel.
func normTracking(s string) string {
	if c, err := normChannel(s); err == nil {
		return c
	}
	return s
}
