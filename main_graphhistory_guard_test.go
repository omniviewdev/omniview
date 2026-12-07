package main

import (
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

// graph-history: remove at publication
const (
	// reservedOverlayFile is the name of the one file a private build adds to the root of this module with a build
	// overlay.
	reservedOverlayFile = "graphhistory_private.go"
	// reservedBuildTag is the build tag a private build compiles with.
	reservedBuildTag = "graphhistory_private"
)

// graph-history: remove at publication
// namesTag reports whether a build constraint mentions tag anywhere in it, also negated.
func namesTag(expr constraint.Expr, tag string) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return e.Tag == tag
	case *constraint.NotExpr:
		return namesTag(e.X, tag)
	case *constraint.AndExpr:
		return namesTag(e.X, tag) || namesTag(e.Y, tag)
	case *constraint.OrExpr:
		return namesTag(e.X, tag) || namesTag(e.Y, tag)
	default:
		return false
	}
}

// graph-history: remove at publication
// carriesReservedTag reports whether a Go file has a build constraint that names the reserved tag. Only the constraints
// before the package clause count: a mention of the tag anywhere else in a file is not a constraint.
func carriesReservedTag(path string) (bool, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return false, err
	}
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			if !constraint.IsGoBuild(comment.Text) {
				continue
			}
			expr, parseErr := constraint.Parse(comment.Text)
			if parseErr != nil {
				return false, fmt.Errorf("%s: %w", path, parseErr)
			}
			if namesTag(expr, reservedBuildTag) {
				return true, nil
			}
		}
	}
	return false, nil
}

// graph-history: remove at publication
// reservedTraces lists what in the tree under root only a private build may hold: a file with the name the private build
// injects, and a Go file whose build constraint names the tag the private build compiles with. Every path is
// slash-separated and relative to root.
func reservedTraces(t testing.TB, root string) []string {
	t.Helper()
	var found []string
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "dist", ".local", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if entry.Name() == reservedOverlayFile {
			found = append(found, relative+": a file that only a private build adds")
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		carries, err := carriesReservedTag(path)
		if carries {
			found = append(found, fmt.Sprintf("%s: carries the build tag %s", relative, reservedBuildTag))
		}
		return err
	})
	require.NoError(t, walkErr)
	sort.Strings(found)
	return found
}

// graph-history: remove at publication
// TestPublicTreeHoldsNothingOfThePrivateBuild: public CI builds every file of the tree that the public tags select, so a
// private import in one of them fails it. It never builds a file that only the reserved tag selects, and a file with the
// reserved name is the one a private build replaces, so neither may be in the tree: nothing public would catch what
// they import or do.
func TestPublicTreeHoldsNothingOfThePrivateBuild(t *testing.T) {
	require.Empty(t, reservedTraces(t, "."),
		"the public tree must hold neither the file a private build injects nor a file only a private build compiles")
}

// graph-history: remove at publication
// TestReservedTraceScanFindsEachTraceAndOnlyThose is the negative control of the scan above: it is silent on a tree that
// has no trace of a private build, and names every trace of a tree that has all of them. It also scans from the working
// directory as the real test does, so that a scan that skips its own root cannot pass.
func TestReservedTraceScanFindsEachTraceAndOnlyThose(t *testing.T) {
	write := func(root, name, content string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
	}
	constraintOf := func(expression string) string { return "//go:build " + expression + "\n\npackage backend\n" }

	clean := t.TempDir()
	write(clean, "backend/plain.go", "package backend\n")
	write(clean, "backend/other_tag.go", constraintOf("ui_next && !windows"))
	write(clean, "backend/similar_tag.go", constraintOf(reservedBuildTag+"x || x"+reservedBuildTag))
	write(clean, "backend/only_a_word.go", "package backend\n\n// "+reservedBuildTag+"\n\nconst word = \""+reservedBuildTag+"\"\n")
	write(clean, "backend/in_the_doc.go", "// Package backend is built with the tag "+reservedBuildTag+".\n"+"package backend\n")
	write(clean, "backend/similar_name.go", "package backend\n")
	write(clean, "backend/not_"+reservedOverlayFile, "package backend\n")
	write(clean, "node_modules/dependency/"+reservedOverlayFile, constraintOf(reservedBuildTag))
	write(clean, "backend/testdata/"+reservedOverlayFile, constraintOf(reservedBuildTag))
	require.Empty(t, reservedTraces(t, clean), "similar names, a mention that is no constraint, and the directories the scan does not enter are no traces")

	dirty := t.TempDir()
	write(dirty, reservedOverlayFile, "package main\n")
	write(dirty, "backend/stray/"+reservedOverlayFile, "package stray\n")
	write(dirty, "backend/tagged.go", constraintOf(reservedBuildTag))
	write(dirty, "backend/negated_test.go", "// Copyright.\n\n"+constraintOf("linux && !"+reservedBuildTag))
	write(dirty, "backend/grouped.go", constraintOf("(darwin || "+reservedBuildTag+") && cgo"))
	expected := []string{
		"backend/grouped.go: carries the build tag " + reservedBuildTag,
		"backend/negated_test.go: carries the build tag " + reservedBuildTag,
		"backend/stray/" + reservedOverlayFile + ": a file that only a private build adds",
		"backend/tagged.go: carries the build tag " + reservedBuildTag,
		reservedOverlayFile + ": a file that only a private build adds",
	}
	require.Equal(t, expected, reservedTraces(t, dirty))

	t.Chdir(dirty)
	require.Equal(t, expected, reservedTraces(t, "."), "a scan from the working directory sees the same traces")
}
