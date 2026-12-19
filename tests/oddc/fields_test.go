// SPDX-License-Identifier: GPL-3.0-or-later

package oddc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/JadeOpenServices/oddc/pkg/oddc"
	"github.com/JadeOpenServices/oddc/tests/fixture"
)

// A closed field takes only the values docs/FIELDS.md defines. The cases
// are the spellings a contributor is likely to type instead.
func TestClosedFieldValues(t *testing.T) {
	for name, tc := range map[string]struct {
		entity string
		path   []string
		value  any
	}{
		"EC protocol with a dash":    {"model/framework/laptop-13-amd-ryzen-7040", []string{"capabilities", "embeddedController"}, "cros-ec"},
		"EC protocol as device name": {"model/framework/laptop-13-amd-ryzen-7040", []string{"capabilities", "embeddedController"}, "acpi-ec"},
		"EC protocol as boolean":     {"model/framework/laptop-13-amd-ryzen-7040", []string{"capabilities", "embeddedController"}, true},
		"bus in capitals":            {"quickkeys/hp/03f0-0a56", []string{"bus"}, "USB"},
		"bus as driver name":         {"quickkeys/hp/03f0-0a56", []string{"bus"}, "i2c-hid"},
		"self refresh in capitals":   {"display/lgd/05a4", []string{"selfRefresh"}, "PSR1"},
		"self refresh as boolean":    {"display/lgd/05a4", []string{"selfRefresh"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			root := copyCatalog(t)
			editEntity(t, entityPath(t, root, tc.entity), func(document map[string]any) {
				object := document["data"].(map[string]any)
				for _, key := range tc.path[:len(tc.path)-1] {
					object = object[key].(map[string]any)
				}
				object[tc.path[len(tc.path)-1]] = tc.value
			})
			result := Validate(root)
			want := tc.entity + ": " + strings.Join(tc.path, ".")
			if result.Valid || !strings.Contains(strings.Join(result.Errors, "\n"), want) {
				t.Errorf("valid %v, want an error for %s, errors %v", result.Valid, want, result.Errors)
			}
		})
	}
}

// docs/FIELDS.md names every closed field and every value the validator
// accepts, so the two cannot drift apart.
func TestClosedFieldsDocumented(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(fixture.Repository, "docs", "FIELDS.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for path, values := range ClosedFieldValues() {
		if !strings.Contains(doc, "`"+path+"`") {
			t.Errorf("docs/FIELDS.md does not name %s", path)
		}
		for _, value := range values {
			if !strings.Contains(doc, "`"+value+"`") {
				t.Errorf("docs/FIELDS.md does not list %s value %s", path, value)
			}
		}
	}
}
