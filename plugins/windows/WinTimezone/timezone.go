// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// dstOff is the suffix tzutil uses for a time zone with daylight saving time turned off.
const dstOff = "_dstoff"

// zone is one time zone known to the machine: its id as Windows writes it, and whether its rule has
// daylight saving time.
type zone struct {
	ID  string
	DST bool
}

// clock reads and sets the machine's time zone. Current returns the id as tzutil /g prints it, with
// _dstoff when daylight saving time is off; Set takes the same form.
type clock interface {
	Zones() ([]zone, error)
	Current() (string, error)
	Set(id string) error
}

func run(r *task.Run, c clock) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	base, off, err := parseName(name)
	if err != nil {
		return err
	}
	zones, err := c.Zones()
	if err != nil {
		return err
	}
	z, ok := find(zones, base)
	if !ok {
		return fmt.Errorf("the input name is %q; no time zone with that id is on this machine (tzutil /l lists them), give one such as UTC or Singapore Standard Time", name)
	}
	if off && !z.DST {
		return fmt.Errorf("the input name is %q; %s has no daylight saving time to turn off, give %s without %s", name, z.ID, z.ID, dstOff)
	}
	want := z.ID
	if off {
		want += dstOff
	}
	cur, err := c.Current()
	if err != nil {
		return err
	}
	task.Log("Time zone: %s", cur)
	task.SetOutput("previous", cur)
	if strings.EqualFold(cur, want) {
		return nil
	}
	return r.Change(fmt.Sprintf("set the time zone from %s to %s", cur, want), func() error {
		if err := c.Set(want); err != nil {
			return err
		}
		now, err := c.Current()
		if err != nil {
			return err
		}
		if !strings.EqualFold(now, want) {
			return fmt.Errorf("tzutil set %s, but the time zone is now %s", want, now)
		}
		return nil
	})
}

// parseName checks the input name, before anything is read, and splits off the _dstoff suffix. An id
// holds letters, digits, spaces and . + - ( ) only, and starts with a letter or digit.
func parseName(name string) (base string, off bool, err error) {
	if err := check.Line("name", name); err != nil {
		return "", false, err
	}
	if len(name) > 128 {
		return "", false, fmt.Errorf("the input name is %d characters long; a time zone id has at most 128", len(name))
	}
	base = name
	if len(name) > len(dstOff) && strings.EqualFold(name[len(name)-len(dstOff):], dstOff) {
		base, off = name[:len(name)-len(dstOff)], true
	}
	bad := strings.ContainsFunc(base, func(c rune) bool {
		return !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.ContainsRune(" .+-()", c))
	})
	if bad || !alnum(base[0]) || base != strings.TrimSpace(base) {
		return "", false, fmt.Errorf("the input name is %q; give the time zone id, such as UTC or Singapore Standard Time, not its display name: letters, digits, spaces and . + - ( ) only, starting with a letter or digit, and %s only at the end", name, dstOff)
	}
	return base, off, nil
}

func alnum(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' }

// find looks an id up without case, as Windows does.
func find(zones []zone, id string) (zone, bool) {
	for _, z := range zones {
		if strings.EqualFold(z.ID, id) {
			return z, true
		}
	}
	return zone{}, false
}
