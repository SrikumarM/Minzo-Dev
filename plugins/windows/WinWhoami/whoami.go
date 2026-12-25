// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// account is a SID and what LookupAccountSid gives for it; Name is empty when it has no name, as a logon SID.
type account struct {
	SID, Name, Domain string
	Use               uint32 // SID_NAME_USE
}

type group struct {
	account
	Attributes uint32 // SE_GROUP_*
}

type privilege struct {
	Name       string
	Attributes uint32 // SE_PRIVILEGE_*
}

// session is the logon session the token belongs to, from LsaGetLogonSessionData.
type session struct {
	UserName, LogonDomain, AuthPackage, LogonServer, DNSDomain, UPN string
	LogonType, Session                                              uint32
	LogonTime                                                       int64 // FILETIME: 100 ns steps since 1601
}

// token is what the agent's process token says, numbers as Windows gives them.
type token struct {
	User               account
	Groups             []group
	Privileges         []privilege
	Label              account // the integrity level SID, S-1-16-<level>
	LogonID            uint64
	TokenType          uint32 // 1 primary, 2 impersonation
	ImpersonationLevel uint32
	Elevated           bool
	ElevationType      uint32 // 1 default, 2 full, 3 limited
	Session            *session
	SessionErr         error
	Rights             []string
	RightsErr          error
}

type reader interface{ Token() (token, error) }

var useNames = map[uint32]string{1: "user", 2: "group", 3: "domain", 4: "alias", 5: "wellKnownGroup", 6: "deletedAccount",
	7: "invalid", 8: "unknown", 9: "computer", 10: "label", 11: "logonSession"}

var logonTypes = map[uint32]string{0: "system", 2: "interactive", 3: "network", 4: "batch", 5: "service", 7: "unlock",
	8: "networkCleartext", 9: "newCredentials", 10: "remoteInteractive", 11: "cachedInteractive",
	12: "cachedRemoteInteractive", 13: "cachedUnlock"}

var groupAttrs = []struct {
	bit  uint32
	name string
}{{0x1, "mandatory"}, {0x2, "enabledByDefault"}, {0x4, "enabled"}, {0x8, "owner"}, {0x10, "useForDenyOnly"},
	{0x20, "integrity"}, {0x40, "integrityEnabled"}, {0x20000000, "resource"}, {0xC0000000, "logonId"}}

// integrityLevels by the last part of the label SID.
var integrityLevels = map[string]string{"0": "untrusted", "4096": "low", "8192": "medium", "8448": "mediumPlus",
	"12288": "high", "16384": "system", "20480": "protected"}

func named(m map[uint32]string, n uint32) string {
	if s, ok := m[n]; ok {
		return s
	}
	return strconv.FormatUint(uint64(n), 10)
}

func attrs(a uint32) []string {
	out := []string{}
	for _, g := range groupAttrs {
		if a&g.bit == g.bit {
			out = append(out, g.name)
			a &^= g.bit
		}
	}
	if a != 0 {
		out = append(out, fmt.Sprintf("0x%X", a))
	}
	return out
}

// privilegeState is enabled, enabled-by-default (on unless a program turns it off) or disabled.
func privilegeState(a uint32) string {
	switch {
	case a&0x2 == 0:
		return "disabled"
	case a&0x1 != 0:
		return "enabled-by-default"
	}
	return "enabled"
}

func integrity(sid string) string {
	rid, ok := strings.CutPrefix(sid, "S-1-16-")
	if !ok {
		return ""
	}
	if l, ok := integrityLevels[rid]; ok {
		return l
	}
	return rid
}

func filetime(ft int64) string {
	if ft <= 0 {
		return ""
	}
	return time.Unix(0, (ft-116444736000000000)*100).UTC().Format(time.RFC3339)
}

func describe(a account) map[string]any {
	return map[string]any{"sid": a.SID, "name": a.Name, "domain": a.Domain, "type": named(useNames, a.Use)}
}

// qualified is DOMAIN\name, the name alone without a domain, or the SID when there is no name.
func qualified(a account) string {
	switch {
	case a.Name == "":
		return a.SID
	case a.Domain == "":
		return a.Name
	}
	return a.Domain + `\` + a.Name
}

func run(r reader) error {
	t, err := r.Token()
	if err != nil {
		return fmt.Errorf("read the agent's process token: %w", err)
	}
	groups := []any{}
	for _, g := range t.Groups {
		d := describe(g.account)
		d["attributes"] = attrs(g.Attributes)
		groups = append(groups, d)
	}
	privs := map[string]string{}
	for _, p := range t.Privileges {
		privs[p.Name] = privilegeState(p.Attributes)
	}
	label := describe(t.Label)
	label["level"] = integrity(t.Label.SID)
	res := map[string]any{
		"account": describe(t.User), "groups": groups, "privileges": privs, "label": label,
		"logonId": fmt.Sprintf("0x%x", t.LogonID), "tokenType": map[uint32]string{1: "primary", 2: "impersonation"}[t.TokenType],
		"elevated": t.Elevated, "elevationType": map[uint32]string{1: "default", 2: "full", 3: "limited"}[t.ElevationType],
	}
	if t.TokenType == 2 {
		res["impersonationLevel"] = named(map[uint32]string{0: "anonymous", 1: "identification", 2: "impersonation", 3: "delegation"}, t.ImpersonationLevel)
	}
	logonType := ""
	if s := t.Session; s != nil {
		logonType = named(logonTypes, s.LogonType)
		res["logonType"], res["logonTime"], res["sessionId"] = logonType, filetime(s.LogonTime), s.Session
		res["authenticationPackage"], res["logonServer"], res["logonDomain"] = s.AuthPackage, s.LogonServer, s.LogonDomain
		res["dnsDomainName"], res["upn"] = s.DNSDomain, s.UPN
	} else {
		task.Warning(fmt.Sprintf("The logon session is left out: %v", t.SessionErr))
	}
	if t.RightsErr != nil {
		task.Log("Account rights are left out: %v (reading them needs an agent running as administrator)", t.RightsErr)
	} else {
		rights := t.Rights
		if rights == nil {
			rights = []string{}
		}
		res["rights"] = rights
	}
	user := qualified(t.User)
	task.Log("The agent runs as %s (%s), integrity %s, elevated %v, logon type %s, %d groups and %d privileges",
		user, t.User.SID, label["level"], t.Elevated, logonType, len(t.Groups), len(t.Privileges))
	return infoout.Write("WinWhoami", res, map[string]string{"user": user, "sid": t.User.SID,
		"integrityLevel": label["level"].(string), "elevated": strconv.FormatBool(t.Elevated), "logonType": logonType})
}
