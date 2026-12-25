// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// base holds one key per classic log, with one subkey per source, as the .NET event log API writes them.
const base = `SYSTEM\CurrentControlSet\Services\EventLog`

// defaultMessageFile is the general message file the .NET event log API gives a source without one.
const defaultMessageFile = `%SystemRoot%\Microsoft.NET\Framework64\v4.0.30319\EventLogMessages.dll`

// The Windows Event Log API knows a classic log by its name and, unlike OpenEventLog, fails for an
// unknown one instead of opening Application.
var (
	wevtapi       = windows.NewLazySystemDLL("wevtapi.dll")
	evtOpenLog    = wevtapi.NewProc("EvtOpenLog")
	evtGetLogInfo = wevtapi.NewProc("EvtGetLogInfo")
	evtClearLog   = wevtapi.NewProc("EvtClearLog")
	evtClose      = wevtapi.NewProc("EvtClose")
)

const (
	evtOpenChannelPath       = 1
	evtLogNumberOfLogRecords = 5
	evtVarTypeUInt64         = 10
	errorEvtChannelNotFound  = 15007
)

// evtVariant is EVT_VARIANT: an 8-byte value, a count and a type.
type evtVariant struct {
	value uint64
	count uint32
	typ   uint32
}

type regLogs struct{}

func open() (eventlogs, error) { return regLogs{}, nil }

// regErr wraps a registry error; access denied says what rights are needed.
func regErr(err error, format string, a ...any) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (this needs an agent running as administrator)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

func (regLogs) Get(name string) (logState, bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return logState{}, false, regErr(err, "read the event logs")
	}
	logs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return logState{}, false, regErr(err, "read the event logs")
	}
	st := logState{}
	for _, l := range logs {
		if strings.EqualFold(l, name) {
			st.Name = l
		}
	}
	if st.Name == "" {
		return st, false, nil
	}
	lk, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+st.Name, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return st, false, regErr(err, "read the event log %s", st.Name)
	}
	defer lk.Close()
	st.MaxSize = dword(lk, "MaxSize")
	st.Retention = dword(lk, "Retention")
	names, err := lk.ReadSubKeyNames(-1)
	if err != nil {
		return st, false, regErr(err, "read the sources of %s", st.Name)
	}
	for _, n := range names {
		s := source{Name: n}
		if sk, err := registry.OpenKey(lk, n, registry.QUERY_VALUE); err == nil {
			s.Category, s.Message, s.Parameter = file(sk, "CategoryMessageFile"), file(sk, "EventMessageFile"), file(sk, "ParameterMessageFile")
			sk.Close()
		}
		st.Sources = append(st.Sources, s)
	}
	return st, true, nil
}

// dword reads a DWORD value, 0 when it is missing.
func dword(k registry.Key, name string) uint32 {
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return 0
	}
	return uint32(v)
}

// file reads a resource file path with its %variables% expanded, so it compares with an input path.
func file(k registry.Key, name string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	if x, err := registry.ExpandString(v); err == nil {
		return x
	}
	return v
}

// SourceOwner looks for the source under every log; a log the agent may not read is passed over.
func (regLogs) SourceOwner(src string) (string, bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return "", false, regErr(err, "read the event logs")
	}
	defer k.Close()
	logs, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return "", false, regErr(err, "read the event logs")
	}
	for _, l := range logs {
		if sk, err := registry.OpenKey(k, l+`\`+src, registry.QUERY_VALUE); err == nil {
			sk.Close()
			return l, true, nil
		}
	}
	return "", false, nil
}

func (regLogs) CreateLog(name string, own source) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, base+`\`+name, registry.SET_VALUE)
	if err != nil {
		return regErr(err, "create the event log %s", name)
	}
	defer k.Close()
	if err := k.SetDWordValue("MaxSize", defaultMaxSize); err != nil {
		return regErr(err, "set the maximum size of %s", name)
	}
	if err := k.SetDWordValue("AutoBackupLogFiles", 0); err != nil {
		return regErr(err, "set the backup of %s", name)
	}
	return regLogs{}.SetSource(name, own, true)
}

func (regLogs) SetSource(log string, s source, isNew bool) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, base+`\`+log+`\`+s.Name, registry.SET_VALUE)
	if err != nil {
		return regErr(err, "write the source %s of %s", s.Name, log)
	}
	defer k.Close()
	if isNew && s.Message == "" {
		s.Message = defaultMessageFile
	}
	for _, v := range []struct{ name, path string }{{"CategoryMessageFile", s.Category}, {"EventMessageFile", s.Message}, {"ParameterMessageFile", s.Parameter}} {
		if v.path == "" {
			continue
		}
		if err := k.SetExpandStringValue(v.name, v.path); err != nil {
			return regErr(err, "set %s of the source %s", v.name, s.Name)
		}
	}
	return nil
}

func (regLogs) RemoveSource(log, src string) error {
	return deleteTree(base+`\`+log, src)
}

func (regLogs) DeleteLog(name string) error {
	return deleteTree(base, name)
}

// deleteTree removes the key name under parent with every key below it.
func deleteTree(parent, name string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, parent+`\`+name, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return regErr(err, "open %s", name)
	}
	subs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return regErr(err, "read the keys under %s", name)
	}
	for _, s := range subs {
		if err := deleteTree(parent+`\`+name, s); err != nil {
			return err
		}
	}
	pk, err := registry.OpenKey(registry.LOCAL_MACHINE, parent, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return regErr(err, "open the key above %s", name)
	}
	defer pk.Close()
	return regErr(registry.DeleteKey(pk, name), "delete %s", name)
}

func setDword(log, value string, v uint32) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+log, registry.SET_VALUE)
	if err != nil {
		return regErr(err, "open the event log %s", log)
	}
	defer k.Close()
	return regErr(k.SetDWordValue(value, v), "set %s of %s", value, log)
}

func (regLogs) SetMaxSize(log string, bytes uint32) error { return setDword(log, "MaxSize", bytes) }

func (regLogs) SetRetention(log string, v uint32) error { return setDword(log, "Retention", v) }

func ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func evtErr(err error, format string, a ...any) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf(format+": %w (this needs an agent running as administrator)", append(a, err)...)
	}
	return fmt.Errorf(format+": %w", append(a, err)...)
}

func (regLogs) Entries(log string) (uint64, error) {
	h, _, err := evtOpenLog.Call(0, uintptr(unsafe.Pointer(ptr(log))), evtOpenChannelPath)
	if h == 0 {
		// The registry holds the log (Get found it), but the service has no file for it before its first entry.
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.Errno(errorEvtChannelNotFound)) {
			return 0, nil
		}
		return 0, evtErr(err, "open the event log %s", log)
	}
	defer evtClose.Call(h)
	var v evtVariant
	var used uint32
	ok, _, err := evtGetLogInfo.Call(h, evtLogNumberOfLogRecords, unsafe.Sizeof(v), uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&used)))
	if ok == 0 {
		return 0, evtErr(err, "count the entries of %s", log)
	}
	if v.typ != evtVarTypeUInt64 {
		return 0, nil // an empty value: no entries
	}
	return v.value, nil
}

func (regLogs) Clear(log string) error {
	ok, _, err := evtClearLog.Call(0, uintptr(unsafe.Pointer(ptr(log))), 0, 0)
	if ok == 0 {
		return evtErr(err, "clear the event log %s", log)
	}
	return nil
}
