// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// runner runs timedatectl with args and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

const zoneinfo = "/usr/share/zoneinfo"

// validName is a relative zone path: no segment starts with . or -, so no "..", no hidden files, no options.
var validName = regexp.MustCompile(`^[A-Za-z0-9_+][A-Za-z0-9_+.-]*(/[A-Za-z0-9_+][A-Za-z0-9_+.-]*)*$`)

// rtc maps the hwclock choice to what timedatectl show answers for LocalRTC and what set-local-rtc takes.
var rtc = map[string][2]string{"UTC": {"no", "0"}, "local": {"yes", "1"}}

// run sets the zone. root is "/" (a test folder in tests), euid the agent's user id, systemd whether
// systemd runs (then timedatectl makes the change, else the task relinks /etc/localtime itself).
func run(r *task.Run, root string, euid int, systemd bool, tdc runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if len(name) > 255 || !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a time zone name: use an IANA name such as Asia/Singapore or UTC (letters, digits, _ + - . and /, no part starting with . or -)", name)
	}
	hwclock, err := task.Choice("hwclock", "UTC", "local")
	if err != nil {
		return err
	}
	if err := checkZone(root, name); err != nil {
		return err
	}
	if hwclock != "" && !systemd {
		return errors.New("the input hwclock needs systemd (timedatectl set-local-rtc), which does not run on this machine, so leave hwclock empty")
	}

	// Read everything before the first change, so a failed read leaves nothing half done.
	etc := filepath.Join(root, "etc")
	linked, target := linkZone(etc)
	task.Log("Time zone: %s", current(etc, linked, target, systemd, tdc))
	localRTC := ""
	if hwclock != "" {
		out, err := tdc("show", "-p", "LocalRTC", "--value")
		if err != nil {
			return err
		}
		localRTC = strings.TrimSpace(out)
		task.Log("Hardware clock keeps local time: %s", localRTC)
	}

	// change checks root, and timedatectl when the change uses it, before r.Change: a run that cannot make
	// the change does not report one.
	change := func(what string, usesTdc bool, apply func() error) error {
		if !r.CheckOnly {
			if euid != 0 {
				return errors.New("changing the time zone needs root: run the agent as root")
			}
			if usesTdc && !hasTimedatectl() {
				return errNoTimedatectl
			}
		}
		return r.Change(what, apply)
	}
	if linked != name {
		err := change("set the time zone to "+name, systemd, func() error {
			if systemd {
				_, err := tdc("set-timezone", "--", name)
				return err
			}
			return relink(etc, zoneinfo+"/"+name)
		})
		if err != nil {
			return err
		}
	}
	// Read after the link change: timedatectl may have written it already.
	tzFile := filepath.Join(etc, "timezone")
	if data, err := os.ReadFile(tzFile); err == nil && strings.TrimSpace(string(data)) != name {
		if err := change("write "+name+" to /etc/timezone", false, func() error { return textfile.Write(tzFile, []byte(name+"\n")) }); err != nil {
			return err
		}
	}
	if hwclock != "" && localRTC != rtc[hwclock][0] {
		return change("set the hardware clock to "+hwclock, true, func() error {
			_, err := tdc("set-local-rtc", rtc[hwclock][1])
			return err
		})
	}
	return nil
}

// checkZone fails unless root/usr/share/zoneinfo/name is a zone file (followed through links, as distros
// link old names to new ones), so tables such as zone.tab or tzdata.zi are refused too.
func checkZone(root, name string) error {
	p := filepath.Join(root, filepath.FromSlash(zoneinfo), filepath.FromSlash(name))
	fi, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("the input name %q is not a time zone on this machine: %s/%s does not exist (is the tzdata package installed?)", name, zoneinfo, name)
	}
	magic := make([]byte, 4)
	if fi.Mode().IsRegular() {
		if f, err := os.Open(p); err == nil {
			_, err = io.ReadFull(f, magic)
			f.Close()
		}
	}
	if string(magic) != "TZif" {
		return fmt.Errorf("the input name %q is not a time zone: %s/%s is not a zone file", name, zoneinfo, name)
	}
	return nil
}

// linkZone is the zone /etc/localtime links to, "" when it is no link into zoneinfo, and the link's target.
func linkZone(etc string) (zone, target string) {
	p := filepath.Join(etc, "localtime")
	if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return "", ""
	}
	t, err := os.Readlink(p)
	if err != nil {
		return "", ""
	}
	t = filepath.ToSlash(t)
	if !path.IsAbs(t) {
		t = path.Join("/etc", t)
	}
	zone, _ = strings.CutPrefix(path.Clean(t), zoneinfo+"/")
	if zone == path.Clean(t) {
		zone = ""
	}
	return zone, t
}

// current names the zone in use, for the log only: the link, else /etc/timezone, else timedatectl.
func current(etc, linked, target string, systemd bool, tdc runner) string {
	switch {
	case linked != "":
		return linked
	case target != "":
		return "/etc/localtime links to " + target
	}
	if data, err := os.ReadFile(filepath.Join(etc, "timezone")); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data)) + " (from /etc/timezone; /etc/localtime is no link into " + zoneinfo + ")"
	}
	if systemd {
		if out, err := tdc("show", "-p", "Timezone", "--value"); err == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out) + " (from timedatectl)"
		}
	}
	return "unknown (/etc/localtime is no link into " + zoneinfo + ")"
}

// relink points /etc/localtime at target atomically: a new link beside it, renamed over it.
func relink(etc, target string) error {
	tmp := filepath.Join(etc, fmt.Sprintf(".localtime.mz-%d", os.Getpid()))
	os.Remove(tmp) // a leftover of an earlier run killed between the two steps
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(etc, "localtime")); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
