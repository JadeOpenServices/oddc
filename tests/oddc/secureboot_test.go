// SPDX-License-Identifier: GPL-3.0-or-later

package oddc_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/JadeOpenServices/oddc/pkg/oddc"
)

// shimSigner is the digest of a CA certificate that signs gjallarOS's
// shim, taken from its shim facts.
const shimSigner = "sha256:48e99b991f57fc52f76149599bff0a58c47154229b9f8d603ac40d3500248507"

// enrollment is a real model with a passing record, the record's file and
// its ID.
type enrollment struct {
	model, record, id string
}

// enrollments lists, for every model with a passing record that names
// its BIOS version, its newest such record.
func enrollments(t *testing.T) []enrollment {
	t.Helper()

	newest := map[string]Evidence{}
	files := map[string]string{}
	for _, file := range evidenceFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var record Evidence
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		if record.Status != "runtime-verified" && record.Status != "hardware-validated" {
			continue
		}
		if _, has := record.Environment["bios"]; !has {
			continue
		}
		if previous, seen := newest[record.DeviceID]; !seen || record.ObservedAt > previous.ObservedAt {
			newest[record.DeviceID] = record
			files[record.DeviceID] = file
		}
	}

	var found []enrollment
	for _, model := range models(t, catalog(t)) {
		if record, has := newest[model]; has {
			found = append(found, enrollment{model, files[model], record.ID})
		}
	}
	if len(found) == 0 {
		t.Fatal("no model has a passing record with a BIOS version")
	}

	return found
}

// recordEnrollment gives a copied record a policy.secureBoot result and the
// environment it needs, and the model the entry naming it.
func recordEnrollment(t *testing.T, root string, e enrollment, result, status string) {
	t.Helper()

	editEntity(t, filepath.Join(root, e.record), func(document map[string]any) {
		document["results"].(map[string]any)["policy.secureBoot"] = result
		document["environment"].(map[string]any)["shimSigner"] = shimSigner
	})
	editEntity(t, entityPath(t, root, e.model), func(document map[string]any) {
		data := document["data"].(map[string]any)
		policy, _ := data["policy"].(map[string]any)
		if policy == nil {
			policy = map[string]any{}
			data["policy"] = policy
		}
		policy["secureBoot"] = map[string]any{"status": status, "evidence": e.id}
	})
}

// A result the model's own record proves loads, and recording it changes
// neither the closure nor what hardware-validated evidence must hold.
func TestSecureBootRecorded(t *testing.T) {
	for _, e := range enrollments(t) {
		for status, result := range map[string]string{"verified": "pass", "failed": "fail"} {
			root := copyCatalog(t)
			before, err := LoadRegistry(root)
			if err != nil {
				t.Fatal(err)
			}
			closure, err := before.Closure(e.model)
			if err != nil {
				t.Fatal(err)
			}

			recordEnrollment(t, root, e, result, status)
			registry, err := LoadRegistry(root)
			if err != nil {
				t.Fatalf("%s %s: %v", e.model, status, err)
			}
			if result := Validate(root); !result.Valid {
				t.Errorf("%s %s: %+v", e.model, status, result)
			}

			if got, err := registry.Closure(e.model); err != nil || got != closure {
				t.Errorf("%s %s: closure %s (%v), want %s", e.model, status, got, err, closure)
			}
			required, err := registry.Requirements(e.model)
			if err != nil {
				t.Fatal(err)
			}
			if _, has := required["policy.secureBoot"]; has {
				t.Errorf("%s: hardware-validated evidence must hold policy.secureBoot", e.model)
			}
		}
	}
}

// Every entry or record that does not tie the result to the model's own
// evidence is refused.
func TestSecureBootRefused(t *testing.T) {
	e := enrollments(t)[0]
	other := ""
	for _, candidate := range enrollments(t) {
		if candidate.model != e.model {
			other = candidate.id
		}
	}
	if other == "" {
		t.Fatal("need a second model with a passing record")
	}

	model := func(edit func(entry map[string]any)) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			editEntity(t, entityPath(t, root, e.model), func(document map[string]any) {
				policy := document["data"].(map[string]any)["policy"].(map[string]any)
				edit(policy["secureBoot"].(map[string]any))
			})
		}
	}
	record := func(edit func(document map[string]any)) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			editEntity(t, filepath.Join(root, e.record), edit)
		}
	}
	environment := func(edit func(environment map[string]any)) func(*testing.T, string) {
		return record(func(document map[string]any) {
			edit(document["environment"].(map[string]any))
		})
	}

	plants := map[string]func(*testing.T, string){
		"an extra field": model(func(entry map[string]any) { entry["method"] = "shim" }),
		"no evidence":    model(func(entry map[string]any) { delete(entry, "evidence") }),
		"no status":      model(func(entry map[string]any) { delete(entry, "status") }),
		"status experimental": model(func(entry map[string]any) {
			entry["status"] = "experimental"
		}),
		"an unknown record":        model(func(entry map[string]any) { entry["evidence"] = e.id + "-x" }),
		"another model's record":   model(func(entry map[string]any) { entry["evidence"] = other }),
		"verified on a fail":       model(func(entry map[string]any) { entry["status"] = "verified" }),
		"a record without results": record(func(document map[string]any) { delete(document["results"].(map[string]any), "policy.secureBoot") }),
		"a result unknown": record(func(document map[string]any) {
			document["results"].(map[string]any)["policy.secureBoot"] = "unknown"
		}),
		"verified on a detected record": func(t *testing.T, root string) {
			model(func(entry map[string]any) { entry["status"] = "verified" })(t, root)
			record(func(document map[string]any) {
				document["status"] = "detected"
				document["results"].(map[string]any)["policy.secureBoot"] = "pass"
			})(t, root)
		},
		"no shimSigner":    environment(func(environment map[string]any) { delete(environment, "shimSigner") }),
		"a bad shimSigner": environment(func(environment map[string]any) { environment["shimSigner"] = "48e99b99" }),
		"no bios":          environment(func(environment map[string]any) { delete(environment, "bios") }),
		"an empty os":      environment(func(environment map[string]any) { environment["os"] = " " }),
		"no oddc":          environment(func(environment map[string]any) { delete(environment, "oddc") }),
		"a reference": func(t *testing.T, root string) {
			editEntity(t, entityPath(t, root, e.model), func(document map[string]any) {
				policy := document["data"].(map[string]any)["policy"].(map[string]any)
				policy["secureBoot"] = map[string]any{"ref": "vendor/framework"}
			})
		},
	}

	for name, plant := range plants {
		root := copyCatalog(t)
		recordEnrollment(t, root, e, "fail", "failed")
		if _, err := LoadRegistry(root); err != nil {
			t.Fatalf("%s: the unplanted copy fails: %v", name, err)
		}
		plant(t, root)
		expectRefused(t, root, "policy.secureBoot with "+name)
	}
}

// No overlay sets, changes or removes the enrollment result.
func TestSecureBootOverlayRefused(t *testing.T) {
	e := enrollments(t)[0]
	root := copyCatalog(t)
	recordEnrollment(t, root, e, "fail", "failed")
	registry, err := LoadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	untouched := catalog(t)

	deleted := map[string]any{"$delete": true}
	overrides := map[string]map[string]any{
		"a status":         nest("policy.secureBoot.status", "verified"),
		"a record":         nest("policy.secureBoot.evidence", e.id),
		"a deletion":       nest("policy.secureBoot", deleted),
		"a policy removed": nest("policy", deleted),
	}
	for name, override := range overrides {
		for _, kind := range []string{"project", "host"} {
			layer := []Overlay{overlay(kind, e.model, override)}
			project, host := layer, []Overlay(nil)
			if kind == "host" {
				project, host = nil, layer
			}
			_, err := registry.ResolveModel(e.model, project, host)
			if err == nil || !strings.Contains(err.Error(), "policy.secureBoot") {
				t.Errorf("%s overlay with %s: %v, want a refusal", kind, name, err)
			}
		}
	}

	// A model without a result can't gain one from an overlay either.
	set := nest("policy.secureBoot", map[string]any{"status": "verified", "evidence": e.id})
	if _, err := untouched.ResolveModel(e.model, nil, []Overlay{overlay("host", e.model, set)}); err == nil {
		t.Error("host overlay set policy.secureBoot on an untested model")
	}
}
