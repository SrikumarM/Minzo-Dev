// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"regexp"
	"strconv"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// hostName is a DNS name or a NetBIOS name; an IP address is checked with net.ParseIP.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_.-]{0,252})$`)

// unit is one second of the timeout, delay and sleep inputs; tests make it shorter.
var unit = time.Second

func run(checkOnly bool) error {
	host := task.Input("host")
	if host == "" {
		host = "127.0.0.1"
	}
	port, err := task.Int("port", 0)
	if err != nil {
		return err
	}
	path, search := task.Input("path"), task.Input("search")
	portState, err := task.Choice("portState", "started", "stopped")
	if err != nil {
		return err
	}
	pathState, err := task.Choice("pathState", "present", "absent")
	if err != nil {
		return err
	}
	secs := map[string]int{}
	for _, in := range []struct {
		name     string
		def, min int
	}{{"timeout", 300, 0}, {"delay", 0, 0}, {"sleep", 1, 1}} {
		if secs[in.name], err = task.Int(in.name, in.def); err != nil {
			return err
		}
		if secs[in.name] < in.min {
			return fmt.Errorf("the input %s is %d, not %d or more", in.name, secs[in.name], in.min)
		}
		// More would overflow the time.Duration the wait is counted in.
		if secs[in.name] > math.MaxInt32 {
			return fmt.Errorf("the input %s is %d, more than %d", in.name, secs[in.name], math.MaxInt32)
		}
	}

	var what string
	var holds func(deadline time.Time) bool
	switch {
	case (task.Input("port") != "") == (path != ""):
		return errors.New("give either the input port or the input path")
	case path == "" && net.ParseIP(host) == nil && !hostName.MatchString(host):
		return fmt.Errorf("the input host is %q; give a host name or an IP address", host)
	case path == "" && (port < 1 || port > 65535):
		return fmt.Errorf("the input port is %d, not between 1 and 65535", port)
	case path == "" && search != "":
		return errors.New("the input search needs the input path")
	case path == "":
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		open := portState != "stopped"
		what = map[bool]string{true: addr + " to accept connections", false: addr + " to refuse connections"}[open]
		holds = func(deadline time.Time) bool {
			// Each try waits at most 1s, so a closed port that drops packets is not waited on forever.
			c, err := net.DialTimeout("tcp", addr, min(max(time.Until(deadline), 100*time.Millisecond), time.Second))
			if err == nil {
				c.Close()
			}
			return (err == nil) == open
		}
	case search != "":
		if pathState == "absent" {
			return errors.New("the input search needs path state present")
		}
		// (?m): ^ and $ match at each line, as a log is searched line by line
		re, err := regexp.Compile("(?m)" + search)
		if err != nil {
			return fmt.Errorf("the input search is not a valid regular expression: %w", err)
		}
		what = fmt.Sprintf("%s to contain a match for %q", path, search)
		holds = func(time.Time) bool {
			data, err := os.ReadFile(path)
			return err == nil && re.Match(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		}
	default:
		exists := pathState != "absent"
		what = map[bool]string{true: path + " to exist", false: path + " to be removed"}[exists]
		holds = func(time.Time) bool {
			_, err := os.Stat(path)
			return (err == nil) == exists
		}
	}

	if path != "" {
		if err := check.Path("path", path); err != nil {
			return err
		}
	}
	if checkOnly {
		// Check once and never fail: in a dry run the step that would make it hold has changed nothing.
		now := map[bool]string{true: "it holds now", false: "it does not hold now"}[holds(time.Now().Add(time.Second))]
		task.Log("Would wait up to %ds for %s (checkOnly); %s", secs["timeout"], what, now)
		return nil
	}
	task.Log("Waiting up to %ds for %s", secs["timeout"], what)
	time.Sleep(time.Duration(secs["delay"]) * unit)
	start := time.Now()
	deadline := start.Add(time.Duration(secs["timeout"]) * unit)
	for {
		if holds(deadline) {
			task.Log("Done after %s: %s", time.Since(start).Round(time.Millisecond), what)
			return nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return fmt.Errorf("timed out after %ds waiting for %s", secs["timeout"], what)
		}
		time.Sleep(min(time.Duration(secs["sleep"])*unit, left))
	}
}
