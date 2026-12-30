package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// The capture of the connection proof is checked two ways. With the plugin checkouts, which CI has none of, the script runs the plugins again and compares what they say with the committed files. Without
// them, the committed files are read for what the proof's tests expect of each other, so that a capture that was edited, or made from a tree that was not committed, is found.

const committedProof = "../../../backend/pkg/plugin/resource/testdata/connection-proof"

// TestTheCommittedProofIsWhatThePluginsSay runs the script over the checkouts that ESTATE_AWS_PLUGIN and ESTATE_KUBERNETES_PLUGIN name. It is skipped when they are not set: the script needs a build of the AWS
// plugin and the Kubernetes plugin's tests, and neither is in this repository.
func TestTheCommittedProofIsWhatThePluginsSay(t *testing.T) {
	aws, kubernetes := os.Getenv("ESTATE_AWS_PLUGIN"), os.Getenv("ESTATE_KUBERNETES_PLUGIN")
	if aws == "" || kubernetes == "" {
		t.Skip("set ESTATE_AWS_PLUGIN and ESTATE_KUBERNETES_PLUGIN to checkouts of the two plugins to compare the committed capture with what they say")
	}
	command := exec.CommandContext(t.Context(), "go", "run", ".", "-aws-plugin", aws, "-kubernetes-plugin", kubernetes, "-proof", "-check",
		"-fixture", "../../../"+defaultFixture, "-proof-dir", committedProof)
	command.Env = append(withoutKeys(os.Environ(), "GOWORK"), "GOWORK=off")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("the plugins say something other than the committed capture holds: %v\n%s", err, output)
	}
}

func readCommitted[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(committedProof, name))
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return value
}

func valuesOfKind(keys []link.ConnectionKey, kind string) []string {
	var values []string
	for _, key := range keys {
		if key.Kind == kind {
			values = append(values, key.Value)
		}
	}
	return values
}

// committedCluster is the body of the one cluster of the capture, as far as the proof reads it.
type committedCluster struct {
	Endpoint string   `json:"Endpoint"`
	Digests  []string `json:"_CertificateAuthoritySPKI"`
	Account  string   `json:"_Account"`
}

func readCommittedCluster(t *testing.T) committedCluster {
	t.Helper()
	listing := readCommitted[struct {
		Records []struct {
			Body committedCluster `json:"body"`
		} `json:"records"`
	}](t, "cloud-cluster.json")
	if len(listing.Records) != 1 {
		t.Fatalf("the capture lists %d clusters, and not one", len(listing.Records))
	}
	return listing.Records[0].Body
}

// Each side of the capture was made from a plugin and a commit of it, with nothing changed in its tree.
func TestTheCommittedProofWasMadeFromCommittedTrees(t *testing.T) {
	manifest := readCommitted[struct {
		Cloud, Cluster capturedSource
	}](t, "manifest.json")
	commit := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for name, source := range map[string]capturedSource{"cloud": manifest.Cloud, "cluster": manifest.Cluster} {
		if source.Plugin == "" || !commit.MatchString(source.Commit) || source.TreeChanged || source.SDK == "" {
			t.Errorf("%s: the manifest names %+v, and a capture is made from a plugin and a commit of it, with nothing changed in its tree", name, source)
		}
	}
	if manifest.Cloud.ClusterType != clusterTypeID {
		t.Errorf("the manifest names the cluster type %q, and not %q", manifest.Cloud.ClusterType, clusterTypeID)
	}
}

// The two sides state the same origin and the same public key: the kubeconfig's origin is the cluster's endpoint as the origin kind writes it, and its public keys are the cluster's.
func TestTheCommittedProofSidesStateTheSameOriginAndPublicKey(t *testing.T) {
	body := readCommittedCluster(t)
	golden := readCommitted[struct {
		Contexts map[string][]link.ConnectionKey `json:"contexts"`
	}](t, "cluster-connection-keys.json")
	if len(golden.Contexts) != 1 {
		t.Fatalf("the kubeconfig's golden holds %d contexts, and not one", len(golden.Contexts))
	}
	origin, _ := link.Core().Lookup(link.KindHTTPOrigin)
	written, accepted := origin.Normalize(body.Endpoint)
	for name, keys := range golden.Contexts {
		if !accepted || !slices.Equal(valuesOfKind(keys, link.KindHTTPOrigin), []string{written}) {
			t.Errorf("%s: the kubeconfig's origin %v is not the cluster's endpoint written as its kind writes it (%q)", name, valuesOfKind(keys, link.KindHTTPOrigin), written)
		}
		if len(body.Digests) == 0 || !slices.Equal(valuesOfKind(keys, link.KindX509SPKI), body.Digests) {
			t.Errorf("%s: the kubeconfig's public keys %v are not the cluster's %v", name, valuesOfKind(keys, link.KindX509SPKI), body.Digests)
		}
	}
}

// The account of the connection that STS verified is the account of the cluster's own ARN, and the catalog declares that the cluster refers to its account as a member.
func TestTheCommittedProofVerifiedAccountIsTheClustersOwn(t *testing.T) {
	body := readCommittedCluster(t)
	catalog := readCommitted[capturedCatalog](t, "cloud-catalog.json")
	if !slices.Equal(valuesOfKind(catalog.ConnectionKeys, link.KindAWSAccount), []string{body.Account}) {
		t.Errorf("the connection's account %v is not the account of the cluster's own ARN %q", valuesOfKind(catalog.ConnectionKeys, link.KindAWSAccount), body.Account)
	}
	refersToAccount := func(field link.KeyField) bool {
		return field.Kind == link.KindAWSAccount && field.Path == "_Account" && field.Relationship == "member_of"
	}
	if !slices.ContainsFunc(catalog.Types, func(each capturedType) bool {
		return each.Type == clusterTypeID && slices.ContainsFunc(each.Keys, refersToAccount)
	}) {
		t.Error("the catalog does not declare that the cluster refers to its account as a member")
	}
}

// No connection holds a key before it is connected, and one whose identity the cloud refused holds none after: the account of a profile is text.
func TestTheCommittedProofConnectionsHoldNoAccountUnlessTheCloudVerifiedIt(t *testing.T) {
	for _, connection := range readCommitted[[]capturedConnection](t, "cloud-connections.json") {
		if len(valuesOfKind(connection.Keys, link.KindAWSAccount)) != 0 {
			t.Errorf("%s: the plugin lists an account with a connection that is not connected", connection.ID)
		}
	}
	refused := readCommitted[capturedRefusal](t, "cloud-sts-refused.json")
	if !refused.Asked || len(refused.ConnectionKeys) != 0 {
		t.Errorf("a connection whose identity was refused holds %+v, and it must have asked and hold no key", refused)
	}
}

// A plugin that connects without asking STS, or whose connection holds an account that STS did not answer, fails the capture.
func TestTheCaptureRequiresTheAccountOfTheConnectionToBeTheOneSTSAnswered(t *testing.T) {
	account := func(value string) []link.ConnectionKey {
		return []link.ConnectionKey{{Kind: link.KindAWSAccount, Value: value}}
	}
	answered := func(answer string) *replay {
		replayed := newReplay(nil)
		if answer != "" {
			replayed.answered["sts GetCallerIdentity"] = answer
		}
		return replayed
	}
	const answer = "<GetCallerIdentityResult><UserId>x</UserId><Account>111122223333</Account></GetCallerIdentityResult>"
	for name, tc := range map[string]struct {
		replayed *replay
		keys     []link.ConnectionKey
		wantErr  bool
	}{
		"the account STS answered":           {answered(answer), account("111122223333"), false},
		"STS was never asked":                {answered(""), account("111122223333"), true},
		"another account than STS answered":  {answered(answer), account("999999999999"), true},
		"no account key though STS answered": {answered(answer), nil, true},
		"two account keys":                   {answered(answer), append(account("111122223333"), account("999999999999")...), true},
		"an answer that names no account":    {answered("<GetCallerIdentityResult/>"), account("111122223333"), true},
	} {
		if err := verifiedAccount(tc.replayed, tc.keys); (err != nil) != tc.wantErr {
			t.Errorf("%s: error %v, want an error: %v", name, err, tc.wantErr)
		}
	}
}
