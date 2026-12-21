package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The capture of the connection proof. It is what two plugins said of one cluster, written to files that a host test reads:
//
//   - cloud-connections.json: the connections that the AWS plugin lists (id, name, labels and the keys it lists with each) before anything connects.
//   - cloud-catalog.json: what its catalog declares of keys once the connection is connected: the kinds, the keys of each type that declares any, and the keys that the connection holds.
//   - cloud-cluster.json: the EKS cluster that it lists, as the goldens hold a listing.
//   - cluster-connection-keys.json: the Kubernetes plugin's golden file of the keys of the estate's kubeconfig, copied as it is.
//   - manifest.json: the plugins' ids, the commit that made each file and the SDK it was built on.
//
// Nothing in them is written by hand: the AWS files are what the plugin said over the recorded exchanges, and the Kubernetes file is what its own test wrote.

// clusterTypeID is the type of the AWS plugin whose listing is captured: the one EKS cluster of the estate.
const clusterTypeID = "eks::v1::Cluster"

// ssoProfile is the profile that the proof adds to the sandbox beside the one the plugin connects: a sign-in profile that says its account, to show that the plugin lists the account as text of the
// profile and as no key of the connection.
const ssoProfile = "estate-sso"

// proofProfile is the text of the profile that the capture adds to the configuration of the sandbox: it says the account of the estate, as an SSO profile does.
func proofProfile(m manifest) string {
	identity, _ := m["identity"].(map[string]any)
	account, _ := identity["account"].(string)
	return "\n[profile " + ssoProfile + "]\nregion = " + region + "\nsso_start_url = https://estate.example.test/start\nsso_region = " + region +
		"\nsso_account_id = " + account + "\nsso_role_name = EstateReadOnly\n"
}

type capturedConnection struct {
	ID     string               `json:"id"`
	Name   string               `json:"name"`
	Labels map[string]any       `json:"labels,omitempty"`
	Keys   []link.ConnectionKey `json:"keys,omitempty"`
}

type capturedType struct {
	Type string          `json:"type"`
	Keys []link.KeyField `json:"keys"`
}

// capturedCatalog is what the catalog declares of keys. Its revision is no part of it: the plugin makes a new one every run.
type capturedCatalog struct {
	KeyKinds       []link.KindSpec      `json:"keyKinds,omitempty"`
	ConnectionKeys []link.ConnectionKey `json:"connectionKeys"`
	Types          []capturedType       `json:"types"`
}

type capturedSource struct {
	Plugin      string `json:"plugin"`
	Commit      string `json:"commit"`
	TreeChanged bool   `json:"treeChanged"`
	SDK         string `json:"sdk"`
	ClusterType string `json:"clusterType,omitempty"`
}

type capturedManifest struct {
	Note    string         `json:"note"`
	Cloud   capturedSource `json:"cloud"`
	Cluster capturedSource `json:"cluster"`
}

// proofFiles are the files of the capture, by name.
type proofFiles map[string][]byte

func (f proofFiles) add(name string, value any) error {
	var out bytes.Buffer
	if err := writeJSONTo(&out, value); err != nil {
		return err
	}
	f[name] = out.Bytes()
	return nil
}

var pluginIDLine = regexp.MustCompile(`(?m)^id:\s*(\S+)\s*$`)

// pluginID reads the id of a plugin from the declaration of its checkout.
func pluginID(checkout string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(checkout, "plugin.yaml"))
	if err != nil {
		return "", err
	}
	match := pluginIDLine.FindSubmatch(raw)
	if match == nil {
		return "", fmt.Errorf("%s declares no id", filepath.Join(checkout, "plugin.yaml"))
	}
	return string(match[1]), nil
}

// The two files of the Kubernetes plugin that the proof reads, by their place in its checkout: its copy of the estate's connection record, and its golden file of the keys that the connection lists.
const (
	kubernetesConnectionCopy = "pkg/plugin/resource/testdata/estate-eks-small/connection.json"
	kubernetesKeysGolden     = "pkg/plugin/resource/testdata/connection-keys.golden.json"
)

// copiedKubernetesKeys checks that the Kubernetes plugin's copy of the kubeconfig is the fixture's, so that its golden is the keys of the very kubeconfig the AWS side was recorded for, and returns its golden file.
func copiedKubernetesKeys(fixture, checkout string) ([]byte, error) {
	copied, err := os.ReadFile(filepath.Join(checkout, kubernetesConnectionCopy))
	if err != nil {
		return nil, err
	}
	held, err := os.ReadFile(filepath.Join(fixture, "kubernetes", "connection.json"))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(copied, held) {
		return nil, fmt.Errorf("the Kubernetes plugin's copy of the kubeconfig (%s) is not the fixture's: %s", kubernetesConnectionCopy, firstDifference(string(held), string(copied)))
	}
	return os.ReadFile(filepath.Join(checkout, kubernetesKeysGolden))
}

// runProof makes the capture over the plugin the script started, and checks it against the directory or writes it there.
func runProof(ctx context.Context, o options, p *plugin, replayed *replay, output, diagnostics io.Writer) error {
	files, err := captureProof(ctx, o, p, output)
	if err != nil {
		return err
	}
	if unmatched := replayed.unmatched; len(unmatched) > 0 {
		return fmt.Errorf("the plugin made %d requests that no recorded exchange answers:\n  %s", len(unmatched), strings.Join(unmatched, "\n  "))
	}
	if err = describeProof(ctx, o, files); err != nil {
		return err
	}
	switch {
	case o.update:
		if err = os.MkdirAll(o.proofDir, 0o755); err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if err = os.WriteFile(filepath.Join(o.proofDir, name), files[name], 0o600); err != nil {
				return err
			}
		}
		fmt.Fprintf(output, "wrote %d files of the connection proof to %s\n", len(files), o.proofDir)
		return nil
	default:
		var differ []string
		for _, name := range slices.Sorted(maps.Keys(files)) {
			held, readErr := os.ReadFile(filepath.Join(o.proofDir, name))
			switch {
			case errors.Is(readErr, os.ErrNotExist):
				differ = append(differ, name+": no file")
			case readErr != nil:
				return readErr
			case !bytes.Equal(held, files[name]):
				differ = append(differ, name+": "+firstDifference(string(held), string(files[name])))
			}
		}
		if len(differ) > 0 {
			fmt.Fprintln(diagnostics, "the plugins say something other than the capture holds; run with -proof -update to rewrite it")
			return errors.New(strings.Join(differ, "\n"))
		}
		fmt.Fprintf(output, "the connection proof's %d files are what the plugins say\n", len(files))
		return nil
	}
}

// describeProof adds the manifest, which names the plugins and the commits that made the files. It is added last, so that it says what the files were made from.
func describeProof(ctx context.Context, o options, files proofFiles) error {
	cloud, err := pluginID(o.awsPlugin)
	if err != nil {
		return err
	}
	cluster, err := pluginID(o.kubernetesPlugin)
	if err != nil {
		return err
	}
	cloudSource, err := sourceOf(ctx, o.awsPlugin, cloud, clusterTypeID)
	if err != nil {
		return err
	}
	clusterSource, err := sourceOf(ctx, o.kubernetesPlugin, cluster, "")
	if err != nil {
		return err
	}
	return files.add("manifest.json", capturedManifest{
		Note:    "The files of the connection proof. cloud-* are what the AWS plugin said over the recorded exchanges of the estate fixture; cluster-connection-keys.json is the Kubernetes plugin's golden file of the keys of the fixture's kubeconfig. scripts/links/estate-eks-small -proof makes them, and never the hand.",
		Cloud:   cloudSource,
		Cluster: clusterSource,
	})
}

// sourceOf says which plugin a checkout is, and the commit and the SDK that its files were made from.
func sourceOf(ctx context.Context, checkout, plugin, clusterType string) (capturedSource, error) {
	commit, dirty, err := revisionOf(ctx, checkout)
	if err != nil {
		return capturedSource{}, err
	}
	return capturedSource{Plugin: plugin, Commit: commit, TreeChanged: dirty, SDK: sdkVersion(checkout), ClusterType: clusterType}, nil
}

// captureProof asks the AWS plugin what it lists of its connections before it connects, connects the one profile, and reads what its catalog declares and what it lists of the cluster; and takes the
// Kubernetes plugin's golden file.
func captureProof(ctx context.Context, o options, p *plugin, output io.Writer) (proofFiles, error) {
	files := make(proofFiles)
	connections, err := p.client.LoadConnections(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the connections: %w", err)
	}
	listed := make([]capturedConnection, 0, len(connections))
	for _, connection := range connections {
		listed = append(listed, capturedConnection{ID: connection.ID, Name: connection.Name, Labels: connection.Labels, Keys: connection.Keys})
	}
	slices.SortFunc(listed, func(a, b capturedConnection) int { return strings.Compare(a.ID, b.ID) })
	if !slices.ContainsFunc(listed, func(c capturedConnection) bool { return c.ID == profile }) || !slices.ContainsFunc(listed, func(c capturedConnection) bool { return c.ID == ssoProfile }) {
		return nil, fmt.Errorf("the plugin lists %d connections, and not the profiles %q and %q", len(listed), profile, ssoProfile)
	}
	if err = files.add("cloud-connections.json", listed); err != nil {
		return nil, err
	}

	route, catalog, err := p.connect(ctx)
	if err != nil {
		return nil, err
	}
	declared := capturedCatalog{KeyKinds: catalog.KeyKinds, ConnectionKeys: catalog.ConnectionKeys, Types: []capturedType{}}
	for i := range catalog.Types {
		if len(catalog.Types[i].Keys) > 0 {
			declared.Types = append(declared.Types, capturedType{Type: catalog.Types[i].Type, Keys: catalog.Types[i].Keys})
		}
	}
	slices.SortFunc(declared.Types, func(a, b capturedType) int { return strings.Compare(a.Type, b.Type) })
	if declared.ConnectionKeys == nil {
		declared.ConnectionKeys = []link.ConnectionKey{}
	}
	if err = files.add("cloud-catalog.json", declared); err != nil {
		return nil, err
	}

	ctx = resource.WithCatalogRevision(ctx, catalog.Revision)
	index := slices.IndexFunc(catalog.Types, func(descriptor resource.ResourceType) bool { return descriptor.Type == clusterTypeID })
	if index < 0 {
		return nil, fmt.Errorf("the catalog has no %s", clusterTypeID)
	}
	cluster, err := p.listType(ctx, route, catalog.Types[index])
	if err != nil {
		return nil, err
	}
	if len(cluster.Records) != 1 {
		return nil, fmt.Errorf("the plugin lists %d clusters, and not the estate's one", len(cluster.Records))
	}
	if err = files.add("cloud-cluster.json", cluster); err != nil {
		return nil, err
	}
	fmt.Fprintf(output, "captured %d connections, the keys of %d types, and %s\n", len(listed), len(declared.Types), clusterTypeID)

	golden, err := copiedKubernetesKeys(o.fixture, o.kubernetesPlugin)
	if err != nil {
		return nil, err
	}
	files["cluster-connection-keys.json"] = golden
	return files, nil
}
