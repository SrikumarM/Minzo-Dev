// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/proxylist"
	"minzo.dev/plugins/windows/internal/ready"
)

// setting is the proxy part of Internet Options for one connection. An empty autoConfigURL or proxy is
// turned off; bypass is only kept with a proxy.
type setting struct {
	autoDetect                   bool
	autoConfigURL, proxy, bypass string
}

func (s setting) String() string {
	parts := []string{"auto-detect off", "no setup script", "no proxy"}
	if s.autoDetect {
		parts[0] = "auto-detect on"
	}
	if s.autoConfigURL != "" {
		parts[1] = fmt.Sprintf("setup script %q", s.autoConfigURL)
	}
	if s.proxy != "" {
		parts[2] = fmt.Sprintf("proxy %q", s.proxy)
		if s.bypass != "" {
			parts[2] += fmt.Sprintf(" bypassing %q", s.bypass)
		}
	}
	return strings.Join(parts, ", ")
}

// inet reads and sets the Internet Options proxy of the agent's account; conn "" means the LAN settings.
// Set is the only call that changes anything.
type inet interface {
	// Connections lists the dial-up and VPN connections.
	Connections() ([]string, error)
	Get(conn string) (setting, error)
	Set(conn string, s setting) error
	// Ready fails when this Windows cannot set the proxy; it is checked before the change, so a refused step reports none.
	Ready() error
}

// maxConnection is the longest connection name Windows takes.
const maxConnection = 256

func run(r *task.Run, open func() inet) error {
	var want setting
	var set bool
	var err error
	if want.autoDetect, set, err = task.Bool("autoDetect"); err != nil {
		return err
	}
	if !set {
		want.autoDetect = true
	}
	if v := task.Input("autoConfigUrl"); v != "" {
		if want.autoConfigURL, err = configURL(v); err != nil {
			return err
		}
	}
	if v := task.Input("proxy"); v != "" {
		if want.proxy, err = proxylist.Proxy("proxy", v); err != nil {
			return err
		}
	}
	if want.bypass, err = proxylist.Bypass("bypass"); err != nil {
		return err
	}
	if want.bypass != "" && want.proxy == "" {
		return errors.New("the input bypass needs the input proxy")
	}
	conn := task.Input("connection")
	if err := check.Line("connection", conn); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(conn); n > maxConnection {
		return fmt.Errorf("the input connection has %d characters; at most %d are allowed", n, maxConnection)
	}
	in := open()
	where := "the LAN settings"
	if conn != "" {
		names, err := in.Connections()
		if err != nil {
			return err
		}
		found := ""
		for _, n := range names {
			if strings.EqualFold(n, conn) {
				found = n
			}
		}
		if found == "" {
			return fmt.Errorf("the input connection is %q; no dial-up or VPN connection has that name (there are %d: %s)", conn, len(names), strings.Join(names, ", "))
		}
		conn, where = found, fmt.Sprintf("the connection %q", found)
	}
	cur, err := in.Get(conn)
	if err != nil {
		return err
	}
	if cur == want {
		task.Log("The proxy of %s is already %s", where, want)
		return nil
	}
	return ready.Change(r, fmt.Sprintf("set the proxy of %s from %s to %s", where, cur, want), in.Ready, func() error { return in.Set(conn, want) })
}

// configURL checks the setup script URL: http or https with a host, or file; no spaces or credentials.
func configURL(v string) (string, error) {
	bad := fmt.Errorf("the input autoConfigUrl is %q; give the http, https or file URL of a proxy setup script, such as http://wpad.example.com/proxy.pac", v)
	if check.Line("autoConfigUrl", v) != nil || strings.ContainsAny(v, " \"<>`|^{}") || len(v) > 2048 {
		return "", bad
	}
	u, err := url.Parse(v)
	if err != nil || u.User != nil {
		return "", bad
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") {
			return "", bad
		}
	case "file":
	default:
		return "", bad
	}
	return v, nil
}
