package graphquery

import (
	"context"
	"encoding/json"
	"go/ast"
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

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The hub is the one reader of the seam: a headless check runner imports it, and so it imports no window, no plugin and no relay.
func TestTheHubImportsNoWindowNoPluginAndNoRelay(t *testing.T) {
	forbidden := []string{"github.com/wailsapp/", "github.com/omniviewdev/omniview/backend/pkg/plugin/", "github.com/omniviewdev/omniview/internal/mcprelay"}
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, spec := range file.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			require.NoError(t, unquoteErr)
			for _, prefix := range forbidden {
				assert.False(t, strings.HasPrefix(path, prefix), "%s imports %s", entry.Name(), path)
			}
		}
	}
}

// Nothing but the seam, its kit and the hub names the reads of the seam: every other reader goes through the hub, so that what a caller may read is decided in one
// place. The test parses what the host is made of, skips a file that does not import the seam, and finds a name of its reader or its backend.
func TestOnlyTheHubReadsTheSeam(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var found []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		if entry.IsDir() {
			if outsideTheHost(relative) {
				return filepath.SkipDir
			}
			return nil
		}
		if !readsTheSeamByRule(path, relative) {
			return nil
		}
		named, parseErr := seamReadersNamedIn(path)
		for _, name := range named {
			found = append(found, relative+": graphhistory."+name)
		}
		return parseErr
	}))
	assert.Empty(t, found, "these name the reader or the backend of the seam: they read through the hub")
}

// outsideTheHost is true for a directory of the repository that holds no host code a window's read passes through.
func outsideTheHost(relative string) bool {
	top := strings.Split(relative, string(filepath.Separator))[0]
	return relative != "." && top != "backend" && top != "internal"
}

// readsTheSeamByRule is true for a source file that must not name the reader of the seam: every file but the seam's own, the hub's and the tests'.
func readsTheSeamByRule(path, relative string) bool {
	if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
		return false
	}
	for _, prefix := range []string{filepath.Join("backend", "pkg", "graphhistory"), filepath.Join("backend", "pkg", "graphquery")} {
		if strings.HasPrefix(relative, prefix+string(filepath.Separator)) {
			return false
		}
	}
	return true
}

// seamReadersNamedIn lists the reader and backend types of the seam that a source file names.
func seamReadersNamedIn(path string) ([]string, error) {
	const seam = "github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		return nil, err
	}
	local := ""
	for _, spec := range file.Imports {
		if imported, _ := strconv.Unquote(spec.Path.Value); imported == seam {
			local = "graphhistory"
			if spec.Name != nil {
				local = spec.Name.Name
			}
		}
	}
	var named []string
	if local == "" {
		return named, nil
	}
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, isIdent := selector.X.(*ast.Ident); isIdent && x.Name == local && (selector.Sel.Name == "Reader" || selector.Sel.Name == "Backend") {
			named = append(named, selector.Sel.Name)
		}
		return true
	})
	return named, nil
}

// The limits the hub holds every read to are the seam's own bounds, and no other part of the host defines a second.
func TestLimits(t *testing.T) {
	for name, pair := range map[string][2]int{
		"depth":         {MaxNeighbourhoodDepth, graphhistory.MaxNeighbourhoodDepth},
		"nodes":         {MaxNeighbourhoodNodes, graphhistory.MaxNeighbourhoodNodes},
		"relationships": {MaxRelationshipFilters, graphhistory.MaxRelationshipFilters},
		"versions":      {MaxHistoryVersions, graphhistory.MaxHistoryVersions},
		"changes":       {MaxChangeEntries, graphhistory.MaxChangeEntries},
		"matches":       {MaxFindResults, graphhistory.MaxFindResults},
		"labels":        {MaxFindLabels, graphhistory.MaxFindLabels},
		"hops":          {MaxPathHops, graphhistory.MaxPathHops},
		"runs":          {MaxActionRuns, graphhistory.MaxActionRuns},
		"rows":          {MaxStatementRows, graphhistory.MaxStatementRows},
		"statement":     {MaxStatementBytes, graphhistory.MaxStatementBytes},
		"parameters":    {MaxStatementParamsBytes, graphhistory.MaxStatementParamsBytes},
		"units":         {MaxCoverageUnits, graphhistory.MaxCoverageUnits},
		"unobserved":    {MaxUnobserved, graphhistory.MaxUnobserved},
		"catalog":       {MaxCatalogEntries, graphhistory.MaxCatalogEntries},
		"allow":         {MaxAllow, graphhistory.MaxAllow},
		"text":          {MaxText, graphhistory.MaxNameBytes},
	} {
		assert.Equal(t, pair[1], pair[0], name)
	}
	// The cursor is the one bound that is not the seam's own: a window is given the seam's longest cursor sealed, with the nonce and the tag of the cipher the hub seals it
	// with, in base 64 without padding.
	assert.Equal(t, sealedNonceBytes, newCursors().aead.NonceSize())
	assert.Equal(t, sealedTagBytes, newCursors().aead.Overhead())
	assert.Equal(t, MaxCursorBytes, cursorEncoding.EncodedLen(sealedNonceBytes+graphhistory.MaxCursorBytes+sealedTagBytes))
	assert.Equal(t, 10_000, MaxRelated)
	// The live graph, the settings, the agent's tool and the page's request validation held these numbers before they were the table's: the walk the page asks for is
	// the walk the history answers.
	assert.Equal(t, 5, MaxNeighbourhoodDepth)
	assert.Equal(t, 250, MaxNeighbourhoodNodes)
}

// A limit is defined once, in limits.go: the names that other packages defined a second one under are gone, and nothing reads them.
func TestNoSecondDefinitionOfALimit(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	names := []string{"maxSubgraphDepth", "maxSubgraphNodes", "maxDependencyTreeDepth", "MaxResultItems", "maxGraphHistoryDepth"}
	var found []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		if entry.IsDir() {
			if outsideTheHost(relative) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || relative == filepath.Join("backend", "pkg", "graphquery", "guarantees_test.go") {
			return nil
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, name := range names {
			if strings.Contains(string(body), name) {
				found = append(found, relative+": "+name)
			}
		}
		return nil
	}))
	assert.Empty(t, found, "a limit is defined once, in the table of this package")
}

// A resource is its subject, its plugin and the key of its address: the JSON of a resource is the JSON of the subject with two members more, and the subject is
// what the SDK names it by. The same file is read by the runtime through the generated model, so that Go and TypeScript agree on the shape.
func TestResourceRoundTrip(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "resource.json"))
	require.NoError(t, err)

	var resource Resource
	require.NoError(t, json.Unmarshal(data, &resource))
	encoded, err := json.Marshal(resource)
	require.NoError(t, err)
	assert.JSONEq(t, string(data), string(encoded), "a resource keeps every member it was read with")

	var subject resourcev2.Subject
	require.NoError(t, json.Unmarshal(data, &subject))
	assert.Equal(t, resource.Subject, subject, "the subject of a resource is the subject the SDK reads from the same JSON")
	require.NotNil(t, subject.Part)
	require.NotNil(t, subject.Reference.Incarnation)

	key, err := resourcev2.AddressKey(subject.Reference.Address)
	require.NoError(t, err)
	assert.Equal(t, key, resource.AddressKey, "the key is the key of the address the subject holds")

	rebuilt := Resource{PluginID: resource.PluginID, Subject: subject, AddressKey: key}
	assert.Equal(t, resource, rebuilt)
}

// The translation of an envelope never leaves an environment handle where the history wrote one, whatever it is given: it names a connection, or it fails.
func FuzzEnvelope(f *testing.F) {
	for _, seed := range []string{
		`{"version":1,"graph":{"nodes":[{"ref":{"env":"ENV","kind":"k","name":"a"},"labels":{"env":"a"},"attrs":{"env":"b"}}],"edges":[{"type":"owns","src_ref":{"env":"ENV","kind":"k","name":"a"},"dst_ref":{"env":"ENV","kind":"k","name":"b"}}]}}`,
		`{"version":1,"columns":[{"name":"n","type":"node"}],"rows":[[{"node":0}]],"graph":{"nodes":[{"ref":{"env":"ENV","kind":"pods","scope":"","name":"a"},"labels":{}}],"edges":[]},"meta":{"unobserved":[{"env":"ENV","kind":"nodes","scope":"","name":""}]}}`,
		`{"version":1,"graph":{"nodes":[{"Ref":{"ENV":"ENV","kind":"pods","scope":"","name":"a"}}],"edges":[{"src_ref":{"env":"ENV","kind":"pods","scope":"","name":"a"},"dst_ref":{"env":"ENV","kind":"pods","scope":"","name":"b"},"sense":"forward"}]}}`,
		`{"Version":1,"GRAPH":{"EDGES":[{"SRC_REF":{"env":"ENV","kind":"k","name":"n"},"DST_REF":{"env":"ENV","kind":"k","name":"m"}}]},"META":{"UNOBSERVED":[{"env":"ENV","kind":"k","scope":""}]}}`,
		`{"version":1,"graph":null,"meta":null}`,
		`{"version":1,"graph":{"nodes":[{"ref":{"env":"OTHER","kind":"pods","name":"a"}}]}}`,
		`null`,
		`[]`,
		`{"graph":{"nodes":[{"ref":null}]}}`,
	} {
		f.Add([]byte(seed))
	}
	reach := reachOfTypes("ENV", "pods", "nodes", "k", "po")
	f.Fuzz(func(t *testing.T, raw []byte) {
		c := &call{reach: reach, hub: &Hub{admit: func(context.Context, string, access.Location) error { return nil }}}

		out, err := c.envelopeOf(context.Background(), raw)

		if err != nil {
			return
		}
		var root map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(out, &root))
		assert.JSONEq(t, "3", string(root["version"]))
		requireNoEnvironment(t, root)
	})
}

// requireNoEnvironment finds every reference of an envelope, in whichever spelling of its names, and fails when one still names an environment.
func requireNoEnvironment(t *testing.T, root map[string]json.RawMessage) {
	t.Helper()
	member := func(object map[string]json.RawMessage, name string) json.RawMessage {
		for key, value := range object {
			if strings.EqualFold(key, name) {
				return value
			}
		}
		return nil
	}
	object := func(raw json.RawMessage) map[string]json.RawMessage {
		var members map[string]json.RawMessage
		_ = json.Unmarshal(raw, &members)
		return members
	}
	list := func(raw json.RawMessage) []json.RawMessage {
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		return items
	}
	check := func(raw json.RawMessage) map[string]json.RawMessage {
		fields := object(raw)
		require.NotNil(t, fields, "missing reference object")
		for _, forbidden := range []string{"env", "environment", "ref", "src_ref", "dst_ref"} {
			assert.Nil(t, member(fields, forbidden), "unexpected %s in %s", forbidden, raw)
		}
		return fields
	}
	graph := object(member(root, "graph"))
	for _, node := range list(member(graph, "nodes")) {
		resource := check(member(check(node), "resource"))
		check(member(resource, "route"))
		reference := check(member(resource, "reference"))
		address := check(member(reference, "address"))
		for _, entry := range list(member(address, "scope")) {
			check(entry)
		}
	}
	for _, edge := range list(member(graph, "edges")) {
		check(edge)
	}
	for _, population := range list(member(object(member(root, "meta")), "unobserved")) {
		check(population)
	}
}
