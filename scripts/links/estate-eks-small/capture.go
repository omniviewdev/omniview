package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the proof of the hub reads of the two plugins is a capture, kept beside the test that reads it (the fixture itself is the history seam's, and the script only reads it):
//
//   - aws/golden/<type>.json: what the AWS plugin lists of each type of the estate, which is the body the hub's keys are read from;
//   - aws/catalog.json: what the AWS plugin declares in its catalog of keys, of the kinds it adds and of its connection, for each type that declares keys or records its lists, with the descriptors
//     that the host's planner reads, so that the planner is tried on the plugin's own descriptors;
//   - kubernetes/keys.json: the declaration golden of the Kubernetes plugin, which that plugin's own test keeps equal to its key table and to the rule of each API group;
//   - manifest.json: the commit and the SDK of each plugin that made them, as a note: -check prints what it ran on and does not compare it.
//
// The files hold what the plugins give and never a value written by hand. The exchanges that answer the plugin beside the fixture's own (aws/exchanges) are the one thing a person writes, each marked handwritten.

// defaultCaptures is where the captures are kept.
const defaultCaptures = "backend/pkg/graphquery/testdata/estate-eks-small-links"

// The two plugins of the estate, as their directories of the captures name them.
const (
	pluginAWS        = "aws"
	pluginKubernetes = "kubernetes"
)

// extraCaptureFiles is the number of files of a capture that are not listings: the catalog and the declaration golden.
const extraCaptureFiles = 2

// kubernetesKeysFile is the declaration golden of the Kubernetes plugin, in a checkout of it.
const kubernetesKeysFile = "pkg/plugin/resource/resourcers/testdata/keys.golden.json"

// catalogCapture is the catalog of the AWS plugin as far as links read it.
//
// The catalog's revision is left out: it is an opaque token that differs on each start of the plugin, and no declaration depends on it.
type catalogCapture struct {
	Provider string `json:"provider"`
	// TypeCount is how many types the catalog has, those that declare keys or record their lists and those that do not.
	TypeCount      int                  `json:"typeCount"`
	KeyKinds       []link.KindSpec      `json:"keyKinds"`
	ConnectionKeys []link.ConnectionKey `json:"connectionKeys"`
	// Types are the descriptors of the types that declare keys or record their lists, by name.
	Types []resource.ResourceType `json:"types"`
}

func captureCatalog(catalog resource.Catalog) catalogCapture {
	captured := catalogCapture{
		Provider: catalog.Provider, TypeCount: len(catalog.Types),
		KeyKinds: catalog.KeyKinds, ConnectionKeys: catalog.ConnectionKeys, Types: nil,
	}
	for _, descriptor := range catalog.Types {
		if len(descriptor.Keys) > 0 || (descriptor.History != nil && descriptor.History.RecordListings) {
			captured.Types = append(captured.Types, descriptor)
		}
	}
	slices.SortFunc(captured.Types, func(a, b resource.ResourceType) int { return cmp.Compare(a.Type, b.Type) })
	return captured
}

// captureFiles are the files of a capture by their path under the directory of the captures, but the manifest. kubernetesKeys is nil when the Kubernetes plugin was not asked.
func captureFiles(catalog resource.Catalog, listings []listing, kubernetesKeys []byte) (map[string][]byte, error) {
	files := make(map[string][]byte, len(listings)+extraCaptureFiles)
	for _, listed := range listings {
		encoded, err := encodeListing(listed)
		if err != nil {
			return nil, err
		}
		files[filepath.Join("aws", "golden", strings.ReplaceAll(listed.Type, "::", ".")+".json")] = encoded
	}
	var out bytes.Buffer
	if err := writeJSONTo(&out, captureCatalog(catalog)); err != nil {
		return nil, err
	}
	files[filepath.Join("aws", "catalog.json")] = out.Bytes()
	if kubernetesKeys != nil {
		files[filepath.Join(pluginKubernetes, "keys.json")] = kubernetesKeys
	}
	return files, nil
}

// kubernetesDeclarationsTest is the test of the Kubernetes plugin that keeps its declaration golden equal to its key table and to the rule of each API group, and the package it is in.
const (
	kubernetesDeclarationsTest = "TestTheKeysTheHostIsGivenAreTheGolden"
	kubernetesDeclarationsPkg  = "./pkg/plugin/resource/resourcers"
)

// kubernetesDeclarations reads the declaration golden of a checkout of the Kubernetes plugin, after the plugin's own test has held the golden to what the plugin declares: a declaration that changed
// while its golden did not is a failure here, and no stale golden is copied.
func kubernetesDeclarations(ctx context.Context, checkout string) ([]byte, error) {
	if err := runKubernetesGoldenTest(ctx, checkout, kubernetesDeclarationsPkg, kubernetesDeclarationsTest); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(checkout, kubernetesKeysFile))
	if err != nil {
		return nil, fmt.Errorf("read the declaration golden of the Kubernetes plugin: %w", err)
	}
	return raw, nil
}

// reportRevision says which commit of a plugin a check ran on.
func reportRevision(ctx context.Context, output io.Writer, plugin, checkout string) error {
	commit, dirty, err := revisionOf(ctx, checkout)
	if err != nil {
		return err
	}
	changed := ""
	if dirty {
		changed = ", with uncommitted changes"
	}
	fmt.Fprintf(output, "the %s plugin is at %s (SDK %s)%s\n", plugin, commit, sdkVersion(checkout), changed)
	return nil
}

// reportRevisions says which commit of each plugin that was given a check ran on.
func reportRevisions(ctx context.Context, o options, output io.Writer) error {
	for _, plugin := range []struct{ name, checkout string }{{pluginAWS, o.awsPlugin}, {pluginKubernetes, o.kubernetesPlugin}} {
		if plugin.checkout == "" {
			continue
		}
		if err := reportRevision(ctx, output, plugin.name, plugin.checkout); err != nil {
			return err
		}
	}
	return nil
}

// checkCaptures compares the files with those of a directory. update is the flags that would rewrite them.
func checkCaptures(captures string, files map[string][]byte, update string, diagnostics io.Writer) error {
	var differ []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		want, err := os.ReadFile(filepath.Join(captures, name))
		switch {
		case errors.Is(err, os.ErrNotExist):
			differ = append(differ, name+": no file")
		case err != nil:
			return err
		case !bytes.Equal(files[name], want):
			differ = append(differ, name+": "+firstDifference(string(want), string(files[name])))
		}
	}
	if len(differ) > 0 {
		fmt.Fprintf(diagnostics, "the plugins give something other than the captures hold; run with %s to rewrite them\n", update)
		return errors.New(strings.Join(differ, "\n"))
	}
	return nil
}

// updateCaptures writes the files of a capture, the manifest among them.
func updateCaptures(o options, files map[string][]byte, output io.Writer) error {
	for name, content := range files {
		path := filepath.Join(o.captures, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			return err
		}
	}
	fmt.Fprintf(output, "wrote %d capture files\n", len(files))
	return nil
}

// captureManifest is the manifest of the captures: the commit and the SDK of each plugin that made them, and where the tests of the host find each plugin's declarations. -update writes it.
func captureManifest(ctx context.Context, o options, types []string, output io.Writer) ([]byte, error) {
	made := manifest{}
	for _, plugin := range []struct{ name, checkout string }{{pluginAWS, o.awsPlugin}, {pluginKubernetes, o.kubernetesPlugin}} {
		commit, dirty, err := revisionOf(ctx, plugin.checkout)
		if err != nil {
			return nil, err
		}
		made.set(map[string]any{"commit": commit, "treeChanged": dirty, "sdk": sdkVersion(plugin.checkout)}, plugin.name)
		if dirty {
			fmt.Fprintf(output, "note: the %s checkout has uncommitted changes, so its commit does not say what made these captures\n", plugin.name)
		}
	}
	// The tests of the host read the plugins' names, the form of each plugin's declarations, and the types whose bodies are captured from here, and name no plugin themselves.
	made.set(map[string]any{"declarations": filepath.ToSlash(filepath.Join("aws", "catalog.json")), "form": "catalog", "bodies": filepath.ToSlash(filepath.Join("aws", "golden")), "types": types}, "plugins", pluginAWS)
	made.set(map[string]any{"declarations": filepath.ToSlash(filepath.Join("kubernetes", "keys.json")), "form": "table"}, "plugins", pluginKubernetes)
	made.set("What the real plugins give of the estate of the fixture, for the proof of the hub: see capture.go in scripts/links/estate-eks-small. Written by `go run ./scripts/links/estate-eks-small -aws-plugin <checkout> -kubernetes-plugin <checkout> -update`.", "description")
	var out bytes.Buffer
	if err := writeJSONTo(&out, made); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
