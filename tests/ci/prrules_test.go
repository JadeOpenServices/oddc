// SPDX-License-Identifier: GPL-3.0-or-later

// Package ci_test runs the scripts the GitHub workflows run, on this
// repository's own files.
package ci_test

import (
	"encoding/json"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JadeOpenServices/oddc/tests/fixture"
)

// records runs pr-rules.sh records on files, listed as the GitHub API
// lists a pull request's files, and returns its lines.
func records(t *testing.T, files []map[string]string) []string {
	t.Helper()

	input, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", filepath.Join(fixture.Repository, ".github", "scripts", "pr-rules.sh"), "records")
	command.Stdin = strings.NewReader(string(input))
	output, err := command.Output()
	if err != nil {
		t.Fatalf("pr-rules.sh records: %v", err)
	}

	return strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
}

// The rules read every evidence record a pull request adds or changes,
// each by its own name.
func TestPRRulesReadsEveryRecord(t *testing.T) {
	var files []map[string]string
	var want []string
	err := filepath.WalkDir(filepath.Join(fixture.Repository, "evidence"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			name, err := filepath.Rel(fixture.Repository, path)
			if err != nil {
				return err
			}
			files = append(files, map[string]string{"filename": filepath.ToSlash(name), "status": "added"})
			want = append(want, filepath.ToSlash(name))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("repository has no evidence")
	}
	files = append(files,
		map[string]string{"filename": "catalog/entities/model/hp/zbook-x2-g4.json", "status": "modified"},
		map[string]string{"filename": want[0], "status": "removed"},
	)

	if got := records(t, files); !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

// A record name that would change the URL the rules read it from is
// refused, never read: a query, a fragment, an escape, a parent folder or
// a line break that would hide the name from the check.
func TestPRRulesRefusesRecordNamesOutsideAURL(t *testing.T) {
	dir := "evidence/model/hp/zbook-x2-g4/"
	for _, name := range []string{
		dir + "2026-10-09.json?ref=staging&x=.json",
		dir + "2026-10-09.json#.json",
		dir + "2026-10-09%3f.json",
		dir + "../zbook-x2-g4/2026-10-09.json",
		dir + "2026-10-09\n.json",
		dir + "2026 10 09.json",
	} {
		got := records(t, []map[string]string{{"filename": name, "status": "added"}})
		if len(got) != 1 || !strings.HasSuffix(got[0], " (not a record name)") {
			t.Errorf("records(%q) = %q, want it refused", name, got)
		}
	}
}
