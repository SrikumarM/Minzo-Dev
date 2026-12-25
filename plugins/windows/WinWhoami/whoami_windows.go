// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32                 = windows.NewLazySystemDLL("advapi32.dll")
	secur32                  = windows.NewLazySystemDLL("secur32.dll")
	procLookupPrivilegeName  = advapi32.NewProc("LookupPrivilegeNameW")
	procLsaOpenPolicy        = advapi32.NewProc("LsaOpenPolicy")
	procLsaEnumAccountRights = advapi32.NewProc("LsaEnumerateAccountRights")
	procLsaFreeMemory        = advapi32.NewProc("LsaFreeMemory")
	procLsaClose             = advapi32.NewProc("LsaClose")
	procLsaGetLogonSession   = secur32.NewProc("LsaGetLogonSessionData")
	procLsaFreeReturnBuffer  = secur32.NewProc("LsaFreeReturnBuffer")
	errNoRights              = windows.NTStatus(0xC0000034) // STATUS_OBJECT_NAME_NOT_FOUND: the SID holds no rights
	tokenElevationTypeClass  = uint32(18)                   // TokenElevationType
	policyLookupNames        = uint32(0x800)                // POLICY_LOOKUP_NAMES
)

// tokenStatistics is TOKEN_STATISTICS.
type tokenStatistics struct {
	TokenID            windows.LUID
	AuthenticationID   windows.LUID
	ExpirationTime     int64
	TokenType          uint32
	ImpersonationLevel uint32
	DynamicCharged     uint32
	DynamicAvailable   uint32
	GroupCount         uint32
	PrivilegeCount     uint32
	ModifiedID         windows.LUID
}

// logonSessionData is the start of SECURITY_LOGON_SESSION_DATA, up to UserFlags; only read, never allocated.
type logonSessionData struct {
	Size                  uint32
	LogonID               windows.LUID
	UserName              windows.NTUnicodeString
	LogonDomain           windows.NTUnicodeString
	AuthenticationPackage windows.NTUnicodeString
	LogonType             uint32
	Session               uint32
	Sid                   *windows.SID
	LogonTime             int64
	LogonServer           windows.NTUnicodeString
	DNSDomainName         windows.NTUnicodeString
	Upn                   windows.NTUnicodeString
	UserFlags             uint32
}

// The layouts above must match the C structs on 64-bit Windows; a wrong one fails the build.
var (
	_ = [1]struct{}{}[unsafe.Sizeof(tokenStatistics{})-56]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.UserName)-16]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.LogonType)-64]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.Sid)-72]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.LogonTime)-80]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.Upn)-120]
	_ = [1]struct{}{}[unsafe.Offsetof(logonSessionData{}.UserFlags)-136]
)

type winReader struct{}

// info reads one token information class, growing the buffer as the call asks.
func info(t windows.Token, class uint32) ([]byte, error) {
	buf := make([]byte, 256)
	for {
		var n uint32
		err := windows.GetTokenInformation(t, class, &buf[0], uint32(len(buf)), &n)
		if err == nil {
			return buf[:n], nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || int(n) <= len(buf) {
			return nil, err
		}
		buf = make([]byte, n)
	}
}

func lookup(sid *windows.SID) account {
	a := account{SID: sid.String()}
	// A logon SID (S-1-5-5-x-y) and SIDs of removed accounts have no name: the SID alone is kept.
	if name, domain, use, err := sid.LookupAccount(""); err == nil {
		a.Name, a.Domain, a.Use = name, domain, use
	}
	return a
}

func privilegeName(luid windows.LUID) string {
	buf := make([]uint16, 64)
	for {
		n := uint32(len(buf))
		rc, _, err := procLookupPrivilegeName.Call(0, uintptr(unsafe.Pointer(&luid)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if rc != 0 {
			return windows.UTF16ToString(buf[:n])
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || int(n) <= len(buf) {
			return fmt.Sprintf("0x%x", uint64(luid.HighPart)<<32|uint64(luid.LowPart))
		}
		buf = make([]uint16, n+1)
	}
}

func (winReader) Token() (token, error) {
	tok := windows.GetCurrentProcessToken()
	var t token
	u, err := tok.GetTokenUser()
	if err != nil {
		return t, fmt.Errorf("the user: %w", err)
	}
	t.User = lookup(u.User.Sid)
	gs, err := tok.GetTokenGroups()
	if err != nil {
		return t, fmt.Errorf("the groups: %w", err)
	}
	for _, g := range gs.AllGroups() {
		t.Groups = append(t.Groups, group{lookup(g.Sid), g.Attributes})
	}
	b, err := info(tok, windows.TokenPrivileges)
	if err != nil {
		return t, fmt.Errorf("the privileges: %w", err)
	}
	for _, p := range (*windows.Tokenprivileges)(unsafe.Pointer(&b[0])).AllPrivileges() {
		t.Privileges = append(t.Privileges, privilege{privilegeName(p.Luid), p.Attributes})
	}
	if b, err = info(tok, windows.TokenIntegrityLevel); err != nil {
		return t, fmt.Errorf("the integrity level: %w", err)
	}
	t.Label = lookup((*windows.Tokenmandatorylabel)(unsafe.Pointer(&b[0])).Label.Sid)
	if b, err = info(tok, windows.TokenStatistics); err != nil {
		return t, fmt.Errorf("the token statistics: %w", err)
	}
	st := (*tokenStatistics)(unsafe.Pointer(&b[0]))
	t.TokenType, t.ImpersonationLevel = st.TokenType, st.ImpersonationLevel
	t.LogonID = uint64(st.AuthenticationID.HighPart)<<32 | uint64(st.AuthenticationID.LowPart)
	t.Elevated = tok.IsElevated()
	if b, err = info(tok, tokenElevationTypeClass); err == nil && len(b) >= 4 {
		t.ElevationType = *(*uint32)(unsafe.Pointer(&b[0]))
	}
	t.Session, t.SessionErr = logonSession(st.AuthenticationID)
	sids := []*windows.SID{u.User.Sid}
	for _, g := range gs.AllGroups() {
		if g.Attributes&0x4 != 0 { // SE_GROUP_ENABLED: a deny-only group gives no rights
			sids = append(sids, g.Sid)
		}
	}
	t.Rights, t.RightsErr = accountRights(sids)
	return t, nil
}

func logonSession(id windows.LUID) (*session, error) {
	var p *logonSessionData
	if rc, _, _ := procLsaGetLogonSession.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&p))); rc != 0 {
		return nil, windows.NTStatus(rc).Errno()
	}
	if p == nil {
		return nil, errors.New("LsaGetLogonSessionData gave no data")
	}
	defer procLsaFreeReturnBuffer.Call(uintptr(unsafe.Pointer(p)))
	return &session{UserName: p.UserName.String(), LogonDomain: p.LogonDomain.String(), AuthPackage: p.AuthenticationPackage.String(),
		LogonServer: p.LogonServer.String(), DNSDomain: p.DNSDomainName.String(), UPN: p.Upn.String(),
		LogonType: p.LogonType, Session: p.Session, LogonTime: p.LogonTime}, nil
}

// accountRights is the union of the rights (SeServiceLogonRight and the like) given to each SID.
func accountRights(sids []*windows.SID) ([]string, error) {
	attrs := windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{}))}
	var h uintptr
	if rc, _, _ := procLsaOpenPolicy.Call(0, uintptr(unsafe.Pointer(&attrs)), uintptr(policyLookupNames), uintptr(unsafe.Pointer(&h))); rc != 0 {
		return nil, windows.NTStatus(rc).Errno()
	}
	defer procLsaClose.Call(h)
	seen := map[string]bool{}
	var out []string
	for _, sid := range sids {
		var list *windows.NTUnicodeString
		var n uint32
		rc, _, _ := procLsaEnumAccountRights.Call(h, uintptr(unsafe.Pointer(sid)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
		if windows.NTStatus(rc) == errNoRights {
			continue
		}
		if rc != 0 {
			return nil, windows.NTStatus(rc).Errno()
		}
		for _, r := range unsafe.Slice(list, n) {
			if s := r.String(); !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		procLsaFreeMemory.Call(uintptr(unsafe.Pointer(list)))
	}
	return out, nil
}
