// SPDX-License-Identifier: Apache-2.0

package main

// credentialW is the Win32 CREDENTIALW struct, 80 bytes on 64-bit Windows. It builds on every OS so
// its layout is checked by the tests in any container.
type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        [2]uint32 // FILETIME
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         *credAttrW
	TargetAlias        *uint16
	UserName           *uint16
}

// credAttrW is CREDENTIAL_ATTRIBUTEW.
type credAttrW struct {
	Keyword   *uint16
	Flags     uint32
	ValueSize uint32
	Value     *byte
}

// certCredentialInfo is CERT_CREDENTIAL_INFO, what a certificate user name is marshalled from.
type certCredentialInfo struct {
	Size uint32
	Hash [20]byte
}
