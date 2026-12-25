// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemFirmwareTable   = kernel32.NewProc("GetSystemFirmwareTable")
	slc                          = windows.NewLazySystemDLL("slc.dll")
	procSLOpen                   = slc.NewProc("SLOpen")
	procSLClose                  = slc.NewProc("SLClose")
	procSLGetLicensingStatus     = slc.NewProc("SLGetLicensingStatusInformation")
	procSLGetInstalledProductKey = slc.NewProc("SLGetInstalledProductKeyIds")
	procSLGetProductSkuInfo      = slc.NewProc("SLGetProductSkuInformation")
	procSLGetPKeyInfo            = slc.NewProc("SLGetPKeyInformation")
	// windowsAppID is the Software Licensing application id of Windows itself.
	windowsAppID = windows.GUID{Data1: 0x55c92734, Data2: 0xd682, Data3: 0x4d71, Data4: [8]byte{0x98, 0x3e, 0xd6, 0xec, 0x3f, 0x16, 0x05, 0x9f}}
)

// slLicensingStatus is SL_LICENSING_STATUS.
type slLicensingStatus struct {
	SkuID              windows.GUID
	Status             uint32
	GraceTime          uint32
	TotalGraceDays     uint32
	Reason             uint32
	ValidityExpiration uint64
}

var _ = [1]struct{}{}[unsafe.Sizeof(slLicensingStatus{})-40] // the C layout on 64-bit Windows

type winSystem struct{}

func (winSystem) String(path, name string) (string, bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	s, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return s, err == nil, err
}

// Firmware calls GetSystemFirmwareTable; the provider is named big-endian ('ACPI'), an ACPI table by its
// signature as it lies in memory.
func (winSystem) Firmware(provider, table string) ([]byte, error) {
	p := binary.BigEndian.Uint32([]byte(provider))
	var id uint32
	if table != "" {
		id = binary.LittleEndian.Uint32([]byte(table))
	}
	n, _, err := procGetSystemFirmwareTable.Call(uintptr(p), uintptr(id), 0, 0)
	if n == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) || errors.Is(err, windows.ERROR_INVALID_FUNCTION) {
			return nil, nil // no such table
		}
		return nil, err
	}
	buf := make([]byte, n)
	if got, _, err := procGetSystemFirmwareTable.Call(uintptr(p), uintptr(id), uintptr(unsafe.Pointer(&buf[0])), n); got == 0 || got > n {
		return nil, fmt.Errorf("read the %s firmware table: %v", provider, err)
	}
	return buf, nil
}

func hresult(name string, rc uintptr) error {
	if rc == 0 {
		return nil
	}
	return fmt.Errorf("%s: 0x%08X %w", name, uint32(rc), syscall.Errno(rc&0xFFFF))
}

// slString reads a string value of a SKU or a product key; "" when it has none.
func slString(proc *windows.LazyProc, h uintptr, id *windows.GUID, name string) string {
	n, _ := windows.UTF16PtrFromString(name)
	var typ, size uint32
	var data *byte
	if rc, _, _ := proc.Call(h, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data))); rc != 0 || data == nil {
		return ""
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(data)))
	if typ != 1 || size < 2 { // SL_DATA_SZ
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(data)), size/2))
}

func (winSystem) Licenses() ([]license, error) {
	var h uintptr
	if err := hresult("SLOpen", must(procSLOpen.Call(uintptr(unsafe.Pointer(&h))))); err != nil {
		return nil, err
	}
	defer procSLClose.Call(h)
	var n uint32
	var st *slLicensingStatus
	if err := hresult("SLGetLicensingStatusInformation", must(procSLGetLicensingStatus.Call(h, uintptr(unsafe.Pointer(&windowsAppID)), 0, 0,
		uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&st))))); err != nil {
		return nil, err
	}
	if st == nil {
		return nil, nil
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(st)))
	var out []license
	for _, s := range unsafe.Slice(st, n) {
		sku := s.SkuID
		var keys uint32
		var ids *windows.GUID
		// Only SKUs with an installed product key are in use; the others are editions the machine could take.
		if rc, _, _ := procSLGetInstalledProductKey.Call(h, uintptr(unsafe.Pointer(&sku)), uintptr(unsafe.Pointer(&keys)), uintptr(unsafe.Pointer(&ids))); rc != 0 || keys == 0 || ids == nil {
			continue
		}
		pkey := unsafe.Slice(ids, keys)[0]
		windows.LocalFree(windows.Handle(unsafe.Pointer(ids)))
		out = append(out, license{SKU: sku.String(), Status: s.Status, GraceMinutes: s.GraceTime,
			Name:        slString(procSLGetProductSkuInfo, h, &sku, "Name"),
			Description: slString(procSLGetProductSkuInfo, h, &sku, "Description"),
			Channel:     slString(procSLGetPKeyInfo, h, &pkey, "Channel"),
			PartialKey:  slString(procSLGetPKeyInfo, h, &pkey, "PartialProductKey")})
	}
	return out, nil
}

// must drops the last two results of LazyProc.Call: the HRESULT is the first.
func must(rc, _ uintptr, _ error) uintptr { return rc }
