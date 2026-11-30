// SPDX-License-Identifier: GPL-3.0-or-later

package contribute_test

import (
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JadeOpenServices/oddc/internal/contribute"
	"github.com/JadeOpenServices/oddc/pkg/oddc"
	"github.com/JadeOpenServices/oddc/tests/fixture"
)

// shimSigner is the sha256 of the Microsoft UEFI CA 2011 in
// tests/fixture/testdata/uefi, the CA that signs shim.
const shimSigner = "sha256:48e99b991f57fc52f76149599bff0a58c47154229b9f8d603ac40d3500248507"

// secureBootRun is an `oddc evidence secureboot` run on a deployed model
// whose shim holds the Windows PCA, standing in as the owner's key.
type secureBootRun struct {
	registry                        *oddc.Registry
	model, workspace, date, keyFile string
	boot                            fixture.ShimBoot
	args                            []string
}

func newSecureBootRun(t *testing.T) secureBootRun {
	t.Helper()

	registry, model, _, workspace, sys, deployment := recordable(t)
	key := fixture.Certificate(t, "microsoft-windows-pca-2011")
	keyFile := filepath.Join(t.TempDir(), "MOK.der")
	fixture.Write(t, keyFile, key)
	run := secureBootRun{
		registry: registry, model: model, workspace: workspace,
		date: unusedDate(t, workspace), keyFile: keyFile,
		boot: fixture.BootedWithShim(t, key),
	}
	run.args = []string{
		"evidence", "secureboot", "--root", workspace, "--sys", sys, "--deployment", deployment,
		"--date", run.date, "--os", "NixOS 26.05", "--mok-cert", keyFile, "--shim-signer", shimSigner,
		"--efivars", run.boot.EFIVars,
	}

	return run
}

func (run secureBootRun) recordFile() string {
	return filepath.Join(run.workspace, "evidence", filepath.FromSlash(run.model), run.date+".json")
}

func (run secureBootRun) record(t *testing.T) oddc.Evidence {
	t.Helper()

	data, err := os.ReadFile(run.recordFile())
	if err != nil {
		t.Fatal(err)
	}
	var record oddc.Evidence
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}

	return record
}

// set replaces a flag's value; the command reads only the first one.
func (run *secureBootRun) set(t *testing.T, flag, value string) {
	t.Helper()

	for i := 0; i+1 < len(run.args); i++ {
		if run.args[i] == flag {
			run.args[i+1] = value
			return
		}
	}
	t.Fatalf("no %s in %v", flag, run.args)
}

// setPolicy gives the model in the workspace its policy.secureBoot entry.
func (run secureBootRun) setPolicy(t *testing.T, status, evidence string) {
	t.Helper()

	path := oddc.EntityPath(filepath.Join(run.workspace, "catalog", "entities"), run.model)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	body := document["data"].(map[string]any)
	policy, _ := body["policy"].(map[string]any)
	if policy == nil {
		policy = map[string]any{}
		body["policy"] = policy
	}
	policy["secureBoot"] = map[string]any{"status": status, "evidence": evidence}
	data, err = json.MarshalIndent(document, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	fixture.Write(t, path, append(data, '\n'))
}

// A passing run records each step and the result with what it depends
// on, and the record is one the model's policy.secureBoot entry can name.
func TestEvidenceSecureBootRecordsPass(t *testing.T) {
	run := newSecureBootRun(t)

	out := stdout(t, func() error { return contribute.RunEvidence(run.args) })
	for _, line := range []string{"pass  secureBoot.firmware", "pass  secureBoot.key", "policy.secureBoot: pass"} {
		if !strings.Contains(out, line) {
			t.Errorf("output %q, want %q", out, line)
		}
	}

	record := run.record(t)
	for _, name := range []string{
		oddc.SecureBootStepFirmware, oddc.SecureBootStepShim, oddc.SecureBootStepKey, "policy.secureBoot",
	} {
		if record.Results[name] != "pass" {
			t.Errorf("result %s = %v, want pass", name, record.Results[name])
		}
	}
	for name := range record.Results {
		if strings.HasPrefix(name, "secureBoot.") && name != oddc.SecureBootStepFirmware &&
			name != oddc.SecureBootStepShim && name != oddc.SecureBootStepKey {
			t.Errorf("result %s is not a step of the enrollment test", name)
		}
	}
	if record.Status != "runtime-verified" || record.Environment["shimSigner"] != shimSigner ||
		record.Environment["os"] != "NixOS 26.05" {
		t.Errorf("status %s, environment %v", record.Status, record.Environment)
	}
	if result := oddc.Validate(run.workspace); !result.Valid {
		t.Fatal(result.Errors)
	}

	run.setPolicy(t, "verified", record.ID)
	if result := oddc.Validate(run.workspace); !result.Valid {
		t.Fatal(result.Errors)
	}
}

// A failed step is recorded as fail, and the model's entry must then say
// failed; the reason is printed, not recorded.
func TestEvidenceSecureBootRecordsFail(t *testing.T) {
	run := newSecureBootRun(t)
	fixture.EFIVariable(t, run.boot.EFIVars, "MokListRT", fixture.ShimGUID, fixture.RuntimeVolatile,
		fixture.SignatureLists(t, fixture.Certificate(t, "microsoft-uefi-ca-2011")))

	out := stdout(t, func() error { return contribute.RunEvidence(run.args) })
	if !strings.Contains(out, "fail  secureBoot.key: ") || !strings.Contains(out, "policy.secureBoot: fail") {
		t.Errorf("output %q", out)
	}

	record := run.record(t)
	if record.Results[oddc.SecureBootStepKey] != "fail" || record.Results["policy.secureBoot"] != "fail" ||
		record.Results[oddc.SecureBootStepFirmware] != "pass" {
		t.Errorf("results %v", record.Results)
	}
	data, err := os.ReadFile(run.recordFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "mokutil") {
		t.Errorf("the reason went into the record: %s", data)
	}

	run.setPolicy(t, "verified", record.ID)
	if result := oddc.Validate(run.workspace); result.Valid {
		t.Error("a verified entry naming a failed run loaded")
	}
	run.setPolicy(t, "failed", record.ID)
	if result := oddc.Validate(run.workspace); !result.Valid {
		t.Fatal(result.Errors)
	}
}

// The owner's key is accepted as PEM too, one certificate only.
func TestEvidenceSecureBootPEMKey(t *testing.T) {
	run := newSecureBootRun(t)
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate(t, "microsoft-windows-pca-2011")})
	fixture.Write(t, run.keyFile, block)

	if err := contribute.RunEvidence(run.args); err != nil {
		t.Fatal(err)
	}
	if got := run.record(t).Results["policy.secureBoot"]; got != "pass" {
		t.Errorf("policy.secureBoot %v", got)
	}

	fixture.Write(t, run.keyFile, append(block, block...))
	run.date = unusedDate(t, run.workspace)
	err := contribute.RunEvidence(run.args)
	if err == nil || !strings.Contains(err.Error(), "more than one PEM block") {
		t.Errorf("two certificates: %v", err)
	}
}

// Nothing is written when the test cannot run, when it is asked to take a
// result it measures from the command line, or without what it depends on.
func TestEvidenceSecureBootRefused(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(t *testing.T, run *secureBootRun)
		want string
	}{
		"no efivarfs": {func(t *testing.T, run *secureBootRun) {
			run.set(t, "--efivars", filepath.Join(run.boot.EFIVars, "missing"))
		}, "cannot run here"},
		"result given": {func(t *testing.T, run *secureBootRun) {
			run.args = append(run.args, "--result", "policy.secureBoot=pass")
		}, "this command measures it"},
		"step given": {func(t *testing.T, run *secureBootRun) {
			run.args = append(run.args, "--result", "secureBoot.key=pass")
		}, "this command measures it"},
		"signer not a digest": {func(t *testing.T, run *secureBootRun) {
			run.set(t, "--shim-signer", "microsoft")
		}, "is not sha256"},
		"no key": {func(t *testing.T, run *secureBootRun) {
			fixture.Write(t, run.keyFile, []byte("not a certificate"))
		}, "MOK.der"},
	} {
		run := newSecureBootRun(t)
		c.edit(t, &run)

		err := contribute.RunEvidence(run.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if _, err := os.Stat(run.recordFile()); !os.IsNotExist(err) {
			t.Errorf("%s: a record was written: %v", name, err)
		}
	}
}
