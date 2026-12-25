// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// value is a registry value as the registry gives it: its type number and raw data.
type value struct {
	Type uint32
	Data []byte
}

// reader is every read WinRebootInfo makes, all under HKLM in the 64-bit view.
type reader interface {
	KeyExists(path string) (bool, error)
	// Value reads one value; false and no error when it or its key is missing.
	Value(path, name string) (value, bool, error)
}

const (
	cbs        = `SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing`
	autoUpdate = `SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update`
	sessionMgr = `SYSTEM\CurrentControlSet\Control\Session Manager`
	netlogon   = `SYSTEM\CurrentControlSet\Services\Netlogon`
	activeName = `SYSTEM\CurrentControlSet\Control\ComputerName\ActiveComputerName`
	nextName   = `SYSTEM\CurrentControlSet\Control\ComputerName\ComputerName`
)

// keyMarkers are keys whose existence alone means a restart is pending.
var keyMarkers = []struct{ id, path, why string }{
	{"componentServicing", cbs + `\RebootPending`, "Windows servicing installed or removed a component"},
	{"componentServicingInProgress", cbs + `\RebootInProgress`, "Windows servicing is in the middle of a change"},
	{"componentServicingPackages", cbs + `\PackagesPending`, "Windows servicing has packages waiting"},
	{"windowsUpdate", autoUpdate + `\RebootRequired`, "Windows Update installed updates"},
	{"windowsUpdatePostReboot", autoUpdate + `\PostRebootReporting`, "Windows Update waits to report after a restart"},
	{"serverManager", `SOFTWARE\Microsoft\ServerManager\CurrentRebootAttempts`, "Server Manager is adding or removing a role or feature"},
}

// valueMarkers are values whose presence means a restart is pending (UpdateExeVolatile only when not 0).
var valueMarkers = []struct{ id, path, name, why string }{
	{"domainJoin", netlogon, "JoinDomain", "the machine joined a domain"},
	{"domainJoin", netlogon, "AvoidSpnSet", "the machine joined a domain"},
	{"updateExe", `SOFTWARE\Microsoft\Updates`, "UpdateExeVolatile", "an installer replaced files in use"},
	{"dvdRebootSignal", `SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce`, "DVDRebootSignal", "an installer asked for a restart"},
}

type reason struct {
	ID     string `json:"id"`
	Detail string `json:"detail"`
}

type rename struct {
	Source      string `json:"source"`
	Destination string `json:"destination"` // "" deletes the source
}

type result struct {
	RebootRequired     bool     `json:"rebootRequired"`
	Reasons            []reason `json:"reasons"`
	PendingFileRenames []rename `json:"pendingFileRenames"`
	ComputerName       string   `json:"computerName"`
	PendingName        string   `json:"pendingComputerName,omitempty"`
	Unreadable         []string `json:"unreadable"` // markers the agent's account may not read: their state is unknown
}

// multiString splits REG_MULTI_SZ data keeping the empty strings in it, which a file rename list uses
// for "delete": only the NUL that ends the last string and the empty string that ends the list are dropped.
func multiString(b []byte) []string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	parts := strings.Split(string(utf16.Decode(u)), "\x00")
	if n := len(parts); n > 0 && parts[n-1] == "" {
		parts = parts[:n-1]
	}
	if n := len(parts); n%2 == 1 && parts[n-1] == "" {
		parts = parts[:n-1]
	}
	return parts
}

// renames pairs a PendingFileRenameOperations list: source, destination, source, destination.
// The \??\ prefix of the names is dropped; a destination may start with ! (replace an existing file).
func renames(list []string) []rename {
	clean := func(s string) string { return strings.TrimPrefix(s, `\??\`) }
	var out []rename
	for i := 0; i+1 < len(list); i += 2 {
		dst := list[i+1]
		if strings.HasPrefix(dst, "!") {
			dst = "!" + clean(dst[1:])
		} else {
			dst = clean(dst)
		}
		out = append(out, rename{clean(list[i]), dst})
	}
	if len(list)%2 == 1 && list[len(list)-1] != "" {
		out = append(out, rename{clean(list[len(list)-1]), ""})
	}
	return out
}

// str decodes REG_SZ or REG_EXPAND_SZ data up to its first NUL.
func str(v value) string {
	s := multiString(v.Data)
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func number(v value) uint64 {
	switch {
	case v.Type == 4 && len(v.Data) == 4:
		return uint64(binary.LittleEndian.Uint32(v.Data))
	case v.Type == 11 && len(v.Data) == 8:
		return binary.LittleEndian.Uint64(v.Data)
	}
	// Any other data counts as set when it holds a non-zero byte.
	for _, c := range v.Data {
		if c != 0 {
			return 1
		}
	}
	return 0
}

func check(r reader) result {
	res := result{Reasons: []reason{}, PendingFileRenames: []rename{}, Unreadable: []string{}}
	seen := map[string]bool{}
	add := func(id, why string) {
		if !seen[id] {
			seen[id] = true
			res.Reasons = append(res.Reasons, reason{id, why})
		}
	}
	unreadable := func(what string, err error) {
		res.Unreadable = append(res.Unreadable, what)
		task.Warning(fmt.Sprintf("Cannot read HKLM\\%s, so this marker is unknown: %v", what, err))
	}
	for _, m := range keyMarkers {
		ok, err := r.KeyExists(m.path)
		if err != nil {
			unreadable(m.path, err)
		} else if ok {
			add(m.id, m.why)
		}
	}
	for _, m := range valueMarkers {
		v, ok, err := r.Value(m.path, m.name)
		switch {
		case err != nil:
			unreadable(m.path+`\`+m.name, err)
		case ok && (m.name != "UpdateExeVolatile" || number(v) != 0):
			add(m.id, m.why)
		}
	}
	for _, name := range []string{"PendingFileRenameOperations", "PendingFileRenameOperations2"} {
		v, ok, err := r.Value(sessionMgr, name)
		if err != nil {
			unreadable(sessionMgr+`\`+name, err)
			continue
		}
		if l := renames(multiString(v.Data)); ok && len(l) > 0 {
			res.PendingFileRenames = append(res.PendingFileRenames, l...)
			add("pendingFileRename", "files are to be renamed or deleted at the next start")
		}
	}
	active, okA, errA := r.Value(activeName, "ComputerName")
	next, okN, errN := r.Value(nextName, "ComputerName")
	switch {
	case errA != nil:
		unreadable(activeName+`\ComputerName`, errA)
	case errN != nil:
		unreadable(nextName+`\ComputerName`, errN)
	case okA && okN:
		res.ComputerName = str(active)
		if n := str(next); !strings.EqualFold(n, res.ComputerName) {
			res.PendingName = n
			add("computerRename", "the computer is renamed to "+n)
		}
	}
	res.RebootRequired = len(res.Reasons) > 0
	return res
}

func run(r reader) error {
	res := check(r)
	var ids []string
	for _, x := range res.Reasons {
		ids = append(ids, x.ID)
		task.Log("A restart is pending: %s (%s)", x.Detail, x.ID)
	}
	if !res.RebootRequired {
		task.Log("No restart is pending")
	}
	if n := len(res.PendingFileRenames); n > 0 {
		task.Log("%d file renames or deletes wait for the next start", n)
	}
	return infoout.Write("WinRebootInfo", res, map[string]string{
		"rebootRequired": strconv.FormatBool(res.RebootRequired), "reasons": strings.Join(ids, ","),
	})
}
