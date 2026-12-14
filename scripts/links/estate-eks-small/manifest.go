package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// A manifest is the manifest.json of the fixture. The script reads the types it lists, and writes what it made: the operations that were
// recorded, and the commit of the AWS plugin that made the goldens. It keeps the rest as it is, so the file is a map whose keys are written in
// order.
type manifest map[string]any

func manifestFile(fixture string) string { return filepath.Join(fixture, "manifest.json") }

func readManifest(fixture string) (manifest, error) {
	raw, err := os.ReadFile(manifestFile(fixture))
	if err != nil {
		return nil, err
	}
	var m manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", manifestFile(fixture), err)
	}
	return m, nil
}

// awsTypes are the AWS types of the estate, which the script lists and the goldens hold.
func (m manifest) awsTypes() ([]string, error) {
	aws, _ := m["aws"].(map[string]any)
	list, _ := aws["types"].([]any)
	types := make([]string, 0, len(list))
	for _, item := range list {
		name, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("the manifest lists a type that is not text: %v", item)
		}
		types = append(types, name)
	}
	if len(types) == 0 {
		return nil, errors.New("the manifest lists no AWS type")
	}
	return types, nil
}

// set puts a value at a path of keys, and makes the objects on the way.
func (m manifest) set(value any, path ...string) {
	node := map[string]any(m)
	for _, key := range path[:len(path)-1] {
		next, ok := node[key].(map[string]any)
		if !ok {
			next = make(map[string]any)
			node[key] = next
		}
		node = next
	}
	node[path[len(path)-1]] = value
}

// clusterIdentity is what the connection of the Kubernetes plugin and the EKS cluster of the AWS plugin share: the API server and the
// certificate authority. The recorded cluster has them as the connection does, whatever the emulator made up.
type clusterIdentity struct {
	Server, CertificateAuthorityData string
}

// connection reads the identity of the cluster from the connection record of the fixture.
func (m manifest) connection(fixture string) (clusterIdentity, error) {
	raw, err := os.ReadFile(filepath.Join(fixture, "kubernetes", "connection.json"))
	if err != nil {
		return clusterIdentity{}, err
	}
	var record struct {
		Kubeconfig struct {
			Clusters []struct {
				Cluster struct {
					Server                   string `json:"server"`
					CertificateAuthorityData string `json:"certificate-authority-data"`
				} `json:"cluster"`
			} `json:"clusters"`
		} `json:"kubeconfig"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		return clusterIdentity{}, err
	}
	if len(record.Kubeconfig.Clusters) != 1 {
		return clusterIdentity{}, fmt.Errorf("the connection record holds %d clusters, and not one", len(record.Kubeconfig.Clusters))
	}
	cluster := record.Kubeconfig.Clusters[0].Cluster
	return clusterIdentity{Server: cluster.Server, CertificateAuthorityData: cluster.CertificateAuthorityData}, nil
}
