package graphquery

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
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
	assert.Empty(t, got.Asks[0].Nodes)
}

func TestASubjectWhoseTypeDeclaresNoKeyIsLinkedToNothing(t *testing.T) {
	w := shared(t, 1, 0, false)

	got := w.asked(t, "aws", "kubernetes/configmaps/plain", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	assert.Equal(t, LinkedNo, got.Asks[0].Linked)
}

// changing is a source whose generation of a connection moves on a number of looks, as one does while keys begin and end.
type changing struct {
	LinkSource
	looks, until int
}

func (c *changing) Generation(plugin, connection string) uint64 {
	c.looks++
	if c.looks <= c.until {
		return uint64(c.looks)
	}
	return c.LinkSource.Generation(plugin, connection)
}

func TestAnAnswerOfKeysThatChangedMeanwhileIsMadeAgainOnceAndThenSaysNothing(t *testing.T) {
	// Each look at the two connections asks twice: a change during the first join, and changes for as long as anyone looks.
	for until, want := range map[int]LinkedVerdict{2: LinkedYes, 1000: LinkedUnknown} {
		w := shared(t, 1, 0, false)
		w.hub.links = &changing{LinkSource: w.hub.links, looks: 0, until: until}

		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

		assert.Equal(t, want, got.Asks[0].Linked, "changing for %d looks", until)
		assert.Len(t, got.Asks[0].Nodes, map[LinkedVerdict]int{LinkedYes: 1, LinkedUnknown: 0, LinkedNo: 0}[want])
	}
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

func (l lost) LiveScopes(plugin, connection, typ string) ([]string, bool) {
	if typ == l.typ {
		return nil, false
	}
	return l.LinkSource.LiveScopes(plugin, connection, typ)
}

func TestAnEndThatTheReachNoLongerCoversIsNoRow(t *testing.T) {
	t.Run("a type the connection no longer observes", func(t *testing.T) {
		w := shared(t, 1, 0, false)
		w.hide(t, "aws", "certificates")

		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

		assert.Empty(t, got.Asks[0].Nodes)
		assert.NotEqual(t, LinkedYes, got.Asks[0].Linked)
	})
	t.Run("a keys-only type that lost its access", func(t *testing.T) {
		w, _ := ingressWorld(t, true)
		w.wholly()
		ask := LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}}
		require.Equal(t, LinkedYes, w.asked(t, "aws", ingressWeb, ask).Asks[0].Linked, "listed, it is linked")
		w.hub.links = lost{LinkSource: w.hub.links, typ: "certificates"}

		got := w.asked(t, "aws", ingressWeb, ask)

		assert.Empty(t, got.Asks[0].Nodes)
		assert.NotEqual(t, LinkedYes, got.Asks[0].Linked)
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

	stands, err := w.hub.Confirm(ctx, contributor, w.target(r), &got)
	require.NoError(t, err)
	assert.True(t, stands)

	w.denied["certificates/z001"] = true
	stands, err = w.hub.Confirm(ctx, contributor, w.target(r), &got)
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
