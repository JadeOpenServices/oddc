// SPDX-License-Identifier: GPL-3.0-or-later

package oddc

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

const SchemaVersion = "2.0.0"

type Provenance struct {
	Source string `json:"source"`
	Value  any    `json:"value"`
}

type Resolved struct {
	ModelID    string                  `json:"modelId"`
	Resolved   map[string]any          `json:"resolved"`
	Provenance map[string]Provenance   `json:"provenance"`
	History    map[string][]Provenance `json:"history"`
}

func (r *Registry) ResolveModel(
	modelID string,
	project []Overlay,
	host []Overlay,
) (Resolved, error) {
	entity, exists := r.Entities[modelID]
	if !exists {
		return Resolved{}, fmt.Errorf(
			"unknown model %q",
			modelID,
		)
	}

	if entity.Kind != "DeviceModel" {
		return Resolved{}, fmt.Errorf(
			"%q is kind %q, not DeviceModel",
			modelID,
			entity.Kind,
		)
	}

	expanded, err := r.ResolveEntity(modelID)
	if err != nil {
		return Resolved{}, err
	}

	value := cloneObject(expanded.Resolved)
	value["model"] = map[string]any{
		"id":   expanded.ID,
		"name": expanded.Name,
		"kind": expanded.Kind,
	}

	result := Resolved{
		ModelID:    modelID,
		Resolved:   value,
		Provenance: map[string]Provenance{},
		History:    map[string][]Provenance{},
	}

	owners := map[string]string{}

	if err := r.traceOwnership(
		entity.Data,
		"",
		modelID,
		map[string]bool{modelID: true},
		owners,
	); err != nil {
		return Resolved{}, err
	}

	owners["model.id"] = modelID
	owners["model.name"] = modelID
	owners["model.kind"] = modelID

	paths := make([]string, 0, len(owners))
	for path := range owners {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	for _, path := range paths {
		value, exists := Lookup(
			result.Resolved,
			path,
		)
		if !exists {
			continue
		}

		record := Provenance{
			Source: "catalog:" + owners[path],
			Value:  value,
		}

		result.Provenance[path] = record
		result.History[path] = []Provenance{
			record,
		}
	}

	for _, overlay := range project {
		if err := validateOverlay(
			overlay,
			modelID,
			"project",
		); err != nil {
			return Resolved{}, err
		}

		mergeResolved(
			result.Resolved,
			overlay.Overrides,
			"",
			"project:"+overlay.ID,
			&result,
		)
	}

	for _, overlay := range host {
		if err := validateOverlay(
			overlay,
			modelID,
			"host",
		); err != nil {
			return Resolved{}, err
		}

		mergeResolved(
			result.Resolved,
			overlay.Overrides,
			"",
			"host:"+overlay.ID,
			&result,
		)
	}

	// A security finding only lowers trust; an override that touches,
	// removes or changes one would make the machine look safer than it is.
	findings := Findings(expanded.Resolved)
	for _, overlay := range append(append([]Overlay{}, project...), host...) {
		for _, path := range overridePaths(overlay.Overrides, "") {
			for _, finding := range findings {
				if path == finding.Path || strings.HasPrefix(path, finding.Path+".") {
					return Resolved{}, fmt.Errorf("override %q touches the security finding at %s; findings change only in the catalog", overlay.ID, finding.Path)
				}
			}
		}
	}
	// The enrollment result is proven by evidence in the catalog; an
	// override that sets, changes or removes it would claim a proof the
	// machine never gave.
	for _, overlay := range append(append([]Overlay{}, project...), host...) {
		for _, path := range overridePaths(overlay.Overrides, "") {
			if path == secureBootPath || strings.HasPrefix(path, secureBootPath+".") {
				return Resolved{}, fmt.Errorf("override %q touches %s; the enrollment result changes only in the catalog", overlay.ID, secureBootPath)
			}
		}
	}
	before, _ := Lookup(expanded.Resolved, secureBootPath)
	after, _ := Lookup(result.Resolved, secureBootPath)
	if !reflect.DeepEqual(before, after) {
		return Resolved{}, fmt.Errorf("an override of %s removes or changes %s; the enrollment result changes only in the catalog", modelID, secureBootPath)
	}
	if !reflect.DeepEqual(findings, Findings(result.Resolved)) {
		return Resolved{}, fmt.Errorf("an override of %s removes or changes a security finding; findings change only in the catalog", modelID)
	}

	return result, nil
}

// overridePaths lists the paths an override sets or deletes.
func overridePaths(value any, prefix string) []string {
	object, ok := value.(map[string]any)
	if !ok || deleteMarker(value) {
		return []string{prefix}
	}
	var paths []string
	for key, child := range object {
		next := key
		if prefix != "" {
			next = prefix + "." + key
		}
		paths = append(paths, overridePaths(child, next)...)
	}
	return paths
}
