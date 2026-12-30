package graphquery

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
)

// What the index holds of a type that it does not know all of now: what was seen last is shown, and the answer never says that it is all, or that nothing is linked.

// seenLast are the ways in which a type that was listed once is not wholly known.
func seenLast() map[string]func(index *links.Index, source graphextract.KeySource) {
	return map[string]func(index *links.Index, source graphextract.KeySource){
		"listed again":       func(index *links.Index, source graphextract.KeySource) { index.Begin(source, "") },
		"its source is lost": func(index *links.Index, source graphextract.KeySource) { index.Suspend(source) },
		"listed in part":     func(index *links.Index, source graphextract.KeySource) { index.End(source, false, time.Unix(2, 0)) },
		"followed by a new one": func(index *links.Index, source graphextract.KeySource) {
			source.Session++
			index.Follow(source, func(string) bool { return true })
		},
	}
}

func TestWhatWasSeenLastOfATypeFollowedForItsKeysIsShownAsNotAll(t *testing.T) {
	for name, change := range seenLast() {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), holderOf("widgets", "live", sharedKey, true, false))
			change(w.src.Index, w.widgetSource(annexEnv, "widgets"))

			hood := w.readHood("gadget", 1)
			assert.Len(t, keyEdgesOf(hood.Edges), 1, "the link stays")
			require.Len(t, hood.Coverage.Indexing, 1, "and the answer says that there may be others")
			assert.NotEqual(t, IndexIndexed, hood.Coverage.Indexing[0].State)

			linked := w.windowLinked(LinkedRequest{}, "gadget")
			assert.Equal(t, []string{"live"}, listedNames(linked.Roots[0]))
			assert.Equal(t, Count{N: 1, AtLeast: true}, linked.Roots[0].Count)
		})
		t.Run(name+", and nothing was seen", func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), holderOf("widgets", "live", otherKey, true, false))
			require.Equal(t, Count{N: 0, AtLeast: false}, w.windowLinked(LinkedRequest{}, "gadget").Roots[0].Count, "a type that is known has none, and that is said")
			change(w.src.Index, w.widgetSource(annexEnv, "widgets"))

			assert.Equal(t, Count{N: 0, AtLeast: true}, w.windowLinked(LinkedRequest{}, "gadget").Roots[0].Count)
			assert.NotEmpty(t, w.readHood("gadget", 1).Coverage.Indexing)
		})
	}
}

// A type that is recorded is not observed while its source is lost: the history says nothing of it, and the index what was seen last.
func TestWhatWasSeenLastOfARecordedTypeIsShownToAContributorAsNotAll(t *testing.T) {
	ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}
	source := graphextract.KeySource{Plugin: "aws", Connection: "c-aws-env", Type: "certificates", Session: 1, Polled: false}
	for name, change := range seenLast() {
		t.Run(name, func(t *testing.T) {
			world := func() *hubWorld {
				w := shared(t, 1, 0, false)
				w.hide(t, "aws", "certificates")
				w.awaits(t, "aws", "certificates")
				return w
			}
			w := world()
			change(w.src.Index, source)

			got := w.asked(t, "aws", "kubernetes/ingresses/web", ask).Asks[0]
			assert.Equal(t, []string{"z000"}, namesIn(got))
			assert.Equal(t, LinkedYes, got.Linked)
			assert.True(t, got.Coverage.Partial)

			w = world()
			w.holds("aws/certificates/z000", "", arn("another", ""))
			change(w.src.Index, source)
			got = w.asked(t, "aws", "kubernetes/ingresses/web", ask).Asks[0]
			assert.Empty(t, got.Nodes)
			assert.Equal(t, LinkedUnknown, got.Linked, "that nothing seen is linked is not that nothing is")
		})
	}
}

// What the host knows that a caller may not read is not shown, whatever the index holds of it as seen last.
func TestWhatWasSeenLastIsShownToNoCallerThatMayNotReadIt(t *testing.T) {
	world := func() *hubWorld {
		w := serialWorld(t, nil, gadget(), holderOf("widgets", "live", sharedKey, true, false))
		w.src.Suspend(w.widgetSource(annexEnv, "widgets"))
		return w
	}
	named := func(w *hubWorld, principal invocation.Principal, ctx context.Context) []string {
		got, err := w.hub.Linked(ctx, principal, w.linkedRequest(LinkedRequest{}, "gadget"))
		require.NoError(t, err)
		return listedNames(got.Roots[0])
	}

	w := world()
	window, ctx := w.callerFor(OperationLinked, invocation.NewScope(invocation.KindWindow), w.byID("gadget"))
	require.Equal(t, []string{"live"}, named(w, window, ctx))

	w = world()
	w.denied["widgets/live"] = true
	assert.Empty(t, named(w, window, ctx), "the host refuses the window the resource")

	w = world()
	refused, ctx := w.callerWithout(OperationLinked, invocation.NewScope(invocation.KindWindow), w.byID("gadget"), annexEnv)
	assert.Empty(t, named(w, refused, ctx), "the host refuses the window the connection")

	w = world()
	agent, ctx := w.callerFor(OperationLinked, invocation.ForAgent("session-1"), w.byID("gadget"))
	assert.Empty(t, named(w, agent, ctx), "an agent follows no key")
	hood, err := w.read(invocation.ForAgent("session-1"), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksAll})
	require.NoError(t, err)
	assert.Len(t, hood.Nodes, 1)
	assert.Empty(t, hood.Coverage.Indexing, "and is not told that there is a type that could be linked")
}

// A type that the plugin refused is not one that waits: what the index might still hold of it is not read.
func TestARecordedTypeThatThePluginRefusesIsNotShownAsSeenLast(t *testing.T) {
	w := shared(t, 1, 0, false)
	w.hide(t, "aws", "certificates")
	w.sourcesWith(t, "aws", func(one *accesstest.Connection) {
		one.Unobserved = append(one.Unobserved, access.Unobserved{Type: "certificates", Reason: access.Refused})
	})

	got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}).Asks[0]

	assert.Empty(t, got.Nodes)
	assert.Equal(t, LinkedUnknown, got.Linked)
}

func TestAResourceOfATypeThatIsNotAllKnownIsNotSaidToHoldNoKey(t *testing.T) {
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "held", sharedKey, false, false), holderOf("widgets", "bare", otherKey, false, false))
	source := w.widgetSource(globexEnv, "widgets")
	w.src.Update(source, "", nil, []graphextract.KeyGone{{Scope: "", Name: "bare"}})
	reasons := func() []KeyReason {
		got, err := w.explain(invocation.NewScope(invocation.KindWindow), "gadget", "bare", ExplainRequest{})
		require.NoError(t, err)
		return got.Keys
	}
	assert.Equal(t, []KeyReason{{Reason: KeyReasonNoKey, End: KeyEndTo}}, reasons())
	w.src.Suspend(source)
	assert.Equal(t, []KeyReason{{Reason: KeyReasonCold, End: KeyEndTo}}, reasons())
}
