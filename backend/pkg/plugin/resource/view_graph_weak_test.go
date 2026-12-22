package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// weakLinkRig is the arm over a connection whose pod refers to a value that a gadget holds. The gadgets are not recorded and the rule over the value is weak: the link is made by the
// live key index alone, so it opens and closes with no commit of the history.
type weakLinkRig struct {
	*graphArmRig

	host    hostWindowRealm
	index   *links.Index
	gadgets graphextract.KeySource
}

// addUnrecordedGadgets adds to the catalog a type that has no identity that outlives the connection, so the host records none of it.
func addUnrecordedGadgets(t *testing.T, ingest *GraphIngest) {
	t.Helper()
	ingest.ctrl.pluginsMu.RLock()
	provider, ok := ingest.ctrl.plugins["p1"].provider.(*ingestProvider)
	ingest.ctrl.pluginsMu.RUnlock()
	require.True(t, ok)
	original := provider.CatalogFunc
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := original(ctx, request)
		if err != nil {
			return catalog, err
		}
		gadgets := catalog.Types[0]
		gadgets.Type, gadgets.DisplayName, gadgets.Environment = "gadgets", "gadgets", nil
		catalog.Types = append(catalog.Types, gadgets)
		return catalog, nil
	})
}

func newWeakLinkRig(t *testing.T) *weakLinkRig {
	t.Helper()
	host := newHostWindowRealm()
	gadgets := func(ingest *GraphIngest) { addUnrecordedGadgets(t, ingest) }
	rig := &weakLinkRig{graphArmRig: newGraphArmRigSetup(t, &host, gadgets), host: host, index: links.New(links.DefaultLimits())}
	t.Cleanup(rig.index.Close)
	rig.ingest.SetLinks(rig.index)
	rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: "busy"}, &keyContribution{
		plugin: "p1", kinds: []keyKind{{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Weak}},
		references: []keyReference{{kind: link.KindAWSVPCID, relationship: "uses"}}, holders: nil,
	})
	require.NoError(t, rig.history.SetKeyLinkRules(t.Context(), rig.ingest.ruleSet.rules()))

	// The gadgets are followed for their keys alone, by a source that the test drives.
	held := rig.ingest.connection("p1", "busy")
	require.NotNil(t, held)
	source := newIngestSource(held, ingestType{
		typ: "gadgets", keysOnly: true, keys: ingestKeys{owner: "p1", fields: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups"}}},
	}, "", "r1", nil)
	source.listing.Store(false)
	source.watching.Lock()
	source.observed.following, source.observed.units = true, []string{""}
	source.watching.Unlock()
	held.mu.Lock()
	held.sources["gadgets"] = source
	held.mu.Unlock()
	source.followFeed()
	t.Cleanup(func() {
		held.mu.Lock()
		delete(held.sources, "gadgets")
		held.mu.Unlock()
		source.cancel()
	})
	rig.gadgets = source.keySource()

	pods := graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "pods", Session: 1, Polled: false}
	rig.index.Follow(pods)
	for _, listed := range []graphextract.KeySource{pods, rig.gadgets} {
		rig.index.Begin(listed, "")
	}
	rig.index.Part(pods, "", []graphextract.KeyMember{{Scope: "", Name: "pod-busy", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: "uses"}}}})
	rig.index.End(pods, "", true, time.Unix(1, 0))
	rig.index.End(rig.gadgets, "", true, time.Unix(1, 0))
	return rig
}

// open and close move the link in the live index, and nowhere else.
func (r *weakLinkRig) openLink() {
	r.index.Update(r.gadgets, "", []graphextract.KeyMember{{Scope: "", Name: "gadget-held", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}}}}, nil)
}

func (r *weakLinkRig) closeLink() {
	r.index.Update(r.gadgets, "", nil, []graphextract.KeyGone{{Scope: "", Name: "gadget-held"}})
}

// settleLinks is settle for a change of the index that follows another: the hub holds the marks of an entry for a second after the last it published.
func (r *weakLinkRig) settleLinks() {
	synctest.Wait()
	r.clock.advance(time.Second)
	synctest.Wait()
	r.settle()
}

func TestAnAllNeighbourhoodBindingIsToldOfAWeakLinkThatOnlyTheLiveIndexOpensAndCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		reader := rig.hostReader(rig.host)
		request := map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": "all"}
		opened := rig.open(reader, graphBindingText("neighbourhood", request))
		require.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held")

		rig.openLink()
		rig.settle()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held", "the link that the index opened is told with no read asked for")

		rig.closeLink()
		rig.settleLinks()
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held", "and so is its closing")

		// The signal ends with the binding.
		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		told := len(reader.window.told(opened.ViewID))
		rig.openLink()
		rig.settle()
		assert.Len(t, reader.window.told(opened.ViewID), told)
		assert.Empty(t, rig.upstreamsOf(reader))
	})
}

// The Graph page draws the neighbourhood it read and follows it by the changes around its resource. Those hold no link of the index, so the binding is told again when the links of the
// neighbourhood are others, and the page reads the graph.
func TestAnAllChangesBindingIsToldAgainWhenTheLinksOfTheIndexAroundItsResourceAreOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		reader := rig.hostReader(rig.host)
		request := map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": "all", "from": "1"}
		opened := rig.open(reader, graphBindingText("changes", request))
		rig.settle()
		before := len(reader.window.told(opened.ViewID))

		rig.openLink()
		rig.settle()
		after := len(reader.window.told(opened.ViewID))
		require.Greater(t, after, before, "the link that the index opened is told")

		rig.index.Update(rig.gadgets, "", []graphextract.KeyMember{{Scope: "", Name: "gadget-other", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: ""}}}}, nil)
		rig.settleLinks()
		assert.Len(t, reader.window.told(opened.ViewID), after, "a change of the index that moves no link of the resource is told to nobody")

		rig.closeLink()
		rig.settleLinks()
		assert.Greater(t, len(reader.window.told(opened.ViewID)), after, "and so is its closing")

		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		assert.Empty(t, rig.upstreamsOf(reader))
	})
}
