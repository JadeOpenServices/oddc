// SPDX-License-Identifier: GPL-3.0-or-later

package contribute

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/JadeOpenServices/oddc/internal/cli"
	"github.com/JadeOpenServices/oddc/pkg/oddc"
)

var shimSignerDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// runSecureBootEvidence runs the Secure Boot enrollment test on the
// booted machine and records its steps and the policy.secureBoot result.
// It reads efivarfs and securityfs as the calling user and writes only
// the workspace. The key and anything derived from it stay out of the
// record; the reasons for a failed step are printed, not recorded.
func runSecureBootEvidence(args []string) error {
	certificate := cli.Value(args, "--mok-cert", "")
	signer := cli.Value(args, "--shim-signer", "")
	if certificate == "" || signer == "" {
		return errors.New("usage: oddc evidence secureboot --mok-cert FILE --shim-signer sha256:HEX [--efivars DIR] [--securityfs DIR] [record flags]")
	}
	if !shimSignerDigest.MatchString(signer) {
		return fmt.Errorf("--shim-signer %q is not sha256: and 64 lowercase hex digits", signer)
	}
	key, err := readCertificate(certificate)
	if err != nil {
		return err
	}

	steps, err := oddc.CheckSecureBootEnrollment(
		cli.Value(args, "--efivars", "/sys/firmware/efi/efivars"),
		cli.Value(args, "--securityfs", "/sys/kernel/security"),
		key,
	)
	if err != nil {
		return fmt.Errorf("the Secure Boot test cannot run here, nothing recorded: %w", err)
	}

	results := map[string]any{}
	for _, step := range steps {
		results[step.Name] = step.Result
		if step.Reason == "" {
			fmt.Printf("%s  %s\n", step.Result, step.Name)
		} else {
			fmt.Printf("%s  %s: %s\n", step.Result, step.Name, step.Reason)
		}
	}
	result := oddc.SecureBootResult(steps)
	results["policy.secureBoot"] = result
	fmt.Printf("policy.secureBoot: %s\n", result)

	return recordEvidence(args, results, map[string]any{"shimSigner": signer}, "runtime-verified")
}

// readCertificate is the DER of the one certificate in file, PEM or DER.
func readCertificate(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if block, rest := pem.Decode(data); block != nil {
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("%s holds a PEM %s, not a CERTIFICATE", file, block.Type)
		}
		if next, _ := pem.Decode(rest); next != nil {
			return nil, fmt.Errorf("%s holds more than one PEM block; give the one key shim should hold", file)
		}
		data = block.Bytes
	}
	parsed, err := x509.ParseCertificate(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}

	return parsed.Raw, nil
}
