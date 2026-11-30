// SPDX-License-Identifier: GPL-3.0-or-later

package oddc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The Secure Boot enrollment test reads what the firmware and shim left
// for the running system, all without root:
//
//   - efivarfs (/sys/firmware/efi/efivars, mode 0644): each file is the
//     variable's 4-byte little-endian attribute word, then its data
//     (Documentation/filesystems/efivarfs.rst).
//   - SecureBoot and SetupMode under the EFI global GUID (UEFI 2.10
//     §3.3), one byte each.
//   - shim's runtime copies under its own GUID (shim MokVars.txt):
//     MokListRT, split into MokListRT1, MokListRT2, ... when large, and
//     MokSBStateRT when MokManager turned shim's own checks off. shim
//     creates them on every start with the attributes BS|RT and no NV
//     bit. A volatile variable cannot be created after ExitBootServices
//     (UEFI 2.10 §8.2), so one with these attributes was made before the
//     kernel ran, by shim, this boot.
//   - /sys/kernel/security/lockdown (security/lockdown/lockdown.c), as
//     "none [integrity] confidentiality".
//
// mokutil, the kernel's platform keyring and fwupd read the same variables.

const (
	efiGlobalGUID = "8be4df61-93ca-11d2-aa0d-00e098032b8c"
	shimLockGUID  = "605dab50-e046-4300-abb6-3dd810dd8b23"

	efiVariableNonVolatile    = 0x1
	efiVariableBootService    = 0x2
	efiVariableRuntimeAccess  = 0x4
	shimRuntimeAttributes     = efiVariableBootService | efiVariableRuntimeAccess
	efiVariableMaxSize        = 1 << 20
	efiSignatureListHeaderLen = 28
	efiSignatureOwnerLen      = 16
)

// efiCertX509 is EFI_CERT_X509_GUID, the type of a signature list whose
// entries are DER certificates (UEFI 2.10 §32.4.1).
var efiCertX509 = "a5c059a1-94e4-4aa7-87b5-ab155c2bf072"

// The steps of the enrollment test, each recorded as a result.
const (
	SecureBootStepFirmware = "secureBoot.firmware"
	SecureBootStepShim     = "secureBoot.shim"
	SecureBootStepKey      = "secureBoot.key"
	SecureBootStepLockdown = "secureBoot.lockdown"
)

// SecureBootStep is one step of the enrollment test: pass or fail, and
// why. The reason is for the person running it and is not recorded.
type SecureBootStep struct {
	Name   string
	Result string
	Reason string
}

// EFIVariable is one efivarfs file.
type EFIVariable struct {
	Attributes uint32
	Data       []byte
}

// ReadEFIVariable reads name-guid from an efivarfs directory. A missing
// variable is (_, false, nil). Anything but a regular file is refused
// without blocking on it, and so is one larger than a variable can be.
func ReadEFIVariable(dir, name, guid string) (EFIVariable, bool, error) {
	path := filepath.Join(dir, name+"-"+guid)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return EFIVariable{}, false, nil
	}
	if err != nil {
		return EFIVariable{}, false, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return EFIVariable{}, false, err
	}
	if !info.Mode().IsRegular() {
		return EFIVariable{}, false, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, efiVariableMaxSize+5))
	if err != nil {
		return EFIVariable{}, false, err
	}
	if len(data) > efiVariableMaxSize+4 {
		return EFIVariable{}, false, fmt.Errorf("%s is larger than %d bytes", path, efiVariableMaxSize)
	}
	if len(data) < 4 {
		return EFIVariable{}, false, fmt.Errorf("%s has no attribute word", path)
	}

	return EFIVariable{Attributes: binary.LittleEndian.Uint32(data), Data: data[4:]}, true, nil
}

// EFISignature is one entry of an EFI_SIGNATURE_LIST: the list's type
// GUID, the entry's owner GUID and its data (a DER certificate for
// X509 entries, a hash for the hash types).
type EFISignature struct {
	Type  string
	Owner string
	Data  []byte
}

// ParseSignatureLists reads a series of EFI_SIGNATURE_LIST records (UEFI
// 2.10 §32.4.1), the format of db, KEK, PK and shim's MokList. Anything
// that does not add up is an error, never a shorter list.
func ParseSignatureLists(data []byte) ([]EFISignature, error) {
	var signatures []EFISignature
	for offset := 0; offset < len(data); {
		rest := data[offset:]
		if len(rest) < efiSignatureListHeaderLen {
			return nil, fmt.Errorf("signature list at %d: %d bytes left, header needs %d", offset, len(rest), efiSignatureListHeaderLen)
		}
		kind := efiGUID(rest[:16])
		listSize := int(binary.LittleEndian.Uint32(rest[16:]))
		headerSize := int(binary.LittleEndian.Uint32(rest[20:]))
		signatureSize := int(binary.LittleEndian.Uint32(rest[24:]))
		if listSize < efiSignatureListHeaderLen || listSize > len(rest) {
			return nil, fmt.Errorf("signature list at %d: size %d, %d bytes left", offset, listSize, len(rest))
		}
		body := listSize - efiSignatureListHeaderLen - headerSize
		if headerSize < 0 || body < 0 {
			return nil, fmt.Errorf("signature list at %d: header size %d does not fit size %d", offset, headerSize, listSize)
		}
		if signatureSize <= efiSignatureOwnerLen || body%signatureSize != 0 {
			return nil, fmt.Errorf("signature list at %d: %d bytes of entries are not whole entries of %d", offset, body, signatureSize)
		}
		entries := rest[efiSignatureListHeaderLen+headerSize : listSize]
		for start := 0; start < len(entries); start += signatureSize {
			entry := entries[start : start+signatureSize]
			signatures = append(signatures, EFISignature{
				Type:  kind,
				Owner: efiGUID(entry[:efiSignatureOwnerLen]),
				Data:  entry[efiSignatureOwnerLen:],
			})
		}
		offset += listSize
	}

	return signatures, nil
}

// efiGUID formats an EFI_GUID: three little-endian fields, then eight bytes.
func efiGUID(b []byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x",
		binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint16(b[4:]), binary.LittleEndian.Uint16(b[6:]), b[8:10], b[10:16])
}

// CheckSecureBootEnrollment runs the steps of the enrollment test against
// an efivarfs directory and a securityfs directory: Secure Boot is on
// and out of setup mode, shim started this boot and checks signatures,
// its key list holds key (a DER certificate), and the kernel is locked
// down. Every step runs; each either passes or fails with a reason. An
// error means the test could not run here at all, and nothing must be
// recorded for it.
func CheckSecureBootEnrollment(efivars, securityfs string, key []byte) ([]SecureBootStep, error) {
	if info, err := os.Stat(efivars); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("no efivarfs at %s: the machine did not start through UEFI, or efivarfs is not mounted", efivars)
	}
	// securityfs always has lsm when it is mounted (kernel 4.15 and later).
	if _, err := os.Stat(filepath.Join(securityfs, "lsm")); err != nil {
		return nil, fmt.Errorf("no securityfs at %s: mount it (mount -t securityfs securityfs %s) and run again", securityfs, securityfs)
	}

	var steps []SecureBootStep
	for _, check := range []struct {
		name string
		run  func() (string, error)
	}{
		{SecureBootStepFirmware, func() (string, error) { return firmwareSecureBoot(efivars) }},
		{SecureBootStepShim, func() (string, error) { return shimStarted(efivars) }},
		{SecureBootStepKey, func() (string, error) { return shimHoldsKey(efivars, key) }},
		{SecureBootStepLockdown, func() (string, error) { return kernelLockdown(securityfs) }},
	} {
		problem, err := check.run()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", check.name, err)
		}
		step := SecureBootStep{Name: check.name, Result: "pass", Reason: problem}
		if problem != "" {
			step.Result = "fail"
		}
		steps = append(steps, step)
	}

	return steps, nil
}

// SecureBootResult is the enrollment result of a run: pass only when
// every step passed.
func SecureBootResult(steps []SecureBootStep) string {
	if len(steps) == 0 {
		return "fail"
	}
	for _, step := range steps {
		if step.Result != "pass" {
			return "fail"
		}
	}
	return "pass"
}

// oneByte is a one-byte variable's value, or a problem.
func oneByte(efivars, name, guid string) (byte, string, error) {
	variable, present, err := ReadEFIVariable(efivars, name, guid)
	if err != nil || !present {
		return 0, fmt.Sprintf("the firmware has no %s variable", name), err
	}
	if len(variable.Data) != 1 {
		return 0, fmt.Sprintf("%s holds %d bytes, want 1", name, len(variable.Data)), nil
	}
	return variable.Data[0], "", nil
}

func firmwareSecureBoot(efivars string) (string, error) {
	secureBoot, problem, err := oneByte(efivars, "SecureBoot", efiGlobalGUID)
	if err != nil || problem != "" {
		return problem, err
	}
	if secureBoot != 1 {
		return "Secure Boot is off in the firmware; turn it on in the firmware setup", nil
	}
	setupMode, problem, err := oneByte(efivars, "SetupMode", efiGlobalGUID)
	if err != nil || problem != "" {
		return problem, err
	}
	if setupMode != 0 {
		return "the firmware is in setup mode (no platform key), so it checks no signatures; restore the factory keys in the firmware setup", nil
	}
	return "", nil
}

func shimStarted(efivars string) (string, error) {
	list, present, err := ReadEFIVariable(efivars, "MokListRT", shimLockGUID)
	if err != nil {
		return "", err
	}
	if !present {
		return "shim left no MokListRT, so it did not start this boot", nil
	}
	if list.Attributes != shimRuntimeAttributes {
		return fmt.Sprintf("MokListRT has attributes %#x, want %#x (volatile, set by shim before the kernel)", list.Attributes, shimRuntimeAttributes), nil
	}
	state, present, err := ReadEFIVariable(efivars, "MokSBStateRT", shimLockGUID)
	if err != nil {
		return "", err
	}
	if present && bytes.ContainsFunc(state.Data, func(r rune) bool { return r != 0 }) {
		return "MokSBStateRT is set: shim's own signature checks were turned off in MokManager; turn them on again with mokutil --enable-validation", nil
	}
	return "", nil
}

// shimKeys are the certificates of MokListRT and its continuations.
func shimKeys(efivars string) ([]EFISignature, string, error) {
	var signatures []EFISignature
	for n := 0; ; n++ {
		name := "MokListRT"
		if n > 0 {
			name = fmt.Sprintf("MokListRT%d", n)
		}
		variable, present, err := ReadEFIVariable(efivars, name, shimLockGUID)
		if err != nil {
			return nil, "", err
		}
		if !present {
			if n == 0 {
				return nil, "there is no MokListRT to look in", nil
			}
			return signatures, "", nil
		}
		if variable.Attributes != shimRuntimeAttributes {
			return nil, fmt.Sprintf("%s has attributes %#x, want %#x", name, variable.Attributes, shimRuntimeAttributes), nil
		}
		list, err := ParseSignatureLists(variable.Data)
		if err != nil {
			return nil, fmt.Sprintf("%s does not parse: %v", name, err), nil
		}
		signatures = append(signatures, list...)
	}
}

func shimHoldsKey(efivars string, key []byte) (string, error) {
	signatures, problem, err := shimKeys(efivars)
	if err != nil || problem != "" {
		return problem, err
	}
	for _, signature := range signatures {
		if signature.Type == efiCertX509 && bytes.Equal(signature.Data, key) {
			return "", nil
		}
	}
	return "MokListRT does not hold the key; enroll it with mokutil --import and confirm it in MokManager at the next start", nil
}

func kernelLockdown(securityfs string) (string, error) {
	data, err := os.ReadFile(filepath.Join(securityfs, "lockdown"))
	if errors.Is(err, fs.ErrNotExist) {
		return "the kernel has no lockdown support (CONFIG_SECURITY_LOCKDOWN_LSM); build it in and boot with lockdown=integrity", nil
	}
	if err != nil {
		return "", err
	}
	for _, mode := range strings.Fields(string(data)) {
		if strings.HasPrefix(mode, "[") && strings.HasSuffix(mode, "]") {
			switch active := strings.Trim(mode, "[]"); active {
			case "integrity", "confidentiality":
				return "", nil
			default:
				return fmt.Sprintf("kernel lockdown is %s; boot with lockdown=integrity", active), nil
			}
		}
	}
	return fmt.Sprintf("lockdown reads %q, with no active mode", strings.TrimSpace(string(data))), nil
}
