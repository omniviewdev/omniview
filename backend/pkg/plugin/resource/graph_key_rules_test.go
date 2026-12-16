package resource

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The rules that join keys are derived from what the catalogs of the plugins declare, and from nothing else.

// keysCatalog is the catalog of a plugin whose types declare keys: widgets refer to security groups and hold nothing, gadgets hold what the widgets refer to.
func keysCatalog(provider string, types map[string][]link.KeyField, connection ...link.ConnectionKey) resourcev2.Catalog {
	catalog := resourcev2.Catalog{Provider: provider, Revision: "r1", ConnectionKeys: connection}
	for _, name := range slices.Sorted(maps.Keys(types)) {
		catalog.Types = append(catalog.Types, resourcev2.ResourceType{Type: name, Keys: types[name]})
	}
	return catalog
}

func contributionOf(t *testing.T, plugin string, catalog resourcev2.Catalog) keyContribution {
	t.Helper()
	_, contribution, err := ingestKeysOf(plugin, catalog, nil)
	require.NoError(t, err)
	return contribution
}

func holds(kind string) link.KeyField {
	return link.KeyField{Kind: kind, Path: "id", Split: "", Relationship: ""}
}

func refers(relationship, kind string) link.KeyField {
	return link.KeyField{Kind: kind, Path: "refs", Split: "", Relationship: relationship}
}

func ruleNamed(t *testing.T, rules []graphhistory.KeyLinkRule, name string) graphhistory.KeyLinkRule {
	t.Helper()
	for _, rule := range rules {
		if rule.Name == name {
			return rule
		}
	}
	require.Failf(t, "no such rule", "%q is not among %v", name, ruleNames(rules))
	return graphhistory.KeyLinkRule{}
}

func ruleNames(rules []graphhistory.KeyLinkRule) []string {
	names := make([]string, 0, len(rules))
	for _, rule := range rules {
		names = append(names, rule.Name)
	}
	return names
}

func TestAdmissionRulesJoinWhatOnePluginRefersToWithWhatAnotherHolds(t *testing.T) {
	widgets := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{
		"widgets": {refers("uses", link.KindAWSVPCID), refers("uses", link.KindAWSARN), refers("exposes", link.KindDNSName)},
	}))
	gadgets := contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"groups": {holds(link.KindAWSVPCID)}, "certificates": {holds(link.KindAWSARN)}}))

	rules, cut := keyRulesOf([]keyContribution{widgets, gadgets})

	assert.Zero(t, cut)
	require.NoError(t, graphhistory.ValidateKeyLinkRules(rules), "what the host derives is a set that the history can hold")
	assert.Equal(t, graphhistory.KeyLinkRule{
		Name: "uses aws.vpc.id", Join: graphhistory.JoinReference, Kind: link.KindAWSVPCID, With: "", Agree: nil, Relationship: "uses",
		Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
	}, ruleNamed(t, rules, "uses aws.vpc.id"))
	weak := ruleNamed(t, rules, "exposes dns.name")
	assert.Equal(t, graphhistory.KeyWeak, weak.Strength, "a link of a weak kind is weak, and the host's reads leave it out unless a person asks")
	assert.Len(t, rules, 3, "a type that holds a kind alone makes no rule of holders: nothing else holds it")
}

func TestAdmissionRulesJoinTwoHoldersOfOneExclusiveKindAndCompareThemOnWhatTheyAlsoHold(t *testing.T) {
	nodes := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{"nodes": {holds(link.KindAWSEC2Instance)}}))
	instances := contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"instances": {holds(link.KindAWSEC2Instance), holds(link.KindAWSAccount), holds(link.KindAWSARN)}}))

	rules, _ := keyRulesOf([]keyContribution{nodes, instances})

	same := ruleNamed(t, rules, "same aws.ec2.instance")
	assert.Equal(t, graphhistory.JoinHolders, same.Join)
	assert.Equal(t, link.RelationshipSameResource, same.Relationship)
	assert.Equal(t, graphhistory.SenseSymmetric, same.Sense, "two holders are one thing seen twice, and it reads both ways")
	assert.Equal(t, []string{link.KindAWSAccount, link.KindAWSARN}, same.Agree, "two holders that disagree on another exclusive kind that they hold are marked")
	require.NoError(t, graphhistory.ValidateKeyLinkRules(rules))
	assert.NotContains(t, ruleNames(rules), "same aws.account", "a kind that one type holds is joined by no rule of holders")
}

func TestAdmissionRulesJoinTheConnectionsThatReachOneThing(t *testing.T) {
	first := contributionOf(t, "p1", keysCatalog("p1", nil, link.ConnectionKey{Kind: link.KindK8sCluster, Value: "0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"}))

	rules, _ := keyRulesOf([]keyContribution{first})

	assert.Contains(t, ruleNames(rules), "same k8s.cluster", "connections are many, and two of them may reach one cluster: a kind that a connection holds is joined")
}

func TestAdmissionRulesMakeAPairOnlyWhereOneHolderHoldsBothKinds(t *testing.T) {
	both := contributionOf(t, "p1", keysCatalog("p1", nil, link.ConnectionKey{Kind: link.KindX509SPKI, Value: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		link.ConnectionKey{Kind: link.KindHTTPOrigin, Value: "https://cluster.example"}))
	apart := []keyContribution{
		contributionOf(t, "p1", keysCatalog("p1", nil, link.ConnectionKey{Kind: link.KindX509SPKI, Value: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"})),
		contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"gizmos": {holds(link.KindHTTPOrigin)}})),
	}
	pair := link.PairRules()[0]
	name := "same " + pair.Kind + " with " + pair.With

	rules, _ := keyRulesOf([]keyContribution{both})
	assert.Equal(t, graphhistory.KeyLinkRule{
		Name: name, Join: graphhistory.JoinPair, Kind: pair.Kind, With: pair.With, Agree: nil, Relationship: link.RelationshipSameResource,
		Sense: graphhistory.SenseSymmetric, Strength: graphhistory.KeyStrength(pair.Strength),
	}, ruleNamed(t, rules, name))
	require.NoError(t, graphhistory.ValidateKeyLinkRules(rules))

	rules, _ = keyRulesOf(apart)
	assert.NotContains(t, ruleNames(rules), name, "no plugin can ask for a pair over a kind that none of its own types or connections holds with the other")
}

func TestAdmissionRulesReadAsTheVocabularyReadsAndAPluginsOwnRelationForward(t *testing.T) {
	catalog := keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("owns", link.KindAWSARN), refers("p1.guards", link.KindAWSARN), refers("same_resource", link.KindAWSELBDNS)}})

	rules, _ := keyRulesOf([]keyContribution{contributionOf(t, "p1", catalog)})

	assert.Equal(t, graphhistory.SenseInverse, ruleNamed(t, rules, "owns aws.arn").Sense, "the owned resource refers to its owner, and the link reads from the owner")
	assert.Equal(t, graphhistory.SenseForward, ruleNamed(t, rules, "p1.guards aws.arn").Sense)
	assert.Equal(t, graphhistory.SenseSymmetric, ruleNamed(t, rules, "same_resource aws.elb.dns").Sense)
}

func TestAdmissionRulesOfOnePluginCannotFillTheRulesInForceAndLeaveTheOthersNone(t *testing.T) {
	var greedy []link.KeyField
	for _, kind := range []string{link.KindAWSARN, link.KindAWSVPCID, link.KindAWSEC2Instance, link.KindDNSName} {
		for i := range 20 {
			greedy = append(greedy, refers(fmt.Sprintf("p1.rel%02d", i), kind))
		}
	}
	greedyCatalog := keysCatalog("p1", map[string][]link.KeyField{"a": greedy[:16], "b": greedy[16:32], "c": greedy[32:48], "d": greedy[48:64], "e": greedy[64:]})
	modest := contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"widgets": {refers("uses", link.KindAWSVPCID)}}))

	rules, cut := keyRulesOf([]keyContribution{contributionOf(t, "p1", greedyCatalog), modest})

	assert.Zero(t, cut)
	assert.Len(t, rules, maxKeyReferenceRulesPerPlugin+1, "a plugin adds at most the bound, and the rest is left out")
	assert.Contains(t, ruleNames(rules), "uses aws.vpc.id", "the rules of another plugin stay")
	require.NoError(t, graphhistory.ValidateKeyLinkRules(rules))
}

func TestCatalogKeyRulesMergeOnlyReadableContributions(t *testing.T) {
	visible := ingestConnectionKey{pluginID: "p1", connection: "visible"}
	hidden := ingestConnectionKey{pluginID: "p1", connection: "hidden"}
	allowed := []access.Key{{Plugin: visible.pluginID, Connection: visible.connection}}
	spec := link.KindSpec{Name: "p1.serial", Form: link.FormExact, Cardinality: link.Exclusive, Strength: link.Strong}
	contribution := func(kind link.KindSpec) keyContribution {
		catalog := keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", kind.Name)}})
		catalog.KeyKinds = []link.KindSpec{kind}
		return contributionOf(t, "p1", catalog)
	}
	catalog := &graphKeyCatalog{contributions: map[ingestConnectionKey]keyContribution{visible: contribution(spec)}}
	want := catalog.kinds(allowed)
	require.Len(t, want, 1)
	require.Equal(t, "strong", want[0].Strength)
	spec.Strength = link.Weak
	other := contribution(spec)
	catalog.set(hidden, &other)
	assert.Equal(t, want, catalog.kinds(allowed))
	assert.Equal(t, graphhistory.KeyWeak, ruleNamed(t, catalog.rules(), "uses p1.serial").Strength, "rules remain global")
	all := []access.Key{allowed[0], {Plugin: hidden.pluginID, Connection: hidden.connection}}
	require.Equal(t, "weak", catalog.kinds(all)[0].Strength)
	spec.Cardinality = link.Shared
	other = contribution(spec)
	catalog.set(hidden, &other)
	assert.Equal(t, want, catalog.kinds(allowed))
	assert.Empty(t, catalog.kinds(all))
	assert.Empty(t, catalog.rules(), "a global cardinality conflict still prevents joining")
}

func TestAdmissionRulesLeaveOutAKindThatTwoCatalogsDeclareWithAnotherCardinality(t *testing.T) {
	spec := func(cardinality link.Cardinality) []link.KindSpec {
		return []link.KindSpec{{Name: "p1.serial", Form: link.FormExact, Prefix: "", Cardinality: cardinality, Strength: link.Strong}}
	}
	one := keysCatalog("p1", map[string][]link.KeyField{"widgets": {holds("p1.serial")}, "gizmos": {holds("p1.serial")}})
	one.KeyKinds = spec(link.Exclusive)
	two := keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", "p1.serial")}})
	two.KeyKinds = spec(link.Shared)

	rules, _ := keyRulesOf([]keyContribution{contributionOf(t, "p1", one), contributionOf(t, "p1", two)})

	assert.Empty(t, rules, "a kind that is both exclusive and shared in a set is one that the history refuses: no rule uses it")
}

func TestAdmissionRulesAreTheSameForTheSameCatalogsInAnyOrder(t *testing.T) {
	widgets := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", link.KindAWSVPCID)}}))
	gadgets := contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"groups": {holds(link.KindAWSVPCID)}, "ports": {holds(link.KindAWSVPCID)}}))

	forward, _ := keyRulesOf([]keyContribution{widgets, gadgets})
	backward, _ := keyRulesOf([]keyContribution{gadgets, widgets})

	assert.True(t, graphhistory.EqualKeyLinkRules(forward, backward), "a set that is the one in force is sent to no one")
	assert.Contains(t, ruleNames(forward), "same aws.vpc.id")
}

func TestAdmissionRulesOfAKindThatAPluginAddsJoinThatPluginsResourcesOnly(t *testing.T) {
	spec := link.KindSpec{Name: "p1.serial", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}
	catalog := keysCatalog("p1", map[string][]link.KeyField{"widgets": {holds("p1.serial")}, "gizmos": {refers("uses", "p1.serial")}})
	catalog.KeyKinds = []link.KindSpec{spec}

	rules, _ := keyRulesOf([]keyContribution{contributionOf(t, "p1", catalog)})

	assert.Contains(t, ruleNames(rules), "uses p1.serial")
	assert.Equal(t, 1, keyRuleRank(ruleNamed(t, rules, "uses p1.serial")), "a rule over a kind that a plugin adds is left out before a rule over a core kind when room runs out")
	assert.Equal(t, 0, keyRuleRank(graphhistory.KeyLinkRule{Name: "uses aws.arn", Join: graphhistory.JoinReference, Kind: link.KindAWSARN, With: "", Agree: nil, Relationship: "uses",
		Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong}))
}
