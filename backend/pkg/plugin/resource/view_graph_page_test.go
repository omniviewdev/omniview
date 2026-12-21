package resource

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// asPage makes a binding page-shaped: the binding of the page of a plugin, as the runtime writes it.
func asPage(binding, plugin string) string {
	return strings.Replace(binding, `"source":"graph",`, `"source":"graph","plugin":"`+plugin+`",`, 1)
}

func pageFindFor(plugin, connection string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": plugin, "route": map[string]any{"connection": connection}}, "type": "pods"})
}

// A page binding that names the connection of another plugin is refused before the boundary, the hub or a watch is asked: no read is made, no view, slot or upstream is held, and the
// words are the same whether the other plugin exists or not.
func TestAPageBindingNamingAnotherPluginIsRefusedBeforeAnyReadOrWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		var messages []string
		for _, other := range []string{"p1", "ghost"} {
			// The page of "mine" names a connection of the plugin "other": "p1" exists, "ghost" does not.
			_, err := rig.openOnly(reader, asPage(pageFindFor(other, "busy"), "mine"))
			require.Error(t, err)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			messages = append(messages, err.Error())
		}
		assert.Equal(t, messages[0], messages[1], "the refusal does not say whether the plugin exists")
		assert.Zero(t, rig.reads(graphquery.OperationFind))
		assert.Zero(t, rig.reads(graphquery.OperationWatch))
		assert.Empty(t, rig.upstreamsOf(reader))
		assert.Zero(t, rig.slotsHeld(reader.owner))
	})
}

// A page has the reads of its own plugin's population and no others: an info that names no plugin, and every other verb, are refused.
func TestAPageBindingHasOnlyTheFourReadsOfItsOwnPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		_, err := rig.openOnly(reader, asPage(graphBindingText("info", map[string]any{}), "p1"))
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "an info of every history is no page's")
		_, err = rig.openOnly(reader, asPage(graphBindingText("changes", map[string]any{"connections": []map[string]string{{"pluginID": "p1", "connection": "busy"}}}), "p1"))
		assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
		assert.Empty(t, rig.upstreamsOf(reader))

		opened := rig.open(reader, asPage(graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}}), "p1"))
		assert.Equal(t, viewdata.PhaseReady, firstTold(reader, opened).State.Phase)
	})
}

// The window's own binding and the page's identical binding never share an upstream, and the page is told what a window that is not the host's own is told: no links, whatever the request
// says, and the trimmed detail, though the window is the person's own.
func TestAPageIsToldNoLinksAndTheTrimmedDetailAndSharesNoUpstreamWithItsWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		rig.linkPods()
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")
		binding := graphBindingText("neighbourhood", map[string]any{"target": target, "up": 1, "down": 1, "links": "all"})

		own := rig.open(reader, binding)
		page := rig.open(reader, asPage(binding, "p1"))
		require.Len(t, rig.upstreamsOf(reader), 2, "the window's binding and the page's are two upstreams")
		assert.Contains(t, viewAnswerOf(t, firstTold(reader, own)), "pod-quiet", "the window's own read follows the link")
		assert.NotContains(t, viewAnswerOf(t, firstTold(reader, page)), "pod-quiet", "the page's read crosses no link")
		assert.NotContains(t, viewAnswerOf(t, firstTold(reader, page)), `"stub"`)

		details := make(map[graphquery.Detail]int)
		for key, up := range rig.arm.upstreams {
			details[up.detail]++
			if up.detail == graphquery.DetailTrimmed {
				assert.NotContains(t, key.key.String(), "/full/")
			}
		}
		assert.Equal(t, map[graphquery.Detail]int{graphquery.DetailFull: 1, graphquery.DetailTrimmed: 1}, details)
		assert.NotEqual(t, firstTold(reader, own).State.Source.Key, firstTold(reader, page).State.Source.Key)
	})
}

// Two plugins' pages of one window keep upstreams of their own, and so do two windows' pages of one plugin.
func TestPagesOfTwoPluginsInOneWindowKeepSeparateUpstreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, other := rig.reader(11), rig.reader(12)
		rig.open(reader, asPage(pageFindFor("p1", "busy"), "p1"))
		rig.open(reader, asPage(pageFindFor("p2", "busy"), "p2"))
		rig.open(reader, pageFindFor("p1", "busy"))
		rig.open(other, asPage(pageFindFor("p1", "busy"), "p1"))
		assert.Len(t, rig.upstreamsOf(reader), 3, "p1's page, p2's page and the window's own binding")
		assert.Len(t, rig.upstreamsOf(other), 1)
		tokens := map[string]bool{}
		for _, up := range rig.upstreamsOf(reader) {
			tokens[up.token()] = true
		}
		// p2 has no population that the history records or the host holds live, so its page is read and is not followed: no watch is held that would tell nothing.
		assert.Len(t, tokens, 3, "p1's page and the window's own binding hold a watch of their own, and p2's holds none")
		assert.Contains(t, tokens, "")
	})
}

// A page's watch is the window's: a nudge reads again once for the page, and a window whose watch the hub refuses is read and told that it is not followed.
func TestAPageIsFollowedByTheWatchOfItsWindowAndToldWhenItIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(pageFindFor("p1", "busy"), "p1"))
		up := rig.upstreamOf(reader)
		assert.Equal(t, viewdata.FreshnessLive, firstTold(reader, opened).State.Freshness)
		admitted, err := rig.queries.boundary.Admit(reader.ctx, graphquery.OperationWatch, invocation.Target{})
		require.NoError(t, err)
		_, err = rig.hub.Next(admitted, reader.scope.Principal(), up.token(), "", 0, graphquery.DetailTrimmed)
		require.NoError(t, err, "the watch is taken under the window's own principal")

		reads := rig.reads(graphquery.OperationFind)
		up.nudge()
		synctest.Wait()
		assert.Equal(t, reads+1, rig.reads(graphquery.OperationFind), "a nudge wakes the page's binding once")

		browser := rig.reader(12)
		rig.refuseOperation(graphquery.OperationWatch, true)
		shut := rig.open(browser, asPage(pageFindFor("p1", "busy"), "p1"))
		told := firstTold(browser, shut)
		assert.Contains(t, viewAnswerOf(t, told), "pod-busy", "it is read")
		assert.Equal(t, viewdata.FreshnessStale, told.State.Freshness, "and says that nothing keeps it current")
		assert.Empty(t, rig.upstreamOf(browser).token())
	})
}

// The retirement of the window takes back what a page held: its slot, its upstream and the watch of the hub.
func TestRetiringAWindowReleasesTheSlotUpstreamAndWatchOfItsPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, stays := rig.reader(11), rig.reader(12)
		rig.open(reader, asPage(pageFindFor("p1", "busy"), "p1"))
		rig.open(stays, asPage(pageFindFor("p1", "busy"), "p1"))
		token := rig.upstreamOf(reader).token()
		require.NotEmpty(t, token)
		require.Equal(t, 1, rig.slotsHeld(reader.owner))

		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		assert.Equal(t, -1, rig.slotsHeld(reader.owner))
		assert.Empty(t, rig.upstreamsOf(reader))
		admitted, err := rig.queries.boundary.Admit(reader.ctx, graphquery.OperationWatch, invocation.Target{})
		require.NoError(t, err)
		_, err = rig.hub.Next(admitted, reader.scope.Principal(), token, "", 0, graphquery.DetailTrimmed)
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "the watch was let go of")
		assert.Len(t, rig.upstreamsOf(stays), 1, "another window's page is untouched")
	})
}

// Page bindings that differ only in the field that the page narrows away (the links) are one read: they share one upstream, one read and one watch, and each view holds its own slot.
func TestPageBindingsDifferingOnlyInLinksShareOneUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		target := rig.podTarget("busy")
		var views []string
		for _, links := range []any{nil, "strong", "all", "off"} {
			request := map[string]any{"target": target, "up": 1, "down": 1}
			if links != nil {
				request["links"] = links
			}
			views = append(views, rig.open(reader, asPage(graphBindingText("neighbourhood", request), "p1")).ViewID)
		}
		require.Len(t, views, 4)
		require.Len(t, rig.upstreamsOf(reader), 1, "the links are narrowed away before the key is made")
		assert.Equal(t, 2, rig.reads(graphquery.OperationNeighbourhood), "one read of the answer, and one more once the watch names the types of its nodes: not one for each view")
		assert.NotEmpty(t, rig.upstreamOf(reader).token(), "and the one upstream holds the one watch")
		assert.Equal(t, len(views), rig.slotsHeld(reader.owner), "each view holds its own slot, as views of one upstream do")
	})
}
