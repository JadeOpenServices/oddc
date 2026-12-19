// SPDX-License-Identifier: GPL-3.0-or-later

package oddc_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// evidenceFiles returns every real evidence record.
func evidenceFiles(t *testing.T) []string {
	t.Helper()

	var files []string
	err := filepath.WalkDir("evidence", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && filepath.Ext(path) == ".json" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(files) == 0 {
		t.Fatal("catalog has no evidence")
	}

	return files
}

// Evidence lives below the model it is about.
func TestBrokenCatalogMisplacedEvidence(t *testing.T) {
	registry := catalog(t)

	for _, path := range evidenceFiles(t) {
		for _, other := range models(t, registry) {
			if strings.HasPrefix(path, filepath.Join("evidence", filepath.FromSlash(other))+string(filepath.Separator)) {
				continue
			}

			root := copyCatalog(t)
			target := filepath.Join(root, "evidence", filepath.FromSlash(other), filepath.Base(path))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(root, path), target); err != nil {
				t.Fatal(err)
			}

			expectRefused(t, root, path+" stored below "+other)
		}
	}
}

// Evidence must name a model, not any other entity, even when stored
// below that entity.
func TestBrokenCatalogEvidenceForNonModel(t *testing.T) {
	registry := catalog(t)

	for _, path := range evidenceFiles(t) {
		root := copyCatalog(t)

		var model, component string
		editEntity(t, filepath.Join(root, path), func(document map[string]any) {
			model = document["deviceId"].(string)
			component = collectRefs(registry.Entities[model].Data)[0]
			document["deviceId"] = component
		})

		target := filepath.Join(root, "evidence", filepath.FromSlash(component), filepath.Base(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, path), target); err != nil {
			t.Fatal(err)
		}

		expectRefused(t, root, path+" pointing at "+component+" of "+model)
	}
}

// Evidence names drivers only for components of its model.
func TestBrokenCatalogEvidenceDriverForOtherComponent(t *testing.T) {
	registry := catalog(t)

	for _, path := range evidenceFiles(t) {
		root := copyCatalog(t)

		var other string
		editEntity(t, filepath.Join(root, path), func(document map[string]any) {
			own := collectRefs(registry.Entities[document["deviceId"].(string)].Data)
			for _, model := range models(t, registry) {
				for _, ref := range collectRefs(registry.Entities[model].Data) {
					if other == "" && registry.Entities[ref].Data["driver"] != nil && !slices.Contains(own, ref) {
						other = ref
					}
				}
			}
			document["drivers"] = map[string]any{other: []any{registry.Entities[other].Data["driver"]}}
		})
		if other == "" {
			t.Skip("every component with a driver belongs to every model")
		}

		expectRefused(t, root, path+" with drivers for "+other)
	}
}

// Evidence is named for the day it records, as oddc evidence record names
// it. Anything else in the name is refused: a "?" or "#" would change the
// URL the pull request rules read the record from, and another day would
// not be the record's own.
func TestBrokenCatalogEvidenceName(t *testing.T) {
	for _, path := range evidenceFiles(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			ObservedAt string `json:"observedAt"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}

		for _, name := range []string{
			record.ObservedAt + ".json?ref=staging&x=.json",
			record.ObservedAt + ".json#.json",
			"r.json",
			"1999-01-01.json",
			record.ObservedAt + "-x.json",
		} {
			root := copyCatalog(t)
			if err := os.Rename(filepath.Join(root, path), filepath.Join(root, filepath.Dir(path), name)); err != nil {
				t.Fatal(err)
			}

			expectRefused(t, root, path+" named "+name)
		}
	}
}
