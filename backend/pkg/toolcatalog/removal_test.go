package toolcatalog

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The removal gates keep what the tool catalog replaces from coming back. Each
// gate names a phase of the tool catalog plan (section 11) and is off until that
// phase has deleted what it forbids: the phase that deletes it turns its gate on
// in the same change, so the deletion can never be undone unseen. TC0 adds the
// test with every gate off; TC5 ends with every gate on.
//
// A gate scans the Go files under its directories (the whole host tree when it
// names none). This file is skipped, since it spells every pattern out.
type removalGate struct {
	name string
	// phase is the tool catalog phase that deletes what the gate forbids, and so turns it on.
	phase string
	on    bool
	// dirs are the repository-relative directories the gate scans; none means the whole tree.
	dirs    []string
	pattern *regexp.Regexp
	// found is a line the pattern must match and clean one it must not: they keep a gate that is still off from rotting.
	found, clean string
}

const removalTestFile = "backend/pkg/toolcatalog/removal_test.go"

//nolint:lll // A table: each row names what it forbids and leaves unset the fields it does not use.
func removalGates() []removalGate {
	return []removalGate{
		{
			name: "no pkg/v1/tools import, no tools capability and no tools controller", phase: "TC1", on: true,
			pattern: regexp.MustCompile(`pkg/v1/tools\b|\bCapabilityTools\b|\bcapability\.Tools\b|backend/pkg/plugin/tools"`),
			found:   `sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"`, clean: `"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"`,
		},
		{
			name: "no BuildCatalog", phase: "TC1", on: true,
			pattern: regexp.MustCompile(`\bBuildCatalog\b`),
			found:   `catalog := BuildCatalog(r.tools.ListAll())`, clean: `catalog, err := BuildResourceCatalog(ctx, snapshot, routes)`,
		},
		{
			name: "no _resource_discover or _list_connections in the relay", phase: "TC5",
			dirs:    []string{"internal/mcprelay"},
			pattern: regexp.MustCompile(`_resource_discover|_list_connections`),
			found:   `"action-fixture_resource_discover",`, clean: `"omniview_connections",`,
		},
		{
			name: "no resourceToolName", phase: "TC5",
			pattern: regexp.MustCompile(`\bresourceToolName\b`),
			found:   `info.MCPName = resourceToolName(route.PluginID, label)`, clean: `info.MCPName = entryName(route.PluginID, label)`,
		},
		{
			name: "no instructions telling agents to call catalog first", phase: "TC5",
			pattern: regexp.MustCompile("operation `catalog` to learn the live operations"),
			found:   "\t\t\"operation `catalog` to learn the live operations and their arguments. \" +", clean: "\t\t\"Search with `omniview_tools_search`, then describe and call. \" +",
		},
		{
			name: "no ListTools or ToolView on the relay service", phase: "TC6",
			dirs:    []string{"internal/mcprelay"},
			pattern: regexp.MustCompile(`\bToolView\b|func \([^)]*\b(?:ServiceWrapper|Relay)\) ListTools\(`),
			found:   `func (s *ServiceWrapper) ListTools(scope Scope) ([]ToolView, error) {`, clean: `func (s *ServiceWrapper) GetStatus() Status {`,
		},
		{
			name: "no mcp/tools_changed event", phase: "TC6",
			pattern: regexp.MustCompile(`mcp/tools_changed`),
			found:   `EventToolsChanged  = "mcp/tools_changed"`, clean: `EventConfigChanged = "mcp/config_changed"`,
		},
		{
			name: "no HostFamily interface in the actions package", phase: "TC2", on: true,
			dirs:    []string{"backend/pkg/actions"},
			pattern: regexp.MustCompile(`\btype HostFamily interface\b`),
			found:   `type HostFamily interface {`, clean: `type HostRunner int`,
		},
	}
}

// skippedDirs hold no host Go source that a gate is about: dependencies and build output.
func skippedDirs() map[string]bool {
	return map[string]bool{".git": true, "node_modules": true, "dist": true, "build": true}
}

// repositoryRoot is the directory with go.mod above the test's working directory.
func repositoryRoot(tb testing.TB) string {
	tb.Helper()
	dir, err := os.Getwd()
	require.NoError(tb, err)
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(tb, dir, parent, "no go.mod above the working directory")
		dir = parent
	}
}

// scanGate lists, as "path:line: text", every line of the gate's files that its pattern matches.
func scanGate(tb testing.TB, root string, gate removalGate) []string {
	tb.Helper()
	dirs := gate.dirs
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	var hits []string
	for _, dir := range dirs {
		start := filepath.Join(root, dir)
		walkErr := filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if path != start && skippedDirs()[entry.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			relative, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			relative = filepath.ToSlash(relative)
			if filepath.Ext(path) != ".go" || relative == removalTestFile {
				return nil
			}
			hits = append(hits, scanFile(tb, path, relative, gate.pattern)...)
			return nil
		})
		require.NoError(tb, walkErr)
	}
	return hits
}

func scanFile(tb testing.TB, path, relative string, pattern *regexp.Regexp) []string {
	tb.Helper()
	file, err := os.Open(path)
	require.NoError(tb, err)
	defer func() { require.NoError(tb, file.Close()) }()
	var hits []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for line := 1; scanner.Scan(); line++ {
		if pattern.MatchString(scanner.Text()) {
			hits = append(hits, relative+":"+strconv.Itoa(line)+": "+strings.TrimSpace(scanner.Text()))
		}
	}
	require.NoError(tb, scanner.Err())
	return hits
}

// The gates that are on pass over the host tree. While every gate is off the
// tree is not read at all.
func TestRemovalGates(t *testing.T) {
	var on []removalGate
	for _, gate := range removalGates() {
		if gate.on {
			on = append(on, gate)
		}
	}
	if len(on) == 0 {
		return
	}
	root := repositoryRoot(t)
	for _, gate := range on {
		t.Run(gate.name, func(t *testing.T) {
			require.Empty(t, scanGate(t, root, gate), "deleted in %s and must not come back", gate.phase)
		})
	}
}

// Every gate, on or off, catches the line it exists for and lets a clean line
// pass, and every gate is named once.
func TestRemovalGatePatterns(t *testing.T) {
	names := map[string]bool{}
	for _, gate := range removalGates() {
		require.False(t, names[gate.name], "gate %q is listed twice", gate.name)
		names[gate.name] = true
		require.True(t, gate.pattern.MatchString(gate.found), "gate %q does not match %q", gate.name, gate.found)
		require.False(t, gate.pattern.MatchString(gate.clean), "gate %q matches %q", gate.name, gate.clean)
		require.Regexp(t, `^TC[0-9]$`, gate.phase)
	}
}

// A gate scans only what it names, skips dependencies and this file, and reports where a hit is.
func TestScanGate(t *testing.T) {
	root := t.TempDir()
	write := func(path, text string) {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	write("internal/mcprelay/relay.go", "package mcprelay\n\nconst name = \"alpha_list_connections\"\n")
	write("internal/mcprelay/clean.go", "package mcprelay\n")
	write("backend/pkg/other/other.go", "package other\n\nconst name = \"alpha_list_connections\"\n")
	write("backend/pkg/toolcatalog/removal_test.go", "package toolcatalog\n\nconst name = \"alpha_list_connections\"\n")
	write("node_modules/dep/dep.go", "package dep\n\nconst name = \"alpha_list_connections\"\n")
	write("internal/mcprelay/notes.md", "alpha_list_connections\n")

	gate := removalGate{name: "scan", phase: "TC5", pattern: regexp.MustCompile(`_list_connections`), found: "", clean: "", on: true, dirs: nil}
	require.Equal(t, []string{
		"backend/pkg/other/other.go:3: const name = \"alpha_list_connections\"",
		"internal/mcprelay/relay.go:3: const name = \"alpha_list_connections\"",
	}, scanGate(t, root, gate))

	gate.dirs = []string{"internal/mcprelay"}
	require.Equal(t, []string{"internal/mcprelay/relay.go:3: const name = \"alpha_list_connections\""}, scanGate(t, root, gate))
}

// A checkout whose own directory is named like a skipped one is still scanned; only what is below it is skipped.
func TestScanGateRootNamedLikeASkippedDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "build")
	write := func(path, text string) {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	write("internal/mcprelay/relay.go", "package mcprelay\n\nconst name = \"alpha_list_connections\"\n")
	write("build/generated.go", "package generated\n\nconst name = \"alpha_list_connections\"\n")

	gate := removalGate{name: "scan", phase: "TC5", pattern: regexp.MustCompile(`_list_connections`), found: "", clean: "", on: true, dirs: nil}
	require.Equal(t, []string{"internal/mcprelay/relay.go:3: const name = \"alpha_list_connections\""}, scanGate(t, root, gate))
}
