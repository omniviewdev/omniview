package resource

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A count of linked resources is exact only when the host can say which types of each open connection declare keys: a connection it has made no plan of is said to be one.
func TestTheLinkSourceSaysWhichTypesOfAConnectionDeclareKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLinksRig(t)
		source := graphLinkSource{ingest: rig.ingest}
		rig.settings.enabled.Store(false)
		rig.settings.inactive.Store(true)
		rig.ingest.connectionReady("p1", "conn-1")
		synctest.Wait()
		assert.Equal(t, []graphquery.KeyBearing{{Plugin: "p1", Connection: "conn-1", Planned: false, Types: nil}}, source.Bearing())

		rig.settings.inactive.Store(false)
		rig.ingest.SettingsChanged()
		synctest.Wait()

		bearing := source.Bearing()
		require.Len(t, bearing, 1)
		assert.True(t, bearing[0].Planned)
		assert.ElementsMatch(t, []string{"gadgets", "pods"}, bearing[0].Types)
	})
}

// What the plan has no room for is followed neither for its record nor for its keys. Only a type that declares keys can be linked by one that the host does not know: of any other it is known that
// it has none, and the answer about one of its resources is whole.
func TestATypeThatDeclaresNoKeyBearsNoneWhereThePlanLeftItOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLinksRig(t)
		rig.ingest.connectionReady("p1", "conn-1")
		synctest.Wait()
		pools, claims := ingestTestType("pools"), ingestTestType("claims")
		claims.Keys = []link.KeyField{{Kind: link.KindAWSVPCID, Path: "id", Split: "", Relationship: ""}}
		catalog := resourcev2.Catalog{Revision: "r1", Provider: "p1", Types: []resourcev2.ResourceType{pools, claims}}
		declared := map[string][]resourcev2.RelationshipDescriptor{"claims": {ingestDeclared(resourcev2.RelUses, "pools", resourcev2.EdgeOutgoing, ingestFieldPath("pool"))}}
		plan := planIngest(catalog, declared, 1)
		keys, contribution, err := ingestKeysOf("p1", catalog, nil)
		require.NoError(t, err)
		plan.bearKeys(catalog, keys, contribution, 1)
		require.True(t, slices.ContainsFunc(plan.skipped, func(skip ingestSkip) bool { return skip.typ == "pools" }))
		held := rig.ingest.connection("p1", "conn-1")
		held.mu.Lock()
		plan.revision = held.plan.revision
		held.plan = plan
		held.mu.Unlock()

		assert.Equal(t, []graphquery.KeyBearing{{Plugin: "p1", Connection: "conn-1", Planned: true, Types: []string{"claims"}, LeftOut: []string{"pools"}}}, graphLinkSource{ingest: rig.ingest}.Bearing())
	})
}

// A connection that is said to be planned has its rules in force: the hub takes what no rule joins to be joined to nothing only once every connection is planned.
func TestAPlanIsPublishedWithItsRulesInForce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLinksRig(t)
		rig.ingest.connectionReady("p1", "conn-1")
		synctest.Wait()
		held := rig.ingest.connection("p1", "conn-1")
		plan, environments, _ := held.decided()
		rules := rig.ingest.ruleSet.rules()
		require.NotEmpty(t, rules)
		rig.ingest.ruleSet.drop(held.key)
		require.Empty(t, rig.ingest.ruleSet.rules())

		held.sync(plan, environments)

		assert.Equal(t, rules, rig.ingest.ruleSet.rules(), "what publishes a plan publishes its rules")
		synctest.Wait()
	})
}

// The hub leaves the recorded pairs to the history, which joins them by the rules it has accepted: the link source says whether those are the ones in force.
func TestTheLinkSourceSaysWhetherTheHistoryHoldsTheRulesInForce(t *testing.T) {
	for name, refused := range map[string]bool{"while the history is taking them": false, "when the history refuses them": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, _ := newLinksRig(t)
				release := make(chan struct{})
				if refused {
					rig.sink.refuseRules = graphhistory.ErrInvalid
				} else {
					rig.sink.holdRules = release
				}
				source := graphLinkSource{ingest: rig.ingest}
				rig.ingest.connectionReady("p1", "conn-1")
				synctest.Wait()
				rules := source.Rules()
				require.NotEmpty(t, rules, "the rules are in force")

				assert.False(t, source.HistoryHolds(rules))

				close(release)
				synctest.Wait()
				assert.Equal(t, !refused, source.HistoryHolds(rules))
				assert.False(t, source.HistoryHolds(nil), "these are not the rules in force")
			})
		})
	}
}

// The hub joins the keys of resources that are live only by the rules the host derived from the catalogs it admitted: the set that is in force, and no other.
func TestTheLinkSourceReadsTheRulesTheHostDerivedFromTheCatalogsItAdmitted(t *testing.T) {
	catalog := newGraphKeyCatalog(newIngestSink(), logging.NewNop())
	first, second := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}, ingestConnectionKey{pluginID: "p2", connection: "conn-2"}
	widgets := contributionOf(t, "p1", keysCatalog("p1", map[string][]link.KeyField{"widgets": {refers("uses", link.KindAWSVPCID)}}))
	groups := contributionOf(t, "p2", keysCatalog("p2", map[string][]link.KeyField{"groups": {holds(link.KindAWSVPCID)}}))

	assert.Empty(t, catalog.rules(), "no catalog declared a key: no rule joins one")

	catalog.set(first, &widgets)
	assert.Equal(t, []string{"uses " + link.KindAWSVPCID}, ruleNames(catalog.rules()))

	catalog.set(second, &groups)
	assert.Equal(t, []string{"uses " + link.KindAWSVPCID}, ruleNames(catalog.rules()), "a type that holds a kind makes no rule of its own")

	catalog.drop(first)
	assert.Empty(t, catalog.rules(), "a connection that is gone takes back what it declared")
}

func TestTheLinkSourceSaysWhichKindsAHostStoresAsAHash(t *testing.T) {
	ingest := &GraphIngest{}
	source := graphLinkSource{ingest: ingest}

	assert.False(t, source.Sensitive(link.KindAWSARN), "no core kind is sensitive in this phase")
	assert.False(t, source.Sensitive("acme.token"), "a kind that a plugin adds is sensitive only when the host lists it")

	ingest.SetKeyPolicy(NewGraphKeyPolicy(nil, func(kind string) bool { return kind == "acme.token" }))
	assert.True(t, source.Sensitive("acme.token"))
	assert.False(t, source.Sensitive("acme.serial"))
	assert.False(t, source.Sensitive(link.KindAWSARN))
}

func TestTheLinkSourceKnowsNothingOfAConnectionTheHostDoesNotHave(t *testing.T) {
	source := graphLinkSource{ingest: &GraphIngest{}}

	_, _, bound := source.Binding(context.Background(), "p1", "conn-1", "widgets")
	assert.False(t, bound, "nothing can name the resources of a connection that is not open")
	held := source.Indexing("p1", "conn-1", true)
	assert.Empty(t, held.Types)
	assert.Empty(t, held.Left)
	keys, found := source.Keys(links.Resource{Plugin: "p1", Connection: "conn-1", Type: "widgets", Scope: "", Name: "w-1"}, nil)
	require.False(t, found)
	assert.Empty(t, keys)
	assert.Empty(t, source.Rules())
}
