package graphquery

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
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
		return []linktest.Key{{Key: sdklink.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}}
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
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: sdklink.Strong}}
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

// keysRead answers the keys of the subject as they are on each read of them: a subject that changes while it is read.
type keysRead struct {
	LinkSource
	of    links.Resource
	reads int
	until int
}

func (k *keysRead) Keys(resource links.Resource, into []links.Key) ([]links.Key, bool) {
	out, held := k.LinkSource.Keys(resource, into)
	if resource == k.of {
		k.reads++
		if k.reads <= k.until {
			out = append(out, links.Key{Kind: "other", Digest: links.DigestOf("other", strconv.Itoa(k.reads)), Relationship: ""})
		}
	}
	return out, held
}

func TestAnAnswerOfASubjectThatChangedMeanwhileIsMadeAgainOnceAndThenSaysNothing(t *testing.T) {
	for until, want := range map[int]LinkedVerdict{1: LinkedYes, 100: LinkedUnknown} {
		w := shared(t, 1, 0, false)
		source := &keysRead{LinkSource: w.hub.links, of: links.Resource{Plugin: "kubernetes", Connection: w.target(w.byID("kubernetes/ingresses/web")).Route.Connection, Type: "ingresses", Scope: "", Name: "web"}, reads: 0, until: until}
		w.hub.links = source

		got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

		assert.Equal(t, want, got.Asks[0].Linked, "changing for %d reads", until)
		assert.LessOrEqual(t, source.reads, 4, "one retry and no more")
	}
}

func TestAnAnswerWhoseFarEndIsNoLongerReadDoesNotStand(t *testing.T) {
	w := shared(t, 2, 0, false)
	window := invocation.ForWindow(nil, "", nil)
	r := w.byID("kubernetes/ingresses/web")
	principal, ctx := w.callerFor(OperationLinked, window, r)
	contributor := invocation.ForPluginUI("aws", principal).Principal()
	got := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "certificates", Kinds: []string{"certificates"}})

	stands, err := w.hub.Confirm(ctx, principal, contributor, w.target(r), &got)
	require.NoError(t, err)
	assert.True(t, stands)

	w.denied["certificates/z001"] = true
	stands, err = w.hub.Confirm(ctx, principal, contributor, w.target(r), &got)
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
