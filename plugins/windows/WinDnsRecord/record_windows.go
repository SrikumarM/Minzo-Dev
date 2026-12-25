// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/role"
)

type winServer struct{}

func open() server { return winServer{} }

func script(code string) winps.Script {
	return winps.Script{Code: code, Module: "DnsServer", Feature: "DNS Server Tools (RSAT-DNS-Server)"}
}

func params(s rrset, extra map[string]any) map[string]any {
	p := map[string]any{"zone": s.Zone, "scope": s.Scope, "name": s.Name, "type": s.Type}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

// Role checks for the DNS service: on a client with the admin tools the module exists, but no server answers.
func (winServer) Role() error { return role.Needs("DNS", "the DNS Server role") }

func (winServer) Records(s rrset) ([]record, error) {
	var recs []record
	if err := winps.Run(script(readScript), params(s, nil), &recs); err != nil {
		return nil, fmt.Errorf("read the %s records of %s in %s: %w", s.Type, s.Name, s.Zone, err)
	}
	return recs, nil
}

func (winServer) Add(s rrset, recs []spec, opt addOptions) error {
	return change(addScript, params(s, map[string]any{"add": recs, "ttl": opt.TTL, "aging": opt.Aging, "anyCanUpdate": opt.AnyCanUpdate}))
}

func (winServer) Remove(s rrset, keys []string) error {
	return change(removeScript, params(s, map[string]any{"keys": keys}))
}

func (winServer) SetTTL(s rrset, keys []string, ttl int) error {
	return change(ttlScript, params(s, map[string]any{"keys": keys, "ttl": ttl}))
}

func (winServer) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing DNS records needs an agent running as administrator")
	}
	return nil
}

func change(code string, p map[string]any) error {
	return winps.Run(script(code), p, nil)
}
