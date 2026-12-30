package resource

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The proof that the connection of a cluster is the cluster of a cloud account. One plugin lists connections to clusters, and keeps the keys of each from its kubeconfig: the origin of the API server and the
// public key of the certificate authority. Another plugin lists the clusters of a cloud account, and a cluster holds the same two keys, written from its own answer, and refers to its account. The host joins the
// keys that the plugins state with the rules it derives from them, and a connection and a cluster are one resource only where both keys match.
//
// Both sides are captured, never written here: testdata/connection-proof holds what the plugin that lists the clusters said when the replay script ran it over the recorded answers of the estate fixture (its
// connections, the key declarations of its catalog, the cluster it listed) and what the plugin that reads kubeconfigs wrote as the keys of the estate's kubeconfig (the file of its own golden test).
// scripts/links/estate-eks-small -proof makes them. The names of the plugins and of the cluster type are read from the data.

const proofDirectory = "testdata/connection-proof"

// authorityDigestFromOpenSSL is the SHA-256 of the SubjectPublicKeyInfo of the estate's certificate authority, computed with openssl (x509 -pubkey, pkey -pubin -outform DER, dgst -sha256) when the tests of the
// plugin that lists the clusters were written, and by no code in this repository or in either plugin: the digest that both captures must hold.
const authorityDigestFromOpenSSL = "720b6ec1599f28db3900db81019618273738224f69ee6885a088746d466a9773"

// proofData is what the capture holds, in the shapes the host reads it.
type proofData struct {
	cloud, cluster, clusterType string
	// cloudConnections are the connections of the cloud plugin as it listed them before anything connected.
	cloudConnections []types.Connection
	// catalog holds the key declarations of the cloud plugin's catalog; connectionKeys are the keys that its connection holds once connected.
	catalog        resourcev2.Catalog
	connectionKeys []link.ConnectionKey
	// listed is the body of the cluster the plugin listed, and clusterID its identifier. clusterScope is the scope it was listed in, as the entries of the address of a resource.
	listed       map[string]any
	clusterID    string
	clusterScope []resourcev2.ScopeEntry
	// refusedAsked and refusedKeys say what a connection holds when the cloud refused to say who it is: the plugin asked, and the connection holds no key.
	refusedAsked bool
	refusedKeys  []link.ConnectionKey
	// context and kubeconfigKeys are the one context of the estate's kubeconfig and the keys that the plugin of the kubeconfig wrote for it.
	context        string
	kubeconfigKeys []link.ConnectionKey
}

func readProof[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(proofDirectory, name))
	require.NoError(t, err, "the capture is made by scripts/links/estate-eks-small -proof")
	var value T
	require.NoError(t, json.Unmarshal(raw, &value), name)
	return value
}

type capturedConnection struct {
	ID     string                 `json:"id"`
	Name   string                 `json:"name"`
	Labels map[string]interface{} `json:"labels"`
	Keys   []link.ConnectionKey   `json:"keys"`
}

type capturedPlugin struct {
	Plugin      string `json:"plugin"`
	ClusterType string `json:"clusterType"`
}

func loadProof(t *testing.T) proofData {
	t.Helper()
	manifest := readProof[struct {
		Cloud   capturedPlugin `json:"cloud"`
		Cluster capturedPlugin `json:"cluster"`
	}](t, "manifest.json")
	require.NotEmpty(t, manifest.Cloud.Plugin)
	require.NotEmpty(t, manifest.Cluster.Plugin)
	data := proofData{cloud: manifest.Cloud.Plugin, cluster: manifest.Cluster.Plugin, clusterType: manifest.Cloud.ClusterType}

	for _, connection := range readProof[[]capturedConnection](t, "cloud-connections.json") {
		data.cloudConnections = append(data.cloudConnections, types.Connection{ID: connection.ID, Name: connection.Name, Labels: connection.Labels, Keys: connection.Keys})
	}

	declared := readProof[struct {
		KeyKinds       []link.KindSpec      `json:"keyKinds"`
		ConnectionKeys []link.ConnectionKey `json:"connectionKeys"`
		Types          []struct {
			Type string          `json:"type"`
			Keys []link.KeyField `json:"keys"`
		} `json:"types"`
	}](t, "cloud-catalog.json")
	data.catalog = resourcev2.Catalog{Provider: data.cloud, Revision: "", KeyKinds: declared.KeyKinds}
	for _, each := range declared.Types {
		data.catalog.Types = append(data.catalog.Types, resourcev2.ResourceType{Type: each.Type, Keys: each.Keys})
	}
	data.connectionKeys = declared.ConnectionKeys

	listing := readProof[struct {
		Type    string `json:"type"`
		Records []struct {
			ID    string            `json:"id"`
			Scope map[string]string `json:"scope"`
			Body  map[string]any    `json:"body"`
		} `json:"records"`
	}](t, "cloud-cluster.json")
	require.Equal(t, data.clusterType, listing.Type)
	require.Len(t, listing.Records, 1, "the estate has one cluster")
	data.listed, data.clusterID = listing.Records[0].Body, listing.Records[0].ID
	require.NotEmpty(t, listing.Records[0].Scope, "the cluster is listed in a region")
	for _, dimension := range slices.Sorted(maps.Keys(listing.Records[0].Scope)) {
		data.clusterScope = append(data.clusterScope, resourcev2.ScopeEntry{Dimension: dimension, Value: listing.Records[0].Scope[dimension]})
	}

	refused := readProof[struct {
		Asked          bool                 `json:"asked"`
		ConnectionKeys []link.ConnectionKey `json:"connectionKeys"`
	}](t, "cloud-sts-refused.json")
	data.refusedAsked, data.refusedKeys = refused.Asked, refused.ConnectionKeys

	golden := readProof[struct {
		Contexts map[string][]link.ConnectionKey `json:"contexts"`
	}](t, "cluster-connection-keys.json")
	require.Len(t, golden.Contexts, 1, "the estate's kubeconfig has one context")
	for name, keys := range golden.Contexts {
		data.context, data.kubeconfigKeys = name, keys
	}
	return data
}

func valuesOf(keys []link.ConnectionKey, kind string) []string {
	var values []string
	for _, key := range keys {
		if key.Kind == kind {
			values = append(values, key.Value)
		}
	}
	return values
}

func identitiesOf(keys []graphhistory.Key, kind string) []string {
	var values []string
	for _, key := range keys {
		if key.Kind == kind && key.Relationship == "" {
			values = append(values, key.Value)
		}
	}
	return values
}

// estateKubeconfig reads the server and the certificate authority of the kubeconfig that the estate fixture holds for its connection: the fixture that both captures were made over.
func estateKubeconfig(t *testing.T) (string, []byte) {
	t.Helper()
	estate, err := graphhistorytest.LoadEstate()
	require.NoError(t, err)
	var record struct {
		Kubeconfig struct {
			Clusters []struct {
				Cluster struct {
					Server    string `json:"server"`
					Authority string `json:"certificate-authority-data"`
				} `json:"cluster"`
			} `json:"clusters"`
		} `json:"kubeconfig"`
	}
	require.NoError(t, json.Unmarshal(estate.Connection.Body, &record))
	require.Len(t, record.Kubeconfig.Clusters, 1)
	cluster := record.Kubeconfig.Clusters[0].Cluster
	decoded, err := base64.StdEncoding.DecodeString(cluster.Authority)
	require.NoError(t, err)
	return cluster.Server, decoded
}

// publicKeyDigests is the digest of the public key of each certificate of a bundle, by the standard library and by no code of the SDK.
func publicKeyDigests(t *testing.T, bundle []byte) []string {
	t.Helper()
	var digests []string
	for rest := bundle; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		require.NoError(t, err)
		sum := sha256.Sum256(certificate.RawSubjectPublicKeyInfo)
		digests = append(digests, hex.EncodeToString(sum[:]))
	}
	return digests
}

// certificateOf makes a certificate authority that no cluster has, with a key that is thrown away.
func certificateOf(t *testing.T, name string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// clusterKeys reads the keys of the cluster the plugin listed as the host does: with the declarations of the plugin's catalog and the reader that the ingest makes of them.
func (d proofData) clusterKeys(t *testing.T) []graphhistory.Key {
	t.Helper()
	declared, _, err := ingestKeysOf(d.cloud, d.catalog, nil)
	require.NoError(t, err)
	held, ok := declared[d.clusterType]
	require.True(t, ok, "the catalog declares keys of the cluster type")
	reader, err := held.reader(nil)
	require.NoError(t, err)
	encoded, err := json.Marshal(d.listed)
	require.NoError(t, err)
	var marks graphextract.KeyMarks
	keys := reader.Read(encoded, nil, &marks)
	require.Zero(t, marks.Total(), "no value of the cluster is left out")
	return keys
}

// connectionOfType finds the connection of the capture whose profile is of a kind.
func (d proofData) connectionOfType(t *testing.T, kind string) types.Connection {
	t.Helper()
	for _, connection := range d.cloudConnections {
		if connection.Labels["type"] == kind {
			return connection
		}
	}
	require.Failf(t, "no connection", "the capture lists no connection of type %q", kind)
	return types.Connection{}
}

// Both plugins hash the authority the one way, and it is the way an outsider gets: the SubjectPublicKeyInfo of the certificate, SHA-256, lower-case hex. A disagreement would link nothing and say nothing,
// so the values that the two plugins captured are compared with each other, with the digest of the fixture's own certificate made by the standard library, with link.SPKIDigests, and with the digest that
// openssl gave.
func TestBothPluginsHoldTheEstateAuthorityAsTheSameDigestAndTheSameOrigin(t *testing.T) {
	data := loadProof(t)
	server, authority := estateKubeconfig(t)

	fromStandardLibrary := publicKeyDigests(t, authority)
	require.Equal(t, []string{authorityDigestFromOpenSSL}, fromStandardLibrary, "the digest that openssl made of the fixture's authority is the one the standard library makes")
	assert.Equal(t, fromStandardLibrary, link.SPKIDigests(authority), "link.SPKIDigests, which both plugins call, writes it")

	cluster := data.clusterKeys(t)
	assert.Equal(t, fromStandardLibrary, valuesOf(data.kubeconfigKeys, link.KindX509SPKI), "the plugin of the kubeconfig holds it")
	assert.Equal(t, fromStandardLibrary, identitiesOf(cluster, link.KindX509SPKI), "and so does the cluster of the cloud, which it wrote from the base64 of the same certificate")

	origin, known := link.Core().Lookup(link.KindHTTPOrigin)
	require.True(t, known)
	written, accepted := origin.Normalize(server)
	require.True(t, accepted)
	assert.NotEqual(t, server, written, "the server of the estate is spelled by its cloud in upper case: the kind writes it down, and both sides write it alike")
	assert.Equal(t, []string{written}, valuesOf(data.kubeconfigKeys, link.KindHTTPOrigin))
	assert.Equal(t, []string{written}, identitiesOf(cluster, link.KindHTTPOrigin))

	// The cluster that the cloud plugin listed is the cluster the kubeconfig names: its answer holds the endpoint and the authority of the kubeconfig, byte for byte.
	assert.Equal(t, server, data.listed["Endpoint"])
	listedAuthority, _ := data.listed["CertificateAuthority"].(map[string]any)
	require.NotNil(t, listedAuthority)
	listedData, isText := listedAuthority["Data"].(string)
	require.True(t, isText)
	decoded, err := base64.StdEncoding.DecodeString(listedData)
	require.NoError(t, err)
	assert.Equal(t, authority, decoded)

	// The cluster's account is the one of its own ARN, written as a reference: the cluster refers to the account and holds none.
	account := valuesOf(data.connectionKeys, link.KindAWSAccount)
	require.Len(t, account, 1, "the connection that is connected holds the account that the cloud verified")
	assert.Contains(t, cluster, graphhistory.Key{Kind: link.KindAWSAccount, Value: account[0], Relationship: "member_of"})
	assert.Empty(t, identitiesOf(cluster, link.KindAWSAccount))
}

// proofWorld is the host environment with the connections of the estate and the history with its cluster, over the rules that the host derives. The connections are listed by their plugins as they were captured,
// and no key of a connection or of the cluster is written here.
type proofWorld struct {
	t        *testing.T
	rig      *hostRig
	data     proofData
	cloudEnv graphhistory.Environment
	allow    []graphhistory.Population
}

func newProofWorld(t *testing.T, data proofData, others ...types.Connection) *proofWorld {
	t.Helper()
	rig := startKeysRig(t, data.cloud, data.cluster)
	clusterConnections := append([]types.Connection{{ID: data.context, Name: data.context, Keys: data.kubeconfigKeys}}, others...)
	var recorded []string
	for _, connection := range data.cloudConnections {
		recorded = append(recorded, data.cloud+"/"+connection.ID)
	}
	for _, connection := range clusterConnections {
		recorded = append(recorded, data.cluster+"/"+connection.ID)
	}
	rig.settings.set(true, recorded...)
	rig.connections(data.cluster, clusterConnections...)
	rig.connections(data.cloud, data.cloudConnections...)
	rig.ctrl.emitConnectionSync(data.cluster)
	rig.waitEvents(t, len(clusterConnections))
	rig.ctrl.emitConnectionSync(data.cloud)
	rig.waitEvents(t, len(data.cloudConnections))
	rig.settle()

	environment, err := rig.sink.Reference.EnsureEnvironment(context.Background(), graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: data.cloud + "-estate", Strong: true, Exclusive: false}}, DisplayName: data.cloud + "-estate",
	})
	require.NoError(t, err)
	population := graphhistory.Population{Environment: environment, Type: data.clusterType, Scope: data.scopeKey()}
	require.NoError(t, rig.sink.Reference.BeginSnapshot(population))
	require.NoError(t, rig.sink.SnapshotPart(population, []graphhistory.Upsert{{Scope: data.scopeKey(), Name: data.clusterID, Keys: data.clusterKeys(t)}}))
	require.NoError(t, rig.sink.Reference.EndSnapshot(population, true))
	return &proofWorld{
		t: t, rig: rig, data: data, cloudEnv: environment,
		allow: []graphhistory.Population{{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: ""}, population},
	}
}

// scopeKey is the scope key of the cluster's captured scope, as the ingest writes it for the history and as the hub reads it from the address of a resource.
func (d proofData) scopeKey() string {
	entries := make([]graphhistory.ScopeEntry, len(d.clusterScope))
	for i, entry := range d.clusterScope {
		entries[i] = graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return graphhistory.ScopeKey(entries)
}

// withAccount is the keys of a connection with the value of its account replaced.
func withAccount(keys []link.ConnectionKey, account string) []link.ConnectionKey {
	replaced := slices.Clone(keys)
	for i := range replaced {
		if replaced[i].Kind == link.KindAWSAccount {
			replaced[i].Value = account
		}
	}
	return replaced
}

// connectCloud connects a connection of the cloud plugin: its catalog, as it was captured, is planned, and the connection holds the keys that the catalog says it does.
func (w *proofWorld) connectCloud(connection string, connectionKeys []link.ConnectionKey) {
	w.t.Helper()
	catalog := w.data.catalog
	catalog.ConnectionKeys = slices.Clone(connectionKeys)
	keys, withheld, err := connectionKeysOf(w.data.cloud, catalog, nil, nil)
	require.NoError(w.t, err)
	require.Zero(w.t, withheld)
	_, contribution, err := ingestKeysOf(w.data.cloud, catalog, nil)
	require.NoError(w.t, err)
	w.rig.connect(w.t, w.data.cloud, connection, keys...)
	w.rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: w.data.cloud, connection: connection}, &contribution)
	w.rig.ingest.ruleSet.send(context.Background())
	if len(keys) > 0 {
		// A connection that holds no key changes nothing that the host records of it, and its writer says nothing.
		w.rig.waitEvents(w.t, 1)
	}
	w.rig.settle()
}

// disconnectCloud ends the session of a connection of the cloud plugin: what its catalog declared goes with it.
func (w *proofWorld) disconnectCloud(connection string) {
	w.t.Helper()
	w.rig.ingest.connectionStopped(w.data.cloud, connection)
	w.rig.ingest.ruleSet.drop(ingestConnectionKey{pluginID: w.data.cloud, connection: connection})
	w.rig.ingest.ruleSet.send(context.Background())
	w.rig.waitEvents(w.t, 1)
	w.rig.settle()
}

func (w *proofWorld) connectionRef(plugin, connection string) graphhistory.Ref {
	return graphhistory.Ref{Environment: w.rig.environment(w.t), Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope(plugin, connection), Name: plugin + "/" + connection}
}

func (w *proofWorld) clusterRef() graphhistory.Ref {
	return graphhistory.Ref{Environment: w.cloudEnv, Type: w.data.clusterType, Scope: w.data.scopeKey(), Name: w.data.clusterID}
}

// hood reads the neighbourhood of a resource over the links that keys make, as of now.
func (w *proofWorld) hood(root graphhistory.Ref, depth int) graphhistory.NeighbourhoodResult {
	w.t.Helper()
	result, err := w.rig.sink.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{Root: root, Up: depth, Down: depth, Links: true, Weak: true, Allow: w.allow})
	require.NoError(w.t, err)
	return result
}

// between lists the links of an answer that join two resources, whichever end each is.
func between(result graphhistory.NeighbourhoodResult, a, b graphhistory.Ref) []graphhistory.Link {
	var joined []graphhistory.Link
	for _, held := range result.Links {
		if (held.Source == a && held.Target == b) || (held.Source == b && held.Target == a) {
			joined = append(joined, held)
		}
	}
	return joined
}

func reached(result graphhistory.NeighbourhoodResult, ref graphhistory.Ref) bool {
	return slices.ContainsFunc(result.Nodes, func(node graphhistory.Node) bool { return node.Ref == ref })
}

// hubRead asks the host's hub for the neighbourhood of the cluster as the host asks it, following every link, over the connection of the cloud plugin that lists the cluster: the answer the host gives itself, in
// which the connection nodes are the host's own records. The policy's source of the cloud connection is open (accesstest.Observing says so), as a hub read needs it to be: the hub reads a cluster of an open
// connection. The cluster's connection is closed in every hub read, for the hub is asked nothing of it. A state in which every connection is closed is read through the history alone.
func (w *proofWorld) hubRead(connection string, depth int) graphquery.Neighbourhood {
	w.t.Helper()
	windows, _, _ := hostWindow(w.t)
	observing := accesstest.Observing(w.data.cloud, connection, w.cloudEnv, w.data.clusterType)
	observing.Observed[0].Scopes = []string{w.data.scopeKey()}
	policy := access.New(
		accesstest.NewSources(observing),
		access.WithHost(w.rig.ingest), access.WithAgents(allowEveryConnection{}), access.WithHostWindows(windows),
	)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	admission := NewGraphHistoryAdmission(
		func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }, windows.WindowRealm, invocation.NewBoundary(allowAll), w.rig.settings, w.rig.ingest, logging.NewNop(),
	)
	index := links.New(links.DefaultLimits())
	w.t.Cleanup(index.Close)
	w.rig.ingest.SetLinks(index)
	hub := NewGraphHub(w.rig.sink, admission, policy, nil)
	address := resourcev2.ResourceAddress{Provider: w.data.cloud, Authority: "authority-of-" + connection, Type: w.data.clusterType, Scope: w.data.clusterScope, ID: w.data.clusterID}
	target := graphquery.Target{PluginID: w.data.cloud, Route: resourcev2.AccessRoute{Connection: connection}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: nil}}
	scope := invocation.NewScope(invocation.KindHost)
	ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(context.Background()), graphquery.OperationNeighbourhood, invocation.Target{Provider: w.data.cloud, Connection: connection})
	require.NoError(w.t, err)
	hood, err := hub.Neighbourhood(ctx, scope.Principal(), graphquery.NeighbourhoodRequest{Target: target, Up: depth, Down: depth, Links: graphquery.LinksAll}, graphquery.WithPerson(), graphquery.WithStubs())
	require.NoError(w.t, err)
	return hood
}

// hubLinks lists, for the edges that keys made in an answer of the hub, the names of the two resources they join (in the order of the answer's nodes) and the rule that made them.
func hubLinks(hood graphquery.Neighbourhood) []string {
	var joined []string
	for _, edge := range hood.Edges {
		if edge.Origin != graphquery.OriginKeys || edge.Via == nil {
			continue
		}
		joined = append(joined, hubLink(hood.Nodes[edge.Source].Resource.Reference.Address.ID, hood.Nodes[edge.Target].Resource.Reference.Address.ID, edge.Type, edge.Via.Rule))
	}
	slices.Sort(joined)
	return joined
}

// hubLink names a link by its two ends, in the order of their names, the relationship and the rule.
func hubLink(a, b, relationship, rule string) string {
	ends := []string{a, b}
	slices.Sort(ends)
	return ends[0] + " | " + ends[1] + " | " + relationship + " | " + rule
}

// The host's hub gives the same answer the history does, with the cloud connection open to the reader and the cluster's connection closed: a read of the cluster by the host shows the closed connection to it,
// and shows the connection of the account once that is connected and has said who it is, with the rule that made each link. (The state with every connection closed is the history test above.)
func TestTheHostsHubShowsTheClosedClusterConnectionAndTheAccountConnectionOnceItIsConnected(t *testing.T) {
	data := loadProof(t)
	credentials := data.connectionOfType(t, "credentials")
	world := newProofWorld(t, data)
	connection, verified := data.cluster+"/"+data.context, data.cloud+"/"+credentials.ID

	beforeConnecting := world.hubRead(credentials.ID, 1)
	assert.Equal(t, []string{hubLink(data.clusterID, connection, link.RelationshipSameResource, pairRuleName)}, hubLinks(beforeConnecting),
		"the cluster is joined to its closed connection, and to no account while the cloud connection holds none")

	world.connectCloud(credentials.ID, data.connectionKeys)
	connected := world.hubRead(credentials.ID, 1)
	want := []string{
		hubLink(data.clusterID, connection, link.RelationshipSameResource, pairRuleName),
		hubLink(data.clusterID, verified, "member_of", "member_of "+link.KindAWSAccount),
	}
	slices.Sort(want)
	assert.Equal(t, want, hubLinks(connected), "and, once the account is connected and verified, to the connection that holds it")
}

// What the hub joins with the resources that no history holds: the connections that the host lists now, with their keys, addressed as the history's are.
func TestTheHostGivesItsHubTheConnectionsItListsWithTheirKeys(t *testing.T) {
	data := loadProof(t)
	world := newProofWorld(t, data)
	source := graphLinkSource{ingest: world.rig.ingest}
	node := func() (hostgraph.Node, bool) {
		nodes := source.HostNodes()
		at := slices.IndexFunc(nodes, func(node hostgraph.Node) bool { return node.Name == data.cluster+"/"+data.context })
		if at < 0 {
			return hostgraph.Node{}, false
		}
		return nodes[at], true
	}

	held, listed := node()
	require.True(t, listed)
	ref := world.connectionRef(data.cluster, data.context)
	assert.Equal(t, []string{ref.Type, ref.Scope}, []string{held.Type, held.Scope})
	assert.Equal(t, valuesOf(data.kubeconfigKeys, link.KindHTTPOrigin), identitiesOf(held.Keys, link.KindHTTPOrigin))
	provider, authority, bound := source.Binding(t.Context(), access.HostPlugin, access.HostConnection, held.Type)
	assert.True(t, bound)
	assert.Equal(t, []string{access.HostPlugin, access.HostAuthority}, []string{provider, authority})

	// A connection that the person no longer records is listed no more.
	world.rig.settings.set(true)
	world.rig.ingest.SettingsChanged()
	require.Eventually(t, func() bool { _, still := node(); return !still }, 10*time.Second, time.Millisecond)
}

func ruleIn(rules []graphhistory.KeyLinkRule, name string) bool {
	return slices.ContainsFunc(rules, func(rule graphhistory.KeyLinkRule) bool { return rule.Name == name })
}

// A connection to a cluster is the cluster of the cloud: same resource, strong, made by the pair of the origin and the authority. It holds while every connection is closed: the keys of the connection come
// from its kubeconfig, those of the cluster from the answer that the history holds, and the pair rule is in force because the keys that the connection lists keep it so.
func TestAClusterConnectionIsTheClusterOfTheCloudWhileEveryConnectionIsClosed(t *testing.T) {
	data := loadProof(t)
	world := newProofWorld(t, data)
	connection, cluster := world.connectionRef(data.cluster, data.context), world.clusterRef()

	require.Empty(t, world.rig.ingest.held(), "nothing is connected: no plan, no catalog")
	assert.Equal(t, []string{pairRuleName}, ruleNames(world.rig.ingest.ruleSet.rules()), "the one rule in force is the pair, kept by the keys of the connection's configuration")

	joined := between(world.hood(connection, 1), connection, cluster)
	require.Len(t, joined, 1, "the connection and its cluster are joined once")
	held := joined[0]
	assert.Equal(t, link.RelationshipSameResource, held.Relationship)
	assert.Equal(t, graphhistory.SenseSymmetric, held.Sense, "each reads as the other")
	require.NotNil(t, held.Via)
	assert.Equal(t, pairRuleName, held.Via.Rule)
	assert.Equal(t, graphhistory.KeyStrong, held.Via.Strength)
	require.NotNil(t, held.Via.With, "a pair rests on two keys")
	assert.ElementsMatch(t, []string{link.KindX509SPKI, link.KindHTTPOrigin}, []string{held.Via.Kind, held.Via.With.Kind})
	assert.Len(t, between(world.hood(cluster, 1), cluster, connection), 1, "a read of either end shows the other")

	// No connection of the cloud holds an account while it is closed, so no connection groups the cluster: the profile that says an account says it as text.
	for _, each := range data.cloudConnections {
		node := world.connectionRef(data.cloud, each.ID)
		assert.False(t, reached(world.hood(connection, 2), node), "%s: the cluster is under an account only through a connection that holds the account", each.ID)
	}
}

// The cluster refers to the account of its own ARN and the connection of the cloud holds an account only from the identity that the cloud verified when it connected. Then the cluster is a member of that
// connection, and the connection of the cluster reaches it at depth two. A profile that says its account as text, and a connection that is verified to be another account, are no one's account.
func TestTheClusterConnectionReachesTheAccountConnectionOnlyThroughTheVerifiedAccount(t *testing.T) {
	data := loadProof(t)
	account := valuesOf(data.connectionKeys, link.KindAWSAccount)
	require.Len(t, account, 1)
	credentials, signedIn := data.connectionOfType(t, "credentials"), data.connectionOfType(t, "sso")
	require.Equal(t, account[0], signedIn.Labels["account_id"], "the profile of the capture says the account of the estate, as text")
	require.Empty(t, valuesOf(signedIn.Keys, link.KindAWSAccount), "and the plugin lists no account of it: the text of a profile is not evidence")
	require.Empty(t, valuesOf(credentials.Keys, link.KindAWSAccount))

	world := newProofWorld(t, data)
	connection, cluster := world.connectionRef(data.cluster, data.context), world.clusterRef()
	verified, said := world.connectionRef(data.cloud, credentials.ID), world.connectionRef(data.cloud, signedIn.ID)

	world.connectCloud(credentials.ID, data.connectionKeys)
	rules := world.rig.ingest.ruleSet.rules()
	for _, name := range []string{"member_of " + link.KindAWSAccount, "same " + link.KindAWSAccount, pairRuleName} {
		assert.True(t, ruleIn(rules, name), "the rule %q is in force while the cloud connection is connected", name)
	}
	member := between(world.hood(cluster, 1), cluster, verified)
	require.Len(t, member, 1, "the cluster is a member of the connection that holds its account")
	assert.Equal(t, "member_of", member[0].Relationship)
	require.NotNil(t, member[0].Via)
	assert.Equal(t, link.KindAWSAccount, member[0].Via.Kind)
	assert.Equal(t, account[0], member[0].Via.Value)
	assert.False(t, reached(world.hood(connection, 1), verified), "the account is two links away from the connection of the cluster")
	assert.True(t, reached(world.hood(connection, 2), verified), "and a read at depth two reaches it")
	assert.False(t, reached(world.hood(connection, 2), said), "the profile that says the account as text is not reached")
	assert.Len(t, between(world.hood(connection, 2), connection, cluster), 1, "the link of the cluster's connection stays")

	// The session ends: what the catalog declared goes, the account with it, and the cluster's connection is still the cluster.
	world.disconnectCloud(credentials.ID)
	assert.Empty(t, between(world.hood(cluster, 1), cluster, verified), "a closed connection holds no account")
	assert.False(t, reached(world.hood(connection, 2), verified))
	assert.Len(t, between(world.hood(connection, 1), connection, cluster), 1)
	assert.Equal(t, []string{pairRuleName}, ruleNames(world.rig.ingest.ruleSet.rules()))

	// A connection whose verified identity is another account is not the account of this cluster, whatever its profile says.
	world.connectCloud(signedIn.ID, withAccount(data.connectionKeys, "999999999999"))
	assert.Empty(t, between(world.hood(cluster, 1), cluster, said), "the cluster is a member of its own account, and not of the connection's")
	assert.False(t, reached(world.hood(connection, 2), said))
}

// When the cloud refuses to say who a connection is, the connection holds no account, whatever its profile says: the capture is of a plugin that asked STS and was refused, and the connection that it
// connects holds no key, so that neither the history nor the hub joins the cluster to it.
func TestAConnectionWhoseIdentityTheCloudRefusedIsNotTheAccountOfTheCluster(t *testing.T) {
	data := loadProof(t)
	require.True(t, data.refusedAsked, "the plugin asked who the connection is, and was refused")
	require.Empty(t, data.refusedKeys, "and it holds no key for the connection")
	signedIn := data.connectionOfType(t, "sso")
	require.NotEmpty(t, signedIn.Labels["account_id"], "though its profile says an account as text")

	world := newProofWorld(t, data)
	cluster, node := world.clusterRef(), world.connectionRef(data.cloud, signedIn.ID)
	world.connectCloud(signedIn.ID, data.refusedKeys)

	assert.Empty(t, between(world.hood(cluster, 1), cluster, node), "no link to the cluster")
	assert.False(t, reached(world.hood(world.connectionRef(data.cluster, data.context), 2), node), "and the cluster's connection does not reach it")
	assert.True(t, ruleIn(world.rig.ingest.ruleSet.rules(), "member_of "+link.KindAWSAccount), "the cluster's declaration is in force, and nothing holds the account it refers to")
	assert.Equal(t, []string{hubLink(data.clusterID, data.cluster+"/"+data.context, link.RelationshipSameResource, pairRuleName)}, hubLinks(world.hubRead(signedIn.ID, 1)),
		"the hub shows the cluster joined to its connection and to no account")
}

// A different cluster does not link. One authority signs many clusters and one address may front several, so each key alone joins nothing; a digest of the certificate, and not of its public key, is a value
// that no cluster holds; and a second context on the same cluster is the same cluster, to the connection and to the cluster alike.
func TestAConnectionToAnotherClusterIsNotTheCluster(t *testing.T) {
	data := loadProof(t)
	authority, origin := valuesOf(data.kubeconfigKeys, link.KindX509SPKI)[0], valuesOf(data.kubeconfigKeys, link.KindHTTPOrigin)[0]
	other := link.SPKIDigests(certificateOf(t, "another-authority"))
	require.Len(t, other, 1)
	require.NotEqual(t, authority, other[0])
	// The wrong digest that a plugin could write for the right authority: the SHA-256 of the whole certificate of the estate, and not of its public key.
	_, estateAuthority := estateKubeconfig(t)
	certificate, _ := pem.Decode(estateAuthority)
	require.NotNil(t, certificate)
	wholeCertificate := sha256.Sum256(certificate.Bytes)
	require.NotEqual(t, authority, hex.EncodeToString(wholeCertificate[:]))
	const elsewhere = "https://other-cluster.example.test"

	keys := func(spki, server string) []link.ConnectionKey {
		return []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: server}, {Kind: link.KindX509SPKI, Value: spki}}
	}
	strangers := []types.Connection{
		{ID: "the same authority at another address", Keys: keys(authority, elsewhere)},
		{ID: "the same address with another authority", Keys: keys(other[0], origin)},
		{ID: "another address and another authority", Keys: keys(other[0], elsewhere)},
		{ID: "the digest of a certificate, not its key", Keys: keys(hex.EncodeToString(wholeCertificate[:]), origin)},
		{ID: "an address with no authority", Keys: []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: origin}}},
		{ID: "an authority with no address", Keys: []link.ConnectionKey{{Kind: link.KindX509SPKI, Value: authority}}},
	}
	twins := []types.Connection{
		{ID: "the same cluster by a second context", Keys: keys(authority, origin)},
		{ID: "the same cluster, spelled as its cloud spells it", Keys: keys(authority, strings.ToUpper(origin))},
	}
	world := newProofWorld(t, data, slices.Concat(strangers, twins)...)
	connection, cluster := world.connectionRef(data.cluster, data.context), world.clusterRef()
	require.Len(t, between(world.hood(connection, 1), connection, cluster), 1, "the connection of the estate is the cluster: the control of the cases")

	for _, each := range strangers {
		stranger := world.connectionRef(data.cluster, each.ID)
		assert.Empty(t, between(world.hood(stranger, 2), stranger, cluster), "%s: no link to the cluster", each.ID)
		assert.Empty(t, between(world.hood(stranger, 2), stranger, connection), "%s: no link to the connection of the estate", each.ID)
		assert.False(t, reached(world.hood(stranger, 2), cluster), each.ID)
		assert.False(t, reached(world.hood(stranger, 2), connection), each.ID)
	}
	for _, each := range twins {
		twin := world.connectionRef(data.cluster, each.ID)
		assert.Len(t, between(world.hood(twin, 1), twin, cluster), 1, "%s: the cluster", each.ID)
		joined := between(world.hood(twin, 1), twin, connection)
		require.Len(t, joined, 1, "%s: and the other connection to it, which is one target with it", each.ID)
		assert.Equal(t, link.RelationshipSameResource, joined[0].Relationship)
	}
}
