// SPDX-License-Identifier: Apache-2.0

package main

// The Win32 structs the calls take, outside the windows build tag so TestLayout checks them on any OS.

// proxyInfo is WINHTTP_PROXY_INFO.
type proxyInfo struct {
	accessType    uint32
	proxy, bypass *uint16
}

// ieConfig is WINHTTP_CURRENT_USER_IE_PROXY_CONFIG.
type ieConfig struct {
	autoDetect                   int32
	autoConfigURL, proxy, bypass *uint16
}

// Access types of WINHTTP_PROXY_INFO.
const (
	accessNoProxy    = 1
	accessNamedProxy = 3
)
