package graphhistorytest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func keysOf(t *testing.T, fixture *IngressFixture, id string) []Key {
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
	assert.Equal(t, []Key{
		{Kind: KeyARN, Value: certRSA, Reference: true}, {Kind: KeyARN, Value: certECDSA, Reference: true},
		{Kind: KeyELBDNS, Value: dnsShared, Reference: true},
		{Kind: KeyVPCID, Value: sgWeb, Reference: true}, {Kind: KeyVPCID, Value: sgShared, Reference: true},
	}, keysOf(t, fixture, "kubernetes/ingresses/web"))
	// An Ingress of the same group names the same load balancer in its status, and one security group of the group. A name that holds a group
	// where an identifier is allowed is no key.
	api, unresolved := func() ([]Key, []string) {
		resource, _ := fixture.Resource("kubernetes/ingresses/api")
		return fixture.Keys(resource)
	}()
	assert.Equal(t, []Key{{Kind: KeyELBDNS, Value: dnsShared, Reference: true}, {Kind: KeyVPCID, Value: sgShared, Reference: true}}, api)
	assert.Equal(t, []string{"my-named-group"}, unresolved)
	// An Ingress with no annotations has its status alone.
	assert.Equal(t, []Key{{Kind: KeyELBDNS, Value: dnsBare, Reference: true}}, keysOf(t, fixture, "kubernetes/ingresses/bare"))
	// A Service of a network load balancer has the other form of the name, and a Classic ELB has a name that is held by nothing.
	assert.Equal(t, []Key{
		{Kind: KeyARN, Value: certRSA, Reference: true}, {Kind: KeyELBDNS, Value: dnsEdge, Reference: true}, {Kind: KeyVPCID, Value: sgEdge, Reference: true},
	}, keysOf(t, fixture, "kubernetes/services/edge"))
	assert.Equal(t, []Key{{Kind: KeyELBDNS, Value: dnsClassic, Reference: true}}, keysOf(t, fixture, "kubernetes/services/legacy"))
	// A load balancer holds its ARN and its name and refers to its security groups; the ECDSA certificate holds its ARN like any other.
	assert.Equal(t, []Key{
		{Kind: KeyVPCID, Value: sgBare, Reference: true}, {Kind: KeyARN, Value: albBare, Reference: false}, {Kind: KeyELBDNS, Value: dnsBare, Reference: false},
	}, keysOf(t, fixture, "aws/loadbalancers/"+albBare))
	assert.Equal(t, []Key{{Kind: KeyARN, Value: certECDSA, Reference: false}}, keysOf(t, fixture, "aws/certificates/"+certECDSA))
	assert.True(t, strings.HasPrefix((Key{Kind: KeyARN, Value: "", Reference: true}).Stored(), "@uses/"))
	assert.Equal(t, KeyARN, (Key{Kind: KeyARN, Value: "", Reference: false}).Stored())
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
	recorded, err := fixture.Record(ctx, ref, nil)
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
	require.NoError(t, fixture.ChangeSecurityGroup(ctx, ref, recorded, nil))
	versions := history().Versions
	require.Len(t, versions, 2)
	assert.Equal(t, "shared tier, and the api", versions[0].Labels["description"])
	assert.Equal(t, "shared tier", versions[1].Labels["description"])

	// A ref that the fixture gave is told back as the resource it names.
	assert.Equal(t, fixture.SharedSecurityGroup(), recorded.ID(shared))
}

// fixtureReads answers the reads of keys from the links that the fixture says its keys make, for a test of the sentences of keys: it is the
// history that a correct join would be. tamper changes the links it answers from.
func fixtureReads(fixture *IngressFixture, tamper func([]KeyLink) []KeyLink) KeyReads {
	return KeyReads{
		Attach: nil,
		Linked: func(_ context.Context, _ graphhistory.Backend, recorded Recorded, root graphhistory.Ref) ([]LinkedResource, error) {
			id := recorded.ID(root)
			var found []LinkedResource
			for _, link := range tamper(fixture.Links()) {
				if link.From == id {
					found = append(found, LinkedResource{Ref: recorded.Ref(link.To), Kind: link.Kind, Outgoing: true})
				}
				if link.To == id {
					found = append(found, LinkedResource{Ref: recorded.Ref(link.From), Kind: link.Kind, Outgoing: false})
				}
			}
			return found, nil
		},
		Holders: func(_ context.Context, _ graphhistory.Backend, recorded Recorded, key Key) ([]graphhistory.Ref, error) {
			var held []graphhistory.Ref
			for _, resource := range fixture.Resources() {
				keys, _ := fixture.Keys(resource)
				for _, candidate := range keys {
					if candidate == (Key{Kind: key.Kind, Value: key.Value, Reference: false}) {
						held = append(held, recorded.Ref(resource.ID()))
					}
				}
			}
			return held, nil
		},
		Changes: fixtureChanges(fixture, tamper),
	}
}

// fixtureChanges answers the changes of a resource and of what the fixture links it to. The reference does not walk the links that keys make,
// so it asks for one resource at a time what a history that does walk them answers in one read.
func fixtureChanges(
	fixture *IngressFixture, tamper func([]KeyLink) []KeyLink,
) func(context.Context, graphhistory.Backend, Recorded, graphhistory.Ref) (graphhistory.ChangesResult, error) {
	return func(ctx context.Context, backend graphhistory.Backend, recorded Recorded, root graphhistory.Ref) (graphhistory.ChangesResult, error) {
		id := recorded.ID(root)
		refs := []graphhistory.Ref{root}
		for _, link := range tamper(fixture.Links()) {
			if link.From == id {
				refs = append(refs, recorded.Ref(link.To))
			}
			if link.To == id {
				refs = append(refs, recorded.Ref(link.From))
			}
		}
		var merged graphhistory.ChangesResult
		for _, ref := range refs {
			changes, err := backend.Changes(ctx, graphhistory.ChangesQuery{
				Root: ref, Up: 0, Down: 0, Relationships: nil, From: "", To: "", Limit: graphhistory.MaxChangeEntries, Cursor: "", Allow: recorded.Populations,
			})
			if err != nil {
				return merged, err
			}
			merged.Nodes = append(merged.Nodes, changes.Nodes...)
		}
		return merged, nil
	}
}

// withoutLinksTo drops the links to a resource, as a history that does not join it to what refers to it answers.
func withoutLinksTo(to string) func([]KeyLink) []KeyLink {
	return func(links []KeyLink) []KeyLink {
		var kept []KeyLink
		for _, link := range links {
			if link.To != to {
				kept = append(kept, link)
			}
		}
		return kept
	}
}

func TestTheSentencesOfKeysPassForAHistoryThatLinksWhatTheFixtureSays(t *testing.T) {
	t.Parallel()
	for _, sentence := range KeySentences(fixtureReads(NewIngressFixture(), func(links []KeyLink) []KeyLink { return links })) {
		t.Run(sentence.Name, func(t *testing.T) {
			t.Parallel()
			assert.Empty(t, attempt(sentence, referenceHarness(mutNone)))
		})
	}
}

func TestTheSentencesOfKeysNoticeAHistoryThatLinksWrongly(t *testing.T) {
	t.Parallel()
	without := func(from string) func([]KeyLink) []KeyLink {
		return func(links []KeyLink) []KeyLink {
			var kept []KeyLink
			for _, link := range links {
				if link.From != from {
					kept = append(kept, link)
				}
			}
			return kept
		}
	}
	for _, test := range []struct {
		name     string
		tamper   func([]KeyLink) []KeyLink
		sentence string
	}{
		{"an Ingress of the group that is not linked to the load balancer", without("kubernetes/ingresses/api"), "keys: the Ingresses of one IngressGroup"},
		{"an Ingress with no annotations that is linked to nothing", without("kubernetes/ingresses/bare"), "keys: an Ingress with no annotations"},
		{"a Classic ELB that is linked to a load balancer", func(links []KeyLink) []KeyLink {
			return append(links, KeyLink{From: "kubernetes/services/legacy", To: "aws/loadbalancers/" + albShared, Kind: KeyELBDNS})
		}, "keys: both forms"},
		{"a certificate that nothing is linked to", withoutLinksTo("aws/certificates/" + certECDSA), "keys: an ECDSA certificate"},
		{"a security group that nothing is linked to", withoutLinksTo("aws/securitygroups/" + sgShared), "keys: a change to a security group"},
		{"a reference that links twice", func(links []KeyLink) []KeyLink { return append(links, links[0]) }, "keys: a reference to a value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var named Sentence
			for _, sentence := range KeySentences(fixtureReads(NewIngressFixture(), test.tamper)) {
				if strings.HasPrefix(sentence.Name, test.sentence) {
					named = sentence
				}
			}
			require.NotNil(t, named.Run, test.sentence)
			assert.NotEmpty(t, attempt(named, referenceHarness(mutNone)), "the sentence did not notice")
		})
	}
}
