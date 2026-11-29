// SPDX-License-Identifier: GPL-3.0-or-later

package oddc

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// A model's Secure Boot enrollment result is policy.secureBoot in the
// model's own entity: {"status": "verified" | "failed", "evidence": ID}.
// ID is an evidence record of that model whose policy.secureBoot result
// says so. A model without the entry is untested. The entry is not part
// of the closure; this check binds it to the evidence instead.

const (
	secureBootKey  = "secureBoot"
	secureBootPath = "policy." + secureBootKey
)

// secureBootResults maps each status to the result its record must hold.
var secureBootResults = map[string]string{
	"verified": "pass",
	"failed":   "fail",
}

// secureBootEnvironment are the environment fields a record with a
// policy.secureBoot result needs: what the result depends on. shimSigner
// is the sha256 digest of the CA certificate that signed the shim the
// machine booted, as "sha256:<hex>".
var secureBootEnvironment = []string{"bios", "oddc", "os", "shimSigner"}

// secureBootRecordProblem tells what keeps a record's policy.secureBoot
// result from counting, or "" when it has none or it is complete.
func secureBootRecordProblem(record Evidence) string {
	result, has := record.Results[secureBootPath]
	if !has {
		return ""
	}
	if result != "pass" && result != "fail" {
		return fmt.Sprintf("result %s=%v must be pass or fail", secureBootPath, result)
	}
	for _, field := range secureBootEnvironment {
		value, _ := record.Environment[field].(string)
		if strings.TrimSpace(value) == "" {
			return fmt.Sprintf("a %s result needs environment.%s", secureBootPath, field)
		}
	}
	if signer := record.Environment["shimSigner"].(string); !closureDigest.MatchString(signer) {
		return fmt.Sprintf("environment.shimSigner %q is not a sha256 digest", signer)
	}

	return ""
}

// validateSecureBoot checks every model's enrollment result against its
// evidence. Anything it cannot tie to a record fails closed.
func (r *Registry) validateSecureBoot() error {
	ids := make([]string, 0, len(r.Entities))
	for id, entity := range r.Entities {
		if entity.Kind == "DeviceModel" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	for _, id := range ids {
		if err := r.validateModelSecureBoot(id); err != nil {
			return fmt.Errorf("%s %s: %w", id, secureBootPath, err)
		}
	}

	return nil
}

func (r *Registry) validateModelSecureBoot(id string) error {
	resolved, err := r.ResolveEntity(id)
	if err != nil {
		return err
	}
	value, exists := Lookup(resolved.Resolved, secureBootPath)
	if !exists {
		return nil
	}

	// Each model proves its own enrollment: the entry is the model's,
	// never something it references.
	own, _ := Lookup(r.Entities[id].Data, secureBootPath)
	if own == nil || !reflect.DeepEqual(own, value) {
		return fmt.Errorf("must be set in the model itself, not through a reference")
	}

	entry, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("must be an object with status and evidence")
	}
	keys := make([]string, 0, len(entry))
	for key := range entry {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if !slices.Equal(keys, []string{"evidence", "status"}) {
		return fmt.Errorf("has %s, want exactly evidence and status", strings.Join(keys, ", "))
	}

	status, _ := entry["status"].(string)
	want, ok := secureBootResults[status]
	if !ok {
		return fmt.Errorf("status %v must be verified or failed", entry["status"])
	}
	evidence, _ := entry["evidence"].(string)
	if evidence == "" {
		return fmt.Errorf("evidence %v must name a record of the model", entry["evidence"])
	}

	records, err := r.ModelEvidence(id)
	if err != nil {
		return err
	}
	var found []Evidence
	for _, record := range records {
		if record.ID == evidence {
			found = append(found, record)
		}
	}
	if len(found) != 1 {
		return fmt.Errorf("evidence %q matches %d records of the model, want 1", evidence, len(found))
	}
	record := found[0]

	if got := record.Results[secureBootPath]; got != want {
		return fmt.Errorf("is %s, but record %s has %s=%v, want %s", status, evidence, secureBootPath, got, want)
	}
	// Enrollment worked only on a deployment of the model: the record must
	// show the machine was this model and ran it.
	if status == "verified" && !slices.Contains(passingStatuses, record.Status) {
		return fmt.Errorf("is verified, but record %s is %s, want one of %s", evidence, record.Status, strings.Join(passingStatuses, ", "))
	}

	return nil
}
