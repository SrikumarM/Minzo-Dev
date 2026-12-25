// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/ready"
)

// errNoRights is what ProfileDiffs returns when the agent may not load the default profile.
var errNoRights = errors.New("reading the default user profile needs an agent running as administrator")

// machine is the regional settings. The Set calls and CopyToProfiles change the machine; the rest only read.
type machine interface {
	ValidGeo(id int) bool
	ValidLocale(name string) bool
	Geo() (int, error)
	SetGeo(id int) error
	Format() (string, error)
	SetFormat(name string) error
	// SystemLocale returns the system locale set for the next start, and the one in use now.
	SystemLocale() (next, now string, err error)
	SetSystemLocale(name string) error
	// ProfileDiffs names each profile whose regional values differ from the agent account's, with how many.
	ProfileDiffs() ([]string, error)
	CopyToProfiles() error
	// Elevated tells whether the agent runs as administrator, which SetSystemLocale and CopyToProfiles need.
	Elevated() bool
}

var (
	errLocaleAdmin = errors.New("changing the system locale needs an agent running as administrator")
	errCopyAdmin   = errors.New("copying the regional settings needs an agent running as administrator")
)

// admin is the check, before the change counts, of a change only an administrator may make.
func admin(m machine, notAdmin error) func() error {
	return func() error {
		if !m.Elevated() {
			return notAdmin
		}
		return nil
	}
}

type opener func() (machine, error)

// localeRe is the shape of a culture name such as en-GB, zh-Hans-CN or de-DE_phoneb.
var localeRe = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*(_[A-Za-z]{1,10})?$`)

func locale(input string) (string, error) {
	v := task.Input(input)
	if v != "" && (len(v) > 84 || !localeRe.MatchString(v)) {
		return "", fmt.Errorf("the input %s is %q; give a culture name such as en-GB or de-DE", input, v)
	}
	return v, nil
}

func run(r *task.Run, open opener) error {
	geo := 0
	if v := task.Input("location"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("the input location is %q; give a Windows geographical id, a whole number such as 244", v)
		}
		geo = n
	}
	format, err := locale("format")
	if err != nil {
		return err
	}
	system, err := locale("unicodeLanguage")
	if err != nil {
		return err
	}
	cp, _, err := task.Bool("copySettings")
	if err != nil {
		return err
	}
	if geo == 0 && format == "" && system == "" && !cp {
		return errors.New("give at least one of the inputs location, format, unicodeLanguage and copySettings")
	}
	m, err := open()
	if err != nil {
		return err
	}
	switch {
	case geo != 0 && !m.ValidGeo(geo):
		return fmt.Errorf("the input location is %d, which Windows does not know as a geographical id", geo)
	case format != "" && !m.ValidLocale(format):
		return fmt.Errorf("the input format is %q, which is not a culture this Windows knows", format)
	case system != "" && !m.ValidLocale(system):
		return fmt.Errorf("the input unicodeLanguage is %q, which is not a culture this Windows knows", system)
	}

	if geo != 0 {
		cur, err := m.Geo()
		if err != nil {
			return err
		}
		if cur != geo {
			if err := r.Change(fmt.Sprintf("set the home location from %d to %d", cur, geo), func() error { return m.SetGeo(geo) }); err != nil {
				return err
			}
		}
	}
	if format != "" {
		cur, err := m.Format()
		if err != nil {
			return err
		}
		if !strings.EqualFold(cur, format) {
			if err := r.Change(fmt.Sprintf("set the regional format from %s to %s", cur, format), func() error { return m.SetFormat(format) }); err != nil {
				return err
			}
		}
	}
	next, now, err := m.SystemLocale()
	if err != nil {
		return err
	}
	if system != "" && !strings.EqualFold(next, system) {
		if err := ready.Change(r, fmt.Sprintf("set the system locale from %s to %s, from the next restart", next, system), admin(m, errLocaleAdmin), func() error { return m.SetSystemLocale(system) }); err != nil {
			return err
		}
		next = system
	}
	restart := !strings.EqualFold(next, now)
	if cp {
		copied, err := copyProfiles(r, m)
		if err != nil {
			return err
		}
		restart = restart || copied
	}
	if restart {
		task.Warning("A restart is needed for the new regional settings to take full effect; this task does not restart the machine")
	}
	task.SetOutput("rebootRequired", strconv.FormatBool(restart))
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

// copyProfiles copies the agent account's settings to the other profiles when they differ.
func copyProfiles(r *task.Run, m machine) (bool, error) {
	if r.CheckOnly && r.Changed {
		task.Log("Check only compares the profiles with the settings as they are now, before the changes above")
	}
	diffs, err := m.ProfileDiffs()
	if errors.Is(err, errNoRights) && r.CheckOnly {
		task.Warning("Check only cannot load the default user profile without administrator rights, so it does not compare it")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(diffs) == 0 {
		task.Log("The welcome screen and the default user profile already have the agent account's regional settings")
		return false, nil
	}
	return true, ready.Change(r, "copy the regional settings to "+strings.Join(diffs, " and "), admin(m, errCopyAdmin), m.CopyToProfiles)
}

// regValue is one registry value, its type and raw bytes.
type regValue struct {
	Type uint32
	Data []byte
}

// diffValues lists, sorted, the names in src that dst lacks or holds with another type or other data.
// Values only dst has are kept: a copy adds and overwrites, it never deletes.
func diffValues(src, dst map[string]regValue) []string {
	var out []string
	for k, v := range src {
		if d, ok := dst[k]; !ok || d.Type != v.Type || !bytes.Equal(d.Data, v.Data) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
