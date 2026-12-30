package graphquery

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// A contribution's read: a person's window asks, for the UI of a plugin that contributes to a page, what of that plugin's own resources the page's subject is linked to. The reach and the handles are
// the contributor's; the links are followed as the window follows them.

// asked is the contributor's read of the asks about a resource of a world, as the person's own window.
func (w *hubWorld) asked(t *testing.T, contributor, subject string, asks ...LinkedAsk) Contribution {
	t.Helper()
	got, err := w.ask(contributor, subject, asks...)
	require.NoError(t, err)
	require.Len(t, got.Asks, len(asks))
	return got
}

func (w *hubWorld) ask(contributor, subject string, asks ...LinkedAsk) (Contribution, error) {
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID(subject)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	return w.hub.Contributed(ctx, principal, invocation.ForPluginUI(contributor, principal).Principal(), w.target(r), ContributionRequest{Asks: asks})
}

func namesIn(answer AskAnswer) []string {
	var names []string
	for i := range answer.Nodes {
		names = append(names, answer.Nodes[i].Resource.Reference.Address.ID)
	}
	return names
}

// shared is a world in which an ingress of kubernetes refers to one value that many resources hold: certificates of aws among them, and siblings of a third plugin that sort before every one.
func shared(t *testing.T, certificates, siblings int, live bool) *hubWorld {
	t.Helper()
	key := func(relationship string) []linktest.Key {
		return []linktest.Key{{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}}
	}
	held := func(plugin, typ, name string, recorded bool, relationship string) linktest.Resource {
		return linktest.Resource{
			ID: plugin + "/" + typ + "/" + name, Plugin: plugin, Environment: plugin + "-env", Type: typ, Scope: "", Name: name, Keys: key(relationship), Live: !recorded, RecordedFrom: 0, Outside: false,
		}
	}
	// A config map carries no key, and its type declares none.
	bare := held("kubernetes", "configmaps", "plain", !live, "")
	bare.Keys = nil
	resources := []linktest.Resource{held("kubernetes", "ingresses", "web", !live, "uses"), bare}
	for i := range siblings {
		resources = append(resources, held("acme", "things", fmt.Sprintf("a%03d", i), true, ""))
	}
	for i := range certificates {
		resources = append(resources, held("aws", "certificates", fmt.Sprintf("z%03d", i), true, ""))
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	w := newHubWorld(t, rules, nil, resources, 0)
	w.wholly()
	// A connection that the history holds nothing of is walked live.
	w.hub.live = worldLive{w: w, declared: nil, asked: nil}
	return w
}

func TestAContributorIsAnsweredFromItsOwnLinksAlone(t *testing.T) {
	for _, live := range []bool{false, true} {
		// Eight and more resources of another plugin, and of its own, hold the value: none of them changes what the certificate is.
		for _, siblings := range []int{0, 8, 150} {
			w := shared(t, 1, siblings, live)

			got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

			assert.Equal(t, LinkedYes, got.Asks[0].Linked, "live %v, %d siblings", live, siblings)
			assert.Equal(t, []string{"z000"}, namesIn(got.Asks[0]), "live %v, %d siblings", live, siblings)
			assert.False(t, got.Asks[0].Truncated, "and nothing says that the others exist")
		}

		w := shared(t, 14, 0, live)
		got := w.asked(t, "aws", "kubernetes/ingresses/web",
			LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}},
			LinkedAsk{ID: "none", Kinds: []string{"certificates"}, Relationships: []string{"nothing-says-this"}},
		)
		assert.Len(t, got.Asks[0].Nodes, DefaultLinkedPerRoot, "live %v", live)
		assert.True(t, got.Asks[0].Truncated)
		assert.NotEmpty(t, got.Asks[0].Nodes[0].Resource.Handle)
		assert.Equal(t, 1, got.Asks[0].Edges[0].Source+got.Asks[0].Edges[0].Target, "the ends are the subject and the first of the ask's own list")
		assert.Equal(t, LinkedNo, got.Asks[1].Linked, "every index is listed, so an ask with no match is answered no")
	}
}

func TestAContributionIsToldNothingOfTheHostOrOfAnotherPlugin(t *testing.T) {
	w := shared(t, 1, 1, false)

	got := w.asked(t, "aws", "kubernetes/ingresses/web",
		LinkedAsk{ID: "theirs", Kinds: []string{"things"}}, LinkedAsk{ID: "hosts", Kinds: []string{"omniview/connection"}}, LinkedAsk{ID: "own", Kinds: []string{"certificates"}})

	assert.Equal(t, []LinkedVerdict{LinkedNo, LinkedNo, LinkedYes}, []LinkedVerdict{got.Asks[0].Linked, got.Asks[1].Linked, got.Asks[2].Linked})
	assert.Equal(t, "things", got.Asks[0].Refused, "a type of another plugin is refused by name")
	assert.Equal(t, "omniview/connection", got.Asks[1].Refused)
	assert.False(t, got.Asks[0].Coverage.Partial, "a type that is not the contributor's is no part that is not listed")
	assert.Empty(t, got.Asks[0].Nodes)
}

func TestASubjectWhoseTypeDeclaresNoKeyIsLinkedToNothing(t *testing.T) {
	w := shared(t, 1, 0, false)

	got := w.asked(t, "aws", "kubernetes/configmaps/plain", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	assert.Equal(t, LinkedNo, got.Asks[0].Linked)
}

// holds tells the live index of one resource with the keys named and no other; with none it holds the resource no more.
func (w *hubWorld) holds(id, incarnation string, keys ...graphhistory.Key) {
	r := w.byID(id)
	source := graphextract.KeySource{Plugin: r.Plugin, Connection: w.connectionOf(r), Type: r.Type, Session: 1, Polled: false}
	w.src.Update(source, "", []graphextract.KeyMember{{Scope: scopeKeyOf(r.Scope), Name: r.Name, Incarnation: incarnation, Keys: keys}}, nil)
}

// begins tells the live index of a resource of the certificates' connection that the scenario does not have, holding the value the ingress refers to.
func (w *hubWorld) begins(name string) {
	r := w.byID("aws/certificates/z000")
	source := graphextract.KeySource{Plugin: r.Plugin, Connection: w.connectionOf(r), Type: r.Type, Session: 1, Polled: false}
	w.src.Update(source, "", []graphextract.KeyMember{{Scope: "", Name: name, Keys: []graphhistory.Key{arn("one", "")}}}, nil)
}

func arn(value, relationship string) graphhistory.Key {
	return graphhistory.Key{Kind: "arn", Value: value, Relationship: relationship}
}

// An answer is published only while it still says what the index says: what it shows, its cut mark and its verdict. Nothing else of the index matters to it.
func TestAnAnswerStandsOnlyWhileItSaysWhatTheIndexSays(t *testing.T) {
	contributor := invocation.ForPluginUI("aws", invocation.ForWindow(nil, "", nil).Principal()).Principal()
	unrelated := graphhistory.Key{Kind: "unrelated", Value: "value", Relationship: ""}
	// Of the fourteen certificates that hold the value the first ten are rows, and the eleventh makes the cut mark.
	for name, one := range map[string]struct {
		change func(w *hubWorld)
		stands bool
	}{
		"nothing":              {change: func(*hubWorld) {}, stands: true},
		"another key of a row": {change: func(w *hubWorld) { w.holds("aws/certificates/z000", "", arn("one", ""), unrelated) }, stands: true},
		"an end beyond the cut that was replaced":   {change: func(w *hubWorld) { w.holds("aws/certificates/z013", "next", arn("one", "")) }, stands: true},
		"an end beyond the cut that lost the value": {change: func(w *hubWorld) { w.holds("aws/certificates/z013", "") }, stands: true},
		"an end that begins beyond the cut":         {change: func(w *hubWorld) { w.begins("zz") }, stands: true},
		"a row that was replaced":                   {change: func(w *hubWorld) { w.holds("aws/certificates/z000", "next", arn("one", "")) }, stands: false},
		"a row that lost the value":                 {change: func(w *hubWorld) { w.holds("aws/certificates/z000", "") }, stands: false},
		"an end that begins before the rows":        {change: func(w *hubWorld) { w.begins("a") }, stands: false},
		"a subject that was replaced":               {change: func(w *hubWorld) { w.holds("kubernetes/ingresses/web", "next", arn("one", "uses")) }, stands: false},
		"the listing of an asked type": {change: func(w *hubWorld) {
			w.hub.links = partial{LinkSource: w.hub.links, typ: "certificates", cut: true, dropped: 0}
		}, stands: false},
	} {
		w := shared(t, 14, 0, false)
		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})
		require.True(t, got.Asks[0].Truncated, name)

		one.change(w)

		assert.Equal(t, one.stands, w.hub.Stands(t.Context(), contributor, &got), "%s", name)
	}
}

// moving is a source in which something moves at a look of a value, as a change between two looks of one join does.
type moving struct {
	LinkSource
	at func(digest links.Digest, into []links.Hit) []links.Hit
}

func (m moving) Lookup(digest links.Digest, into []links.Hit) []links.Hit { return m.at(digest, into) }

// A join reads the index more than once, and what moves between two reads can be missed. The last comparison looks every value up again, so such an answer does not go out.
func TestAnAnswerThatMissedSomethingThatMovedDoesNotStand(t *testing.T) {
	contributor := invocation.ForPluginUI("aws", invocation.ForWindow(nil, "", nil).Principal()).Principal()
	ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}
	// from moves the value from one certificate to the other, in one frame.
	move := func(w *hubWorld, from, to string) {
		source := graphextract.KeySource{Plugin: "aws", Connection: w.connectionOf(w.byID("aws/certificates/" + from)), Type: "certificates", Session: 1, Polled: false}
		w.src.Update(source, "", []graphextract.KeyMember{{Scope: "", Name: from, Keys: nil}, {Scope: "", Name: to, Keys: []graphhistory.Key{arn("one", "")}}}, nil)
	}
	missed := func(t *testing.T, w *hubWorld) {
		got := w.asked(t, "aws", "kubernetes/ingresses/web", ask)
		require.Equal(t, LinkedNo, got.Asks[0].Linked, "the join missed it")
		assert.False(t, w.hub.Stands(t.Context(), contributor, &got))
	}

	t.Run("a value that another resource takes between the look and the read", func(t *testing.T) {
		w := shared(t, 2, 0, false)
		w.holds("aws/certificates/z001", "")
		moved := false
		w.hub.links = moving{LinkSource: w.hub.links, at: func(digest links.Digest, into []links.Hit) []links.Hit {
			hits := w.src.Lookup(digest, into)
			if !moved {
				moved = true
				move(w, "z000", "z001")
			}
			return hits
		}}
		missed(t, w)
	})
	t.Run("a resource that moves from the second value to the first between two looks", func(t *testing.T) {
		w := shared(t, 1, 0, false)
		w.holds("kubernetes/ingresses/web", "", arn("one", "uses"), arn("two", "uses"))
		moved := false
		w.hub.links = moving{LinkSource: w.hub.links, at: func(digest links.Digest, into []links.Hit) []links.Hit {
			if moved {
				return w.src.Lookup(digest, into)
			}
			moved = true
			first, second := "one", "two"
			if digest != links.DigestOf("arn", first) {
				first, second = second, first
			}
			w.holds("aws/certificates/z000", "", arn(second, ""))
			hits := w.src.Lookup(digest, into)
			w.holds("aws/certificates/z000", "", arn(first, ""))
			return hits
		}}
		missed(t, w)
	})
	t.Run("a value that moves at every look", func(t *testing.T) {
		w := shared(t, 2, 0, false)
		w.holds("aws/certificates/z001", "")
		from, to := "z000", "z001"
		w.hub.links = moving{LinkSource: w.hub.links, at: func(digest links.Digest, into []links.Hit) []links.Hit {
			hits := w.src.Lookup(digest, into)
			move(w, from, to)
			from, to = to, from
			return hits
		}}
		missed(t, w)
	})
}

// A far end that cannot be read now, by the state of its type or by a bound of the call, leaves what is linked unknown.
func TestAFarEndOfAPendingTypeOrPastTheMostConnectionsIsNotAnsweredNo(t *testing.T) {
	ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}

	w := shared(t, 1, 0, false)
	w.hub.links = stillListing{LinkSource: w.hub.links, typ: "certificates"}
	got := w.asked(t, "aws", "kubernetes/ingresses/web", ask)
	assert.Equal(t, LinkedUnknown, got.Asks[0].Linked, "a type that is being listed for the first time")
	assert.Empty(t, got.Asks[0].Nodes)

	// The certificates' connection is the one past the most a call reads.
	w = shared(t, 1, 0, false)
	var crowd []string
	held := w.byID("aws/certificates/z000")
	i := slices.IndexFunc(w.sources, func(one accesstest.Connection) bool { return one.Key.Plugin == held.Plugin })
	sources := slices.Clone(w.sources)
	for n := range access.MaxConnections {
		one := sources[i]
		one.Key.Connection = fmt.Sprintf("a%02d", n)
		sources, crowd = append(sources, one), append(crowd, one.Key.Connection)
	}
	w.hub.policy = linkPolicy(accesstest.NewSources(sources...))
	w.hub.links = crowded{LinkSource: w.hub.links, plugin: held.Plugin, connections: crowd}

	got = w.asked(t, "aws", "kubernetes/ingresses/web", ask)

	assert.Equal(t, LinkedUnknown, got.Asks[0].Linked, "a connection past the bound")
	assert.Empty(t, got.Asks[0].Nodes)
}

// stillListing is a source that is listing one type for the first time.
type stillListing struct {
	LinkSource
	typ string
}

func (l stillListing) States(into []links.TypeState) []links.TypeState {
	states := l.LinkSource.States(into)
	for i := range states {
		if states[i].Type == l.typ {
			states[i].Phase, states[i].ListedAt, states[i].Whole = links.Listing, time.Time{}, false
		}
	}
	return states
}

// crowded is a source that lists a type in more connections of a plugin, which it names before the others.
type crowded struct {
	LinkSource
	plugin      string
	connections []string
}

func (c crowded) States(into []links.TypeState) []links.TypeState {
	for _, connection := range c.connections {
		var state links.TypeState
		state.Plugin, state.Connection, state.Type, state.Phase, state.Whole = c.plugin, connection, "certificates", links.Indexed, true
		into = append(into, state)
	}
	return c.LinkSource.States(into)
}

// unbound is a source that has no authority for one type.
type unbound struct {
	LinkSource
	typ string
}

func (u unbound) Binding(ctx context.Context, plugin, connection, typ string) (string, string, bool) {
	if typ == u.typ {
		return "", "", false
	}
	return u.LinkSource.Binding(ctx, plugin, connection, typ)
}

// A link that was found is "no" only when a rule keeps its far end from the call: one that merely cannot be read now is not known.
func TestALinkWhoseFarEndCannotBeReadNowIsNotAnsweredNo(t *testing.T) {
	ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}
	verdict := func(t *testing.T, hold func(w *hubWorld)) (LinkedVerdict, bool) {
		w := shared(t, 1, 0, false)
		hold(w)
		got := w.asked(t, "aws", "kubernetes/ingresses/web", ask)
		require.Empty(t, got.Asks[0].Nodes)
		return got.Asks[0].Linked, got.Asks[0].Coverage.Partial
	}

	linked, partially := verdict(t, func(w *hubWorld) { w.hub.links = unbound{LinkSource: w.hub.links, typ: "certificates"} })
	assert.Equal(t, LinkedUnknown, linked, "its connection is not bound")
	assert.True(t, partially)

	linked, partially = verdict(t, func(w *hubWorld) { w.denied["certificates/z000"] = true })
	assert.Equal(t, LinkedNo, linked, "the host refuses it: nothing is told of it")
	assert.False(t, partially)
}

func TestARecordedKindOfTheHostIsNoTypeOfAContributor(t *testing.T) {
	resources := []linktest.Resource{
		{ID: "ingress", Plugin: "kubernetes", Environment: "kubernetes-env", Type: "ingresses", Scope: "", Name: "web", Keys: nil, Live: false, RecordedFrom: 0, Outside: false},
		{ID: "record", Plugin: access.HostPlugin, Environment: "host-env", Type: "records", Scope: "", Name: "one", Keys: nil, Live: false, RecordedFrom: 0, Outside: false},
	}
	w := newHubWorld(t, nil, nil, resources, 0)
	w.wholly()

	got := w.asked(t, "kubernetes", "ingress", LinkedAsk{ID: "hosts", Kinds: []string{"records"}})

	assert.Equal(t, "records", got.Asks[0].Refused)
}

// partial is a source that says of one type that its list is cut or that it left resources out.
type partial struct {
	LinkSource
	typ     string
	cut     bool
	dropped int
}

func (p partial) States(into []links.TypeState) []links.TypeState {
	states := p.LinkSource.States(into)
	for i := range states {
		if states[i].Type == p.typ {
			states[i].Whole, states[i].Dropped = !p.cut, p.dropped
		}
	}
	return states
}

func TestAnIncompleteIndexAnswersNothingIsKnownAndNeverNo(t *testing.T) {
	for name, held := range map[string]partial{
		"the contributor's list is cut":        {typ: "certificates", cut: true},
		"the contributor's type left some out": {typ: "certificates", dropped: 1},
	} {
		w := shared(t, 1, 0, false)
		held.LinkSource = w.hub.links
		w.hub.links = held

		// No link of the relationship is in the index: with the list whole that is "no".
		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}, Relationships: []string{"x"}})

		assert.Equal(t, LinkedUnknown, got.Asks[0].Linked, name)
		require.Len(t, got.Asks[0].Coverage.Indexing, 1, name)
		assert.Equal(t, held.dropped, got.Asks[0].Coverage.Indexing[0].Dropped, name)
	}

	// A subject that is in the index has its keys, whatever else of its type the list left out.
	w := shared(t, 1, 0, false)
	w.hub.links = partial{LinkSource: w.hub.links, typ: "ingresses", cut: true, dropped: 3}
	got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}, LinkedAsk{ID: "none", Kinds: []string{"certificates"}, Relationships: []string{"x"}})
	assert.Equal(t, []LinkedVerdict{LinkedYes, LinkedNo}, []LinkedVerdict{got.Asks[0].Linked, got.Asks[1].Linked})
}

// lost is a source that no longer lists a type of its keys-only connections, whose kept keys it still answers.
type lost struct {
	LinkSource
	typ string
}

func (l lost) LiveOnly(plugin, connection, typ string) bool {
	return typ != l.typ && l.LinkSource.LiveOnly(plugin, connection, typ)
}

func TestAnEndThatTheReachNoLongerCoversIsNoRow(t *testing.T) {
	t.Run("a type the connection no longer observes", func(t *testing.T) {
		w := shared(t, 1, 0, false)
		w.hide(t, "aws", "certificates")

		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

		assert.Empty(t, got.Asks[0].Nodes)
		assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
	})
	t.Run("a keys-only type that lost its access", func(t *testing.T) {
		w, _ := ingressWorld(t, true)
		w.wholly()
		ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}
		require.Equal(t, LinkedYes, w.asked(t, "aws", ingressWeb, ask).Asks[0].Linked, "listed, it is linked")
		w.hub.links = lost{LinkSource: w.hub.links, typ: "certificates"}

		got := w.asked(t, "aws", ingressWeb, ask)

		assert.Empty(t, got.Asks[0].Nodes)
		assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
	})
}

func TestAContributorsTypeIsNotRefusedWhileTheCatalogueIsNotWhole(t *testing.T) {
	ask := LinkedAsk{ID: "volumes", Kinds: []string{"volumes"}}
	w := shared(t, 1, 0, false)
	got := w.asked(t, "aws", "kubernetes/ingresses/web", ask)
	require.Equal(t, "volumes", got.Asks[0].Refused, "a whole catalogue without the type")

	w.awaits(t, "aws", "volumes")
	got = w.asked(t, "aws", "kubernetes/ingresses/web", ask)
	assert.Empty(t, got.Asks[0].Refused, "the type is waited for")

	w = shared(t, 1, 0, false)
	for i := range w.src.bearing {
		if w.src.bearing[i].Plugin == "aws" {
			w.src.bearing[i].LeftOut = []string{"volumes"}
		}
	}
	got = w.asked(t, "aws", "kubernetes/ingresses/web", ask)
	assert.Empty(t, got.Asks[0].Refused, "a type that the plan left out is a type of the plugin")

	w = shared(t, 1, 0, false)
	w.src.unplanned = map[access.Key]bool{{Plugin: "aws", Connection: w.target(w.byID("aws/certificates/z000")).Route.Connection}: true}
	got = w.asked(t, "aws", "kubernetes/ingresses/web", ask)
	assert.Empty(t, got.Asks[0].Refused, "a connection that is not planned yet may have it")
	assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
}

func TestAnEndThatTheWindowMayNotReadIsNoRow(t *testing.T) {
	w := shared(t, 1, 0, false)
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID("kubernetes/ingresses/web")
	refuses := invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Provider == "aws" {
			return errors.New("the host refuses this connection to this window")
		}
		return nil
	})
	ctx, err := invocation.NewBoundary(refuses).Admit(linkContext(t.Context(), window), OperationLinked, invocation.Target{
		Provider: r.Plugin, Connection: w.connectionOf(r), ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(t, err)

	got, err := w.hub.Contributed(ctx, window.Principal(), invocation.ForPluginUI("aws", window.Principal()).Principal(), w.target(r),
		ContributionRequest{Asks: []LinkedAsk{{ID: "certificates", Kinds: []string{"certificates"}}}})

	require.NoError(t, err)
	assert.Empty(t, got.Asks[0].Nodes)
}

func TestAnAnswerWhoseFarEndIsNoLongerReadDoesNotStand(t *testing.T) {
	w := shared(t, 2, 0, false)
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID("kubernetes/ingresses/web")
	principal, ctx := w.callerFor(OperationLinked, window, r)
	contributor := invocation.ForPluginUI("aws", principal).Principal()
	got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	stands, err := w.hub.Readmit(ctx, contributor, &got)
	require.NoError(t, err)
	assert.True(t, stands)

	w.denied["certificates/z001"] = true
	stands, err = w.hub.Readmit(ctx, contributor, &got)
	require.NoError(t, err)
	assert.False(t, stands)
}

func TestAContributionsHandleOpensForItsContributorOnly(t *testing.T) {
	w := shared(t, 1, 0, false)
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID("kubernetes/ingresses/web")
	principal, ctx := w.callerFor(OperationLinked, window, r)
	contributor := invocation.ForPluginUI("aws", principal)
	got, err := w.hub.Contributed(ctx, principal, contributor.Principal(), w.target(r), ContributionRequest{Asks: []LinkedAsk{{ID: "certificates", Kinds: []string{"certificates"}}}})
	require.NoError(t, err)
	require.NotEmpty(t, got.Asks[0].Nodes)
	handle := got.Asks[0].Nodes[0].Resource.Handle

	for name, scope := range map[string]*invocation.Scope{
		"the contributor": contributor,
		"another plugin":  invocation.ForPluginUI("acme", principal),
		"another window":  invocation.ForPluginUI("aws", invocation.ForWindow(nil, "", nil).Principal()),
	} {
		opened, _ := admittedAs(t, scope, OperationNeighbourhood)
		_, openErr := w.hub.OpenHandle(opened, scope.Principal(), handle)
		assert.Equal(t, name == "the contributor", openErr == nil, "%s: %v", name, openErr)
	}
}

func TestOnlyAPersonsOwnWindowFollowsLinksForAContribution(t *testing.T) {
	w := shared(t, 1, 0, false)
	r := w.byID("kubernetes/ingresses/web")
	window := invocation.ForWindow(nil, "", nil)
	principal, ctx := w.callerFor(OperationLinked, window, r)
	// A call that no transport stamp says is the window's own: a browser page.
	unstamped := context.WithValue(ctx, linkWindows{}, nil)

	got, err := w.hub.Contributed(unstamped, principal, invocation.ForPluginUI("aws", principal).Principal(), w.target(r),
		ContributionRequest{Asks: []LinkedAsk{{ID: "certificates", Kinds: []string{"certificates"}}}})

	require.NoError(t, err)
	assert.Empty(t, got.Asks[0].Nodes, "no key link is followed for it")
	assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
}

func TestAnAskWithAnIdentifierOverTheBoundIsRefused(t *testing.T) {
	w := shared(t, 1, 0, false)

	_, err := w.ask("aws", "kubernetes/ingresses/web", LinkedAsk{ID: strings.Repeat("a", MaxAskID+1), Kinds: []string{"certificates"}})

	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
}

// sourcesWith rebuilds the policy of the world over its connections after change.
func (w *hubWorld) sourcesWith(t *testing.T, plugin string, change func(*accesstest.Connection)) {
	t.Helper()
	sources := slices.Clone(w.sources)
	for i := range sources {
		if sources[i].Key.Plugin == plugin {
			sources[i].Observed = slices.Clone(sources[i].Observed)
			change(&sources[i])
		}
	}
	w.sources = sources
	w.hub.policy = linkPolicy(accesstest.NewSources(sources...))
}

func (w *hubWorld) hide(t *testing.T, plugin, typ string) {
	w.sourcesWith(t, plugin, func(one *accesstest.Connection) {
		one.Observed = slices.DeleteFunc(one.Observed, func(observed access.Observed) bool { return observed.Type == typ })
	})
}

func (w *hubWorld) awaits(t *testing.T, plugin, typ string) {
	w.sourcesWith(t, plugin, func(one *accesstest.Connection) {
		one.Unobserved = append(one.Unobserved, access.Unobserved{Type: typ, Reason: access.Pending})
	})
}

// A plugin UI is given handles of other plugins' resources too, by an anchored read; this door opens its own plugin's alone.
func TestAPageHandleOfAnotherPluginsResourceDoesNotOpen(t *testing.T) {
	w := shared(t, 1, 0, false)
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID("kubernetes/ingresses/web")
	principal, ctx := w.callerFor(OperationLinked, window, r)
	contributor := invocation.ForPluginUI("aws", principal).Principal()
	key := w.hub.handleKey(contributor, true)
	foreign := w.target(r)
	handle, err := key.seal(&foreign, true)
	require.NoError(t, err)

	_, err = w.hub.OpenPageHandle(ctx, principal, contributor, handle)

	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err))
}

func TestALinkedResourceIsAheadOfTheSubjectOrBehindItAsTheEdgeReads(t *testing.T) {
	w := shared(t, 1, 0, false)

	for _, one := range []struct {
		contributor, subject, kind string
		depth                      int
	}{
		// The ingress uses the certificate: from the ingress it is ahead, and from the certificate the ingress is behind.
		{"aws", "kubernetes/ingresses/web", "certificates", 1},
		{"kubernetes", "aws/certificates/z000", "ingresses", -1},
	} {
		got := w.asked(t, one.contributor, one.subject, LinkedAsk{ID: "linked", Kinds: []string{one.kind}})

		require.Len(t, got.Asks[0].Nodes, 1, one.subject)
		assert.Equal(t, one.depth, got.Asks[0].Nodes[0].Depth, one.subject)
	}
}

func TestARowThatAStrongAndAWeakRuleJoinNamesTheStrongOne(t *testing.T) {
	// The weak rule's key is of a kind that comes before the strong one's.
	keys := func(relationship string) []linktest.Key {
		return []linktest.Key{
			{Key: link.Key{Kind: "alias", Value: "one", Relationship: relationship}, From: 0, Until: 0},
			{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0},
		}
	}
	rules := []linktest.Rule{
		{Name: "uses-alias", Join: linktest.RuleReference, Kind: "alias", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Weak},
		{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong},
	}
	w := newHubWorld(t, rules, nil, []linktest.Resource{
		{ID: "kubernetes/ingresses/web", Plugin: "kubernetes", Environment: "kubernetes-env", Type: "ingresses", Scope: "", Name: "web", Keys: keys("uses"), Live: true, RecordedFrom: 0, Outside: false},
		{ID: "aws/certificates/one", Plugin: "aws", Environment: "aws-env", Type: "certificates", Scope: "", Name: "one", Keys: keys(""), Live: true, RecordedFrom: 0, Outside: false},
	}, 0)
	w.wholly()
	window := invocation.ForWindow(nil, "", nil)
	subject := w.byID("kubernetes/ingresses/web")
	principal, ctx := w.callerFor(OperationLinked, window, subject)

	got, err := w.hub.Contributed(ctx, principal, invocation.ForPluginUI("aws", principal).Principal(), w.target(subject),
		ContributionRequest{Links: LinksAll, Asks: []LinkedAsk{{ID: "linked", Kinds: []string{"certificates"}, Weak: true}}})

	require.NoError(t, err)
	require.Len(t, got.Asks[0].Edges, 1)
	require.NotNil(t, got.Asks[0].Edges[0].Via)
	assert.Equal(t, "uses-arn", got.Asks[0].Edges[0].Via.Rule)
	assert.Equal(t, "strong", got.Asks[0].Edges[0].Via.Strength)
}

// A contribution is joined by the rules of the subject's connection and of the contributor's own: the subject refers to a value and the contributor's resource holds it, and a rule that needs what both declare
// makes the link only when neither connection is left out of what the rules are asked of.
func TestAContributionIsJoinedByTheRulesOfTheSubjectsConnectionAndTheContributorsOwn(t *testing.T) {
	w := shared(t, 1, 0, false)
	of := func(id string) access.Key {
		r := w.byID(id)
		return access.Key{Plugin: r.Plugin, Connection: w.connectionOf(r)}
	}
	source, ok := w.hub.links.(*worldSource)
	require.True(t, ok)
	source.needs = map[string][]access.Key{"uses-arn": {of("kubernetes/ingresses/web"), of("aws/certificates/z000")}}

	got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	assert.Equal(t, LinkedYes, got.Asks[0].Linked)
	assert.Equal(t, []string{"z000"}, namesIn(got.Asks[0]))
}
