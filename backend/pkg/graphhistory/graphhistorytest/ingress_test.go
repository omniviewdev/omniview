package graphhistorytest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func keysOf(t *testing.T, fixture *IngressFixture, id string) []graphhistory.Key {
	t.Helper()
	resource, found := fixture.Resource(id)
	require.True(t, found, id)
	keys, _ := fixture.Keys(resource)
	return keys
}

func TestTheFixtureHoldsTheKeysThatTheFieldsOfItsTypesReadFromItsBodies(t *testing.T) {
	t.Parallel()
	fixture := NewIngressFixture()
	// Annotations that hold comma lists give one key for each value, with the space around a value cut away.
	assert.Equal(t, []graphhistory.Key{
		{Kind: KeyARN, Value: certRSA, Relationship: relUses}, {Kind: KeyARN, Value: certECDSA, Relationship: relUses},
		{Kind: KeyELBDNS, Value: dnsShared, Relationship: relUses},
		{Kind: KeyVPCID, Value: sgWeb, Relationship: relUses}, {Kind: KeyVPCID, Value: sgShared, Relationship: relUses},
	}, keysOf(t, fixture, "kubernetes/ingresses/web"))
	// An Ingress of the same group names the same load balancer in its status, and one security group of the group. A name that holds a group
	// where an identifier is allowed is no key.
	api, unresolved := func() ([]graphhistory.Key, []string) {
		resource, _ := fixture.Resource("kubernetes/ingresses/api")
		return fixture.Keys(resource)
	}()
	assert.Equal(t, []graphhistory.Key{{Kind: KeyELBDNS, Value: dnsShared, Relationship: relUses}, {Kind: KeyVPCID, Value: sgShared, Relationship: relUses}}, api)
	assert.Equal(t, []string{"my-named-group"}, unresolved)
	// An Ingress with no annotations has its status alone.
	assert.Equal(t, []graphhistory.Key{{Kind: KeyELBDNS, Value: dnsBare, Relationship: relUses}}, keysOf(t, fixture, "kubernetes/ingresses/bare"))
	// A Service of a network load balancer has the other form of the name, and a Classic ELB has a name that is held by nothing.
	assert.Equal(t, []graphhistory.Key{
		{Kind: KeyARN, Value: certRSA, Relationship: relUses}, {Kind: KeyELBDNS, Value: dnsEdge, Relationship: relUses}, {Kind: KeyVPCID, Value: sgEdge, Relationship: relUses},
	}, keysOf(t, fixture, "kubernetes/services/edge"))
	assert.Equal(t, []graphhistory.Key{{Kind: KeyELBDNS, Value: dnsClassic, Relationship: relUses}}, keysOf(t, fixture, "kubernetes/services/legacy"))
	// A load balancer holds its ARN and its name and refers to its security groups; the ECDSA certificate holds its ARN like any other.
	assert.Equal(t, []graphhistory.Key{
		{Kind: KeyVPCID, Value: sgBare, Relationship: relUses}, {Kind: KeyARN, Value: albBare, Relationship: ""}, {Kind: KeyELBDNS, Value: dnsBare, Relationship: ""},
	}, keysOf(t, fixture, "aws/loadbalancers/"+albBare))
	assert.Equal(t, []graphhistory.Key{{Kind: KeyARN, Value: certECDSA, Relationship: ""}}, keysOf(t, fixture, "aws/certificates/"+certECDSA))
	// Every key of the fixture is one the seam holds, and the rules cover each kind that a resource refers to, once.
	for _, resource := range fixture.Resources() {
		for _, key := range keysOf(t, fixture, resource.ID()) {
			require.NoError(t, key.Validate(), resource.ID())
		}
	}
	require.NoError(t, graphhistory.ValidateKeyLinkRules(fixture.Rules()))
	assert.Len(t, fixture.Rules(), 3)
}

func TestTheFixtureLinksWhatTheKeysJoinAndNothingElse(t *testing.T) {
	t.Parallel()
	fixture := NewIngressFixture()
	linksOf := func(from string) []string {
		var to []string
		for _, link := range fixture.Links() {
			if link.From == from {
				to = append(to, link.To+"|"+link.Kind)
			}
		}
		return to
	}
	shared := "aws/loadbalancers/" + albShared
	assert.Contains(t, linksOf("kubernetes/ingresses/web"), shared+"|"+KeyELBDNS, "the Ingresses of a group share one load balancer")
	assert.Contains(t, linksOf("kubernetes/ingresses/api"), shared+"|"+KeyELBDNS)
	assert.Equal(t, []string{"aws/loadbalancers/" + albBare + "|" + KeyELBDNS}, linksOf("kubernetes/ingresses/bare"))
	assert.Empty(t, linksOf("kubernetes/services/legacy"), "a reference that nothing holds links nothing")
	assert.Contains(t, linksOf("kubernetes/ingresses/web"), "aws/certificates/"+certECDSA+"|"+KeyARN)
	assert.Equal(t, map[string][]string{
		"kubernetes/ingresses/api": {"my-named-group"}, "kubernetes/services/legacy": {dnsClassic},
	}, fixture.Dangling())
	for _, link := range fixture.Links() {
		assert.NotEqual(t, link.From, link.To, "a resource never links to itself")
	}
}

func TestTheFixtureIsRecordedAsTheListingsOfTwoPlugins(t *testing.T) {
	t.Parallel()
	ref := NewReference()
	t.Cleanup(func() { _ = ref.Close(context.Background()); ref.wait() })
	ctx := context.Background()
	fixture := NewIngressFixture()
	recorded, err := fixture.Record(ctx, ref)
	require.NoError(t, err)
	assert.NotEqual(t, recorded.Environments[pluginKubernetes], recorded.Environments[pluginAWS], "each plugin has an environment of its own")

	catalog, err := ref.Catalog(ctx, graphhistory.CatalogQuery{Allow: recorded.Populations})
	require.NoError(t, err)
	counts := make(map[string]int)
	for _, entry := range catalog.Types {
		counts[entry.Name] = entry.Count
	}
	assert.Equal(t, map[string]int{"ingresses": 3, "services": 2, "securitygroups": 4, "certificates": 2, "loadbalancers": 3, "listeners": 2}, counts)

	// The body that the keys are read from is part of what is recorded, and a later change is one more version of one resource.
	shared := recorded.Ref(fixture.SharedSecurityGroup())
	history := func() graphhistory.HistoryResult {
		result, historyErr := ref.History(ctx, graphhistory.HistoryQuery{Node: shared, From: "", To: "", Limit: 0, Cursor: "", Allow: recorded.Populations})
		require.NoError(t, historyErr)
		return result
	}
	require.Len(t, history().Versions, 1)
	assert.JSONEq(t, `{"GroupId":"`+sgShared+`"}`, string(history().Versions[0].Attributes))
	ref.Pass()
	require.NoError(t, fixture.ChangeSecurityGroup(ctx, ref, recorded))
	versions := history().Versions
	require.Len(t, versions, 2)
	assert.Equal(t, "shared tier, and the api", versions[0].Labels["description"])
	assert.Equal(t, "shared tier", versions[1].Labels["description"])

	// A ref that the fixture gave is told back as the resource it names.
	assert.Equal(t, fixture.SharedSecurityGroup(), recorded.ID(shared))
}
