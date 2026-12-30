// Package repolayout holds the tests of where files of this repository may be.
package repolayout

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The length of testdata/root_go_files.txt. Lower it with every removed line; never raise it.
const maxRootGoFiles = 2

// The root is `package main`: the entry point, not a place for features; backend/host composes the host. testdata/root_go_files.txt lists the files that are
// there today, and it only gets shorter.
func TestNoNewGoFilesInTheRoot(t *testing.T) {
	listed, err := os.ReadFile(filepath.Join("testdata", "root_go_files.txt"))
	if err != nil {
		t.Fatal(err)
	}
	allowed := strings.Fields(string(listed))
	if len(allowed) != maxRootGoFiles {
		t.Errorf("root_go_files.txt has %d lines and maxRootGoFiles is %d. After a removal, lower the constant; never add a line.", len(allowed), maxRootGoFiles)
	}
	matches, err := filepath.Glob(filepath.Join("..", "..", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	present := make([]string, 0, len(matches))
	for _, match := range matches {
		name := filepath.Base(match)
		present = append(present, name)
		if !slices.Contains(allowed, name) {
			t.Errorf("%s is a new Go file in the repository root. Put the feature in a package under backend/ (internal/ for platform "+
				"and development tooling) and wire it in backend/host. Do not add it to root_go_files.txt.", name)
		}
	}
	for _, name := range allowed {
		if !slices.Contains(present, name) {
			t.Errorf("%s has left the repository root: delete its line from internal/repolayout/testdata/root_go_files.txt.", name)
		}
	}
}
