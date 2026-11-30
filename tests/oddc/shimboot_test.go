// SPDX-License-Identifier: GPL-3.0-or-later

package oddc_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	. "github.com/JadeOpenServices/oddc/pkg/oddc"
	"github.com/JadeOpenServices/oddc/tests/fixture"
)

// stepResults maps each step to its result, and fails the test unless
// every step ran.
func stepResults(t *testing.T, steps []SecureBootStep) map[string]SecureBootStep {
	t.Helper()

	got := map[string]SecureBootStep{}
	for _, step := range steps {
		got[step.Name] = step
	}
	for _, name := range []string{SecureBootStepFirmware, SecureBootStepShim, SecureBootStepKey, SecureBootStepLockdown} {
		if _, ran := got[name]; !ran {
			t.Fatalf("step %s did not run: %+v", name, steps)
		}
	}

	return got
}

// shim signed by the UEFI CA, holding the owner's key: here the Windows
// PCA stands in as the enrolled key, the UEFI CA as one it must not take
// for it.
func TestSecureBootEnrollmentPasses(t *testing.T) {
	key := fixture.Certificate(t, "microsoft-windows-pca-2011")
	other := fixture.Certificate(t, "microsoft-uefi-ca-2011")

	for name, boot := range map[string]fixture.ShimBoot{
		"only key":    fixture.BootedWithShim(t, key),
		"second list": fixture.BootedWithShim(t, other, key),
	} {
		steps, err := CheckSecureBootEnrollment(boot.EFIVars, boot.SecurityFS, key)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, step := range stepResults(t, steps) {
			if step.Result != "pass" || step.Reason != "" {
				t.Errorf("%s: %+v", name, step)
			}
		}
		if got := SecureBootResult(steps); got != "pass" {
			t.Errorf("%s: result %s", name, got)
		}
	}

	// shim splits a long list into MokListRT, MokListRT1, ...
	boot := fixture.BootedWithShim(t, other)
	fixture.EFIVariable(t, boot.EFIVars, "MokListRT1", fixture.ShimGUID, fixture.RuntimeVolatile, fixture.SignatureLists(t, key))
	steps, err := CheckSecureBootEnrollment(boot.EFIVars, boot.SecurityFS, key)
	if err != nil || SecureBootResult(steps) != "pass" {
		t.Errorf("split list: %+v %v", steps, err)
	}
}

// Each way the machine can fall short fails its step with the reason, and
// the result; the other steps still run and pass.
func TestSecureBootEnrollmentFails(t *testing.T) {
	key := fixture.Certificate(t, "microsoft-windows-pca-2011")
	other := fixture.Certificate(t, "microsoft-uefi-ca-2011")

	for _, c := range []struct {
		name   string
		break_ func(t *testing.T, boot fixture.ShimBoot)
		failed []string
		reason string
	}{
		{"secure boot off", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "SecureBoot", fixture.GlobalGUID, fixture.RuntimeVolatile, []byte{0})
		}, []string{SecureBootStepFirmware}, "Secure Boot is off"},
		{"setup mode", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "SetupMode", fixture.GlobalGUID, fixture.RuntimeVolatile, []byte{1})
		}, []string{SecureBootStepFirmware}, "setup mode"},
		{"no SecureBoot variable", func(t *testing.T, boot fixture.ShimBoot) {
			remove(t, filepath.Join(boot.EFIVars, "SecureBoot-"+fixture.GlobalGUID))
		}, []string{SecureBootStepFirmware}, "no SecureBoot"},
		{"no shim", func(t *testing.T, boot fixture.ShimBoot) {
			remove(t, filepath.Join(boot.EFIVars, "MokListRT-"+fixture.ShimGUID))
		}, []string{SecureBootStepShim, SecureBootStepKey}, "did not start"},
		// A non-volatile MokListRT outlived a boot or was written by
		// someone other than shim before the kernel.
		{"stored key list", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile|fixture.NonVolatile, fixture.SignatureLists(t, key))
		}, []string{SecureBootStepShim, SecureBootStepKey}, "attributes 0x7"},
		{"shim validation off", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "MokSBStateRT", fixture.ShimGUID, fixture.RuntimeVolatile, []byte{1})
		}, []string{SecureBootStepShim}, "MokSBStateRT is set"},
		{"other key", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile, fixture.SignatureLists(t, other))
		}, []string{SecureBootStepKey}, "does not hold the key"},
		{"truncated key list", func(t *testing.T, boot fixture.ShimBoot) {
			list := fixture.SignatureLists(t, other, key)
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile, list[:len(list)-1])
		}, []string{SecureBootStepKey}, "does not parse"},
		{"stored continuation", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile, fixture.SignatureLists(t, other))
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT1", fixture.ShimGUID, fixture.RuntimeVolatile|fixture.NonVolatile, fixture.SignatureLists(t, key))
		}, []string{SecureBootStepKey}, "MokListRT1 has attributes"},
		{"lockdown none", func(t *testing.T, boot fixture.ShimBoot) {
			fixture.Write(t, filepath.Join(boot.SecurityFS, "lockdown"), []byte("[none] integrity confidentiality\n"))
		}, []string{SecureBootStepLockdown}, "lockdown=integrity"},
		{"no lockdown LSM", func(t *testing.T, boot fixture.ShimBoot) {
			remove(t, filepath.Join(boot.SecurityFS, "lockdown"))
		}, []string{SecureBootStepLockdown}, "CONFIG_SECURITY_LOCKDOWN_LSM"},
	} {
		boot := fixture.BootedWithShim(t, key)
		c.break_(t, boot)

		steps, err := CheckSecureBootEnrollment(boot.EFIVars, boot.SecurityFS, key)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for name, step := range stepResults(t, steps) {
			want := "pass"
			for _, failed := range c.failed {
				if name == failed {
					want = "fail"
				}
			}
			if step.Result != want {
				t.Errorf("%s: %s %s (%s), want %s", c.name, name, step.Result, step.Reason, want)
			}
			if want == "fail" && step.Reason == "" {
				t.Errorf("%s: %s failed with no reason", c.name, name)
			}
		}
		if !strings.Contains(stepResults(t, steps)[c.failed[0]].Reason, c.reason) {
			t.Errorf("%s: reason %q, want %q", c.name, stepResults(t, steps)[c.failed[0]].Reason, c.reason)
		}
		if got := SecureBootResult(steps); got != "fail" {
			t.Errorf("%s: result %s", c.name, got)
		}
	}
}

// Where the test cannot look, or finds something no kernel shows there,
// it does not run and returns no steps to record.
func TestSecureBootEnrollmentCannotRun(t *testing.T) {
	key := fixture.Certificate(t, "microsoft-windows-pca-2011")
	mokList := func(boot fixture.ShimBoot) string {
		return filepath.Join(boot.EFIVars, "MokListRT-"+fixture.ShimGUID)
	}

	for _, c := range []struct {
		name   string
		break_ func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot
		want   string
	}{
		{"no efivarfs", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			boot.EFIVars = filepath.Join(boot.EFIVars, "missing")
			return boot
		}, "no efivarfs"},
		{"securityfs not mounted", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			remove(t, filepath.Join(boot.SecurityFS, "lsm"))
			return boot
		}, "no securityfs"},
		// A FIFO would block a plain read forever.
		{"FIFO", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			remove(t, mokList(boot))
			if err := syscall.Mkfifo(mokList(boot), 0o644); err != nil {
				t.Fatal(err)
			}
			return boot
		}, "not a regular file"},
		{"link", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			list := filepath.Join(t.TempDir(), "list")
			fixture.EFIVariable(t, filepath.Dir(list), "list", "x", fixture.RuntimeVolatile, fixture.SignatureLists(t, key))
			remove(t, mokList(boot))
			if err := os.Symlink(list+"-x", mokList(boot)); err != nil {
				t.Fatal(err)
			}
			return boot
		}, "symbolic link"},
		{"larger than a variable", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			fixture.EFIVariable(t, boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile, make([]byte, 1<<20+1))
			return boot
		}, "larger than"},
		{"no attribute word", func(t *testing.T, boot fixture.ShimBoot) fixture.ShimBoot {
			fixture.Write(t, mokList(boot), []byte{6, 0})
			return boot
		}, "no attribute word"},
	} {
		boot := c.break_(t, fixture.BootedWithShim(t, key))

		done := make(chan struct{})
		var steps []SecureBootStep
		var err error
		go func() {
			steps, err = CheckSecureBootEnrollment(boot.EFIVars, boot.SecurityFS, key)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the check blocked", c.name)
		}
		if err == nil || !strings.Contains(err.Error(), c.want) || steps != nil {
			t.Errorf("%s: %+v, %v; want an error with %q and no steps", c.name, steps, err, c.want)
		}
	}
}

// The parser reads the real lists the way the firmware lays them out and
// refuses any list whose sizes do not add up.
func TestParseSignatureLists(t *testing.T) {
	key := fixture.Certificate(t, "microsoft-windows-pca-2011")
	other := fixture.Certificate(t, "microsoft-uefi-ca-2011")
	lists := fixture.SignatureLists(t, other, key)

	signatures, err := ParseSignatureLists(lists)
	if err != nil {
		t.Fatal(err)
	}
	if len(signatures) != 2 || string(signatures[1].Data) != string(key) ||
		signatures[0].Type != fixture.X509GUID || signatures[0].Owner != fixture.ShimGUID {
		t.Errorf("got %d signatures: %+v", len(signatures), signatures)
	}

	for name, edit := range map[string]func([]byte){
		"list size past the end": func(b []byte) { b[16]++ },
		"header size too large":  func(b []byte) { b[20] = 0xff },
		"entry size not whole":   func(b []byte) { b[24]-- },
		"entry size zero":        func(b []byte) { b[24], b[25], b[26], b[27] = 0, 0, 0, 0 },
	} {
		broken := append([]byte(nil), lists...)
		edit(broken)
		if _, err := ParseSignatureLists(broken); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

func remove(t *testing.T, path string) {
	t.Helper()

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
