// SPDX-License-Identifier: GPL-3.0-or-later

package oddc

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// closedFields are the entity fields with a closed set of values, by
// their path below an entity's data. docs/FIELDS.md defines each value;
// a new value is added there and here in the same change.
var closedFields = map[string][]string{
	"bus":                             {"pci", "usb", "hid", "i2c", "edid"},
	"capabilities.embeddedController": {"cros_ec", "acpi"},
	"selfRefresh":                     {"psr1", "psr2", "none"},
}

// fieldValueErrors checks every entity's closed fields.
func (r *Registry) fieldValueErrors() []string {
	var errs []string
	for id, entity := range r.Entities {
		for path, allowed := range closedFields {
			value, ok := Lookup(entity.Data, path)
			if !ok {
				continue
			}
			if text, _ := value.(string); !slices.Contains(allowed, text) {
				errs = append(errs, fmt.Sprintf("%s: %s %v is not one of %s (docs/FIELDS.md)", id, path, value, strings.Join(allowed, ", ")))
			}
		}
	}
	sort.Strings(errs)
	return errs
}

// ClosedFieldValues returns a copy of the closed fields and their values,
// so tests can check that docs/FIELDS.md lists every one.
func ClosedFieldValues() map[string][]string {
	values := make(map[string][]string, len(closedFields))
	for path, allowed := range closedFields {
		values[path] = slices.Clone(allowed)
	}
	return values
}
