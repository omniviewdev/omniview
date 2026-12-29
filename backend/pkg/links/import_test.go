package links

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The index answers a lookup with the resources of every connection that is open, and a caller's reach is applied by the one reader, the hub, to what it reads: so the index is not bound to a
// window, a page, a plugin or a relay, and no service that a window calls holds it. The files of the host that import it are the ones that fill it, and nothing else.
func TestOnlyTheFilesThatFillTheIndexImportIt(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	allowed := map[string]string{
		"backend/host/host.go": "makes the index, gives it to the ingest and closes it",
		filepath.Join("backend", "pkg", "plugin", "resource", "graph_ingest_linkindex.go"): "the ingest fills it, and asks the connections it follows to list again",
		filepath.Join("backend", "pkg", "plugin", "resource", "graph_query_linksource.go"): "gives the hub the one reader of it, which is the only way a read gets at it",
		filepath.Join("backend", "pkg", "graphquery", "links.go"):                          "the hub reads it, through the Reader, and applies the reach of the call to what it reads",
		filepath.Join("backend", "pkg", "graphquery", "links_join.go"):                     "the hub joins the live ends from it, after the reach of the call",
		filepath.Join("backend", "pkg", "graphquery", "links_cover.go"):                    "the hub says how far the index is to be trusted, for the connections the caller reads",
		filepath.Join("backend", "pkg", "graphquery", "contribution.go"):                   "the hub joins a contribution from it, and holds every end to the reach of the call",
		filepath.Join("backend", "pkg", "graphquery", "contribution_declared.go"):          "the hub names by it the ends that declarations give a contribution, so that one that a key gives too is one; it reads nothing of the index",
	}
	const path = "github.com/omniviewdev/omniview/backend/pkg/links"
	var importers []string
	require.NoError(t, filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, file)
		if entry.IsDir() {
			if top := strings.Split(relative, string(filepath.Separator))[0]; relative != "." && top != "backend" && top != "internal" && top != "cmd" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") || strings.HasPrefix(relative, filepath.Join("backend", "pkg", "links")+string(filepath.Separator)) {
			return nil
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, spec := range parsed.Imports {
			if imported, _ := strconv.Unquote(spec.Path.Value); imported == path {
				importers = append(importers, relative)
			}
		}
		return nil
	}))

	for _, importer := range importers {
		_, ok := allowed[importer]
		assert.True(t, ok, "%s imports the live key index, which only the files that fill it do: what a window may read is decided by the hub", importer)
	}
	for file, why := range allowed {
		assert.Contains(t, importers, file, "%s %s, and does not import it any more: the list of this test is out of date", file, why)
	}
}

func TestTheIndexImportsNoWindowNoPluginAndNoRelay(t *testing.T) {
	forbidden := []string{"github.com/wailsapp/", "github.com/omniviewdev/omniview/backend/pkg/plugin/", "github.com/omniviewdev/omniview/internal/mcprelay", "github.com/omniviewdev/omniview/backend/pkg/graphquery"}
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, spec := range parsed.Imports {
			imported, unquoteErr := strconv.Unquote(spec.Path.Value)
			require.NoError(t, unquoteErr)
			for _, prefix := range forbidden {
				assert.False(t, strings.HasPrefix(imported, prefix), "%s imports %s: the index is read by the hub and fed by the ingest, and knows neither", entry.Name(), imported)
			}
		}
	}
}
