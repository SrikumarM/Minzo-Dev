// SPDX-License-Identifier: Apache-2.0

package main

// The Win32 structs the calls take, outside the windows build tag so TestLayout checks them on any OS.

// perConnOption is INTERNET_PER_CONN_OPTIONW. Its value is a union: a DWORD, or a string the
// caller gives or WinINet allocates, so it is kept as a plain word.
type perConnOption struct {
	option uint32
	value  uintptr
}

// perConnList is INTERNET_PER_CONN_OPTION_LISTW.
type perConnList struct {
	size        uint32
	connection  *uint16
	count       uint32
	errorOption uint32
	options     *perConnOption
}

// rasEntryName is RASENTRYNAMEW, as Windows 2000 and later define it.
type rasEntryName struct {
	size      uint32
	name      [257]uint16
	flags     uint32
	phonebook [261]uint16
}

// WinINet option numbers and the proxy type flags.
const (
	optRefresh           = 37
	optSettingsChanged   = 39
	optPerConnection     = 75
	perConnFlags         = 1
	perConnProxyServer   = 2
	perConnProxyBypass   = 3
	perConnAutoConfigURL = 4
	perConnFlagsUI       = 10

	proxyTypeDirect       = 1
	proxyTypeProxy        = 2
	proxyTypeAutoProxyURL = 4
	proxyTypeAutoDetect   = 8
)
