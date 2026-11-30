// SPDX-License-Identifier: GPL-3.0-or-later

package fixture

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The UEFI variables a machine started through shim leaves, laid out in
// efivarfs's format (Documentation/filesystems/efivarfs.rst): the
// attribute word, little-endian, then the data. The certificates are the
// real, public Microsoft CAs from testdata/uefi, as every PC's db ships
// them: the UEFI CA 2011 signs shim, the Windows Production PCA 2011
// signs Windows.

const (
	// GlobalGUID is EFI_GLOBAL_VARIABLE (UEFI 2.10 §3.3).
	GlobalGUID = "8be4df61-93ca-11d2-aa0d-00e098032b8c"
	// ShimGUID is SHIM_LOCK_GUID, the GUID of shim's variables (shim MokVars.txt).
	ShimGUID = "605dab50-e046-4300-abb6-3dd810dd8b23"
	// X509GUID is EFI_CERT_X509_GUID (UEFI 2.10 §32.4.1).
	X509GUID = "a5c059a1-94e4-4aa7-87b5-ab155c2bf072"

	// RuntimeVolatile is BOOTSERVICE_ACCESS|RUNTIME_ACCESS, what shim
	// sets its runtime copies with; NonVolatile is the NV bit.
	RuntimeVolatile = 0x6
	NonVolatile     = 0x1
)

// Certificate is the DER of a certificate in testdata/uefi, as
// "microsoft-uefi-ca-2011".
func Certificate(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(Repository, "tests", "fixture", "testdata", "uefi", name+".der"))
	if err != nil {
		t.Fatal(err)
	}

	return data
}

// GUIDBytes is an EFI_GUID in memory: three little-endian fields, then
// eight bytes in order.
func GUIDBytes(t *testing.T, guid string) []byte {
	t.Helper()

	raw, err := hex.DecodeString(strings.ReplaceAll(guid, "-", ""))
	if err != nil || len(raw) != 16 {
		t.Fatalf("GUID %q: %v", guid, err)
	}
	out := make([]byte, 16)
	binary.LittleEndian.PutUint32(out, binary.BigEndian.Uint32(raw))
	binary.LittleEndian.PutUint16(out[4:], binary.BigEndian.Uint16(raw[4:]))
	binary.LittleEndian.PutUint16(out[6:], binary.BigEndian.Uint16(raw[6:]))
	copy(out[8:], raw[8:])

	return out
}

// SignatureLists is one EFI_SIGNATURE_LIST of type X509 per certificate,
// each owned by shim, as shim builds MokListRT.
func SignatureLists(t *testing.T, certificates ...[]byte) []byte {
	t.Helper()

	var out []byte
	for _, certificate := range certificates {
		header := make([]byte, 28)
		copy(header, GUIDBytes(t, X509GUID))
		binary.LittleEndian.PutUint32(header[16:], uint32(28+16+len(certificate)))
		binary.LittleEndian.PutUint32(header[20:], 0)
		binary.LittleEndian.PutUint32(header[24:], uint32(16+len(certificate)))
		out = append(out, header...)
		out = append(out, GUIDBytes(t, ShimGUID)...)
		out = append(out, certificate...)
	}

	return out
}

// EFIVariable writes one variable into an efivarfs directory.
func EFIVariable(t *testing.T, efivars, name, guid string, attributes uint32, data []byte) {
	t.Helper()

	content := binary.LittleEndian.AppendUint32(nil, attributes)
	Write(t, filepath.Join(efivars, name+"-"+guid), append(content, data...))
}

// ShimBoot is a machine's efivarfs and securityfs directories.
type ShimBoot struct {
	EFIVars, SecurityFS string
}

// BootedWithShim lays out what a machine shows after firmware with
// Secure Boot on started shim whose key list holds keys, and a kernel
// booted with lockdown=integrity.
func BootedWithShim(t *testing.T, keys ...[]byte) ShimBoot {
	t.Helper()

	boot := ShimBoot{EFIVars: t.TempDir(), SecurityFS: t.TempDir()}
	EFIVariable(t, boot.EFIVars, "SecureBoot", GlobalGUID, RuntimeVolatile, []byte{1})
	EFIVariable(t, boot.EFIVars, "SetupMode", GlobalGUID, RuntimeVolatile, []byte{0})
	EFIVariable(t, boot.EFIVars, "MokListRT", ShimGUID, RuntimeVolatile, SignatureLists(t, keys...))
	Write(t, filepath.Join(boot.SecurityFS, "lsm"), []byte("capability,lockdown,landlock,yama,bpf"))
	Write(t, filepath.Join(boot.SecurityFS, "lockdown"), []byte("none [integrity] confidentiality\n"))

	return boot
}
