// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// profile is one firewall profile as Get-NetFirewallProfile shows it: Enabled is True, False or NotConfigured;
// the actions are Allow, Block or NotConfigured.
type profile struct {
	Name     string `json:"name"`
	Enabled  string `json:"enabled"`
	Inbound  string `json:"inbound"`
	Outbound string `json:"outbound"`
}

// The parameters of Set-NetFirewallProfile this task sets; the only keys Set gets.
const (
	paramEnabled  = "Enabled"
	paramInbound  = "DefaultInboundAction"
	paramOutbound = "DefaultOutboundAction"
)

// firewall reads the profiles and changes one. Set is the only call that changes anything.
type firewall interface {
	Profiles() ([]profile, error)
	Set(name string, params map[string]string) error
}

type opener func() (firewall, error)

var allProfiles = []string{"Domain", "Private", "Public"}

func run(r *task.Run, open opener) error {
	var names []string
	for _, p := range task.List("profiles") {
		i := slices.IndexFunc(allProfiles, func(n string) bool { return strings.EqualFold(n, p) })
		if i < 0 {
			return fmt.Errorf("the input profiles holds %q, not one of Domain, Private or Public", p)
		}
		if !slices.Contains(names, allProfiles[i]) {
			names = append(names, allProfiles[i])
		}
	}
	if len(names) == 0 {
		names = allProfiles
	}
	state, err := task.Choice("state", "enabled", "disabled")
	if err != nil {
		return err
	}
	actions := []string{"allow", "block", "notConfigured"}
	inbound, err := task.Choice("inboundAction", actions...)
	if err != nil {
		return err
	}
	outbound, err := task.Choice("outboundAction", actions...)
	if err != nil {
		return err
	}
	if state == "" && inbound == "" && outbound == "" {
		return errors.New("nothing to manage: give the input state, inboundAction or outboundAction")
	}
	want := map[string]string{}
	if state != "" {
		want[paramEnabled] = map[string]string{"enabled": "True", "disabled": "False"}[state]
	}
	action := map[string]string{"allow": "Allow", "block": "Block", "notConfigured": "NotConfigured"}
	if inbound != "" {
		want[paramInbound] = action[inbound]
	}
	if outbound != "" {
		want[paramOutbound] = action[outbound]
	}

	fw, err := open()
	if err != nil {
		return err
	}
	cur, err := fw.Profiles()
	if err != nil {
		return err
	}
	for _, name := range names {
		i := slices.IndexFunc(cur, func(p profile) bool { return strings.EqualFold(p.Name, name) })
		if i < 0 {
			return fmt.Errorf("the firewall profile %s is not on this machine", name)
		}
		have := map[string]string{paramEnabled: cur[i].Enabled, paramInbound: cur[i].Inbound, paramOutbound: cur[i].Outbound}
		set := map[string]string{}
		var notes []string
		for _, k := range []string{paramEnabled, paramInbound, paramOutbound} {
			if v, ok := want[k]; ok && !strings.EqualFold(have[k], v) {
				set[k] = v
				notes = append(notes, fmt.Sprintf("%s from %s to %s", k, have[k], v))
			}
		}
		if len(set) == 0 {
			task.Log("The %s profile is already as wanted", name)
			continue
		}
		if set[paramEnabled] == "False" {
			task.Warning("Turning the firewall off for the " + name + " profile")
		}
		if err := r.Change(fmt.Sprintf("set the %s profile: %s", name, strings.Join(notes, ", ")),
			func() error { return fw.Set(name, set) }); err != nil {
			return err
		}
	}
	return nil
}
