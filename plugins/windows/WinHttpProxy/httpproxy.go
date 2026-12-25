// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/proxylist"
	"minzo.dev/plugins/windows/internal/ready"
)

// setting is a WinHTTP proxy setting; proxy "" means direct access, which has no bypass list.
type setting struct{ proxy, bypass string }

func (s setting) String() string {
	switch {
	case s.proxy == "":
		return "direct access"
	case s.bypass == "":
		return fmt.Sprintf("proxy %q", s.proxy)
	}
	return fmt.Sprintf("proxy %q bypassing %q", s.proxy, s.bypass)
}

// winhttp reads and sets the machine's WinHTTP proxy; Set is the only call that changes anything.
type winhttp interface {
	Get() (setting, error)
	// IE reads the fixed proxy of the Internet Options of the account the agent runs as.
	IE() (setting, error)
	Set(setting) error
	// Ready fails when the agent cannot set the proxy; it is checked before the change, so a refused step reports none.
	Ready() error
}

var errAdmin = errors.New("this change needs an agent running as administrator")

func run(r *task.Run, open func() winhttp) error {
	source, err := task.Choice("source", "ie")
	if err != nil {
		return err
	}
	var want setting
	if p := task.Input("proxy"); p != "" {
		if want.proxy, err = proxylist.Proxy("proxy", p); err != nil {
			return err
		}
	}
	if want.bypass, err = proxylist.Bypass("bypass"); err != nil {
		return err
	}
	switch {
	case source != "" && (want.proxy != "" || want.bypass != ""):
		return errors.New("the input source cannot be used with the inputs proxy or bypass")
	case want.bypass != "" && want.proxy == "":
		return errors.New("the input bypass needs the input proxy")
	}
	w := open()
	if source == "ie" {
		if want, err = w.IE(); err != nil {
			return err
		}
		task.Log("The Internet Options of the agent's account have %s", want)
	}
	cur, err := w.Get()
	if err != nil {
		return err
	}
	if cur == want {
		task.Log("The WinHTTP proxy is already %s", want)
		return nil
	}
	return ready.Change(r, fmt.Sprintf("set the WinHTTP proxy from %s to %s", cur, want), w.Ready, func() error { return w.Set(want) })
}
