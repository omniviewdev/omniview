package graphquery

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The changes of a resource and its neighbours that follow the links that keys make: a link opens and closes in the window as an edge does, and says what made it. They are read over the
// Ingress fixture of the history, with the host's live key index holding the keys of the connection of the other plugin.

// linkSource gives the hub of the rig a source of links that holds the rules, as the host does, and lets go of it when the test ends.
func (r *ingressRig) linkSource(rules []graphhistory.KeyLinkRule) *worldSource {
	r.t.Helper()
	source := &worldSource{Index: links.New(links.DefaultLimits()), rules: rules, sensitive: nil, mu: sync.Mutex{}, left: nil, person: nil, recorded: nil}
	r.t.Cleanup(source.Close)
	r.hub.links = source
	return source
}

// feedType tells the index that a connection lists a type whose members bear a key, as the ingest does.
func feedType(source *worldSource, plugin, connection, typ string) {
	key := graphextract.KeySource{Plugin: plugin, Connection: connection, Type: typ, Session: 1, Polled: false}
	source.Follow(key, nil)
	source.Begin(key, "")
	source.Part(key, "", []graphextract.KeyMember{{Scope: "", Name: typ + "-1", Keys: []graphhistory.Key{{Kind: graphhistorytest.KeyVPCID, Value: "sg-0", Relationship: ""}}}})
	source.End(key, true, time.Unix(1, 0))
}

// changesOfIngress asks for the changes of the Ingress, since the history began, as a window does.
func (r *ingressRig) changesOfIngress(mode LinkMode) (Changes, error) {
	r.t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(r.t.Context(), scope), OperationChanges, invocation.Target{
		Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(r.t, err)
	return r.hub.Changes(ctx, scope.Principal(), ChangesRequest{
		Target: r.root().Root.Target, Up: 1, Down: 1, Relationships: nil, From: "", To: "", Links: mode, Limit: 0, Cursor: "",
	})
}

func keyEdges(changes Changes) []EdgeChange {
	var keyed []EdgeChange
	for i := range changes.Edges {
		if changes.Edges[i].Origin == OriginKeys {
			keyed = append(keyed, changes.Edges[i])
		}
	}
	return keyed
}

func TestChangesThatFollowLinksTellTheLinksThatOpenedWithWhatMadeThem(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource(rig.fixture.Rules())
	feedType(source, "aws", "a1", "securitygroups")

	off, err := rig.changesOfIngress(LinksOff)
	require.NoError(t, err)
	assert.Empty(t, keyEdges(off), "a window that follows no link is told of no link that keys made")
	assert.Empty(t, off.Coverage.Left)

	linked, err := rig.changesOfIngress("")
	require.NoError(t, err)
	keyed := keyEdges(linked)
	require.NotEmpty(t, keyed, "the default mode follows the strong links: the Ingress opened a link to the security group that the other plugin lists")
	kinds := make(map[string]bool)
	for _, edge := range keyed {
		assert.Equal(t, ChangeAdded, edge.Kind)
		require.NotNil(t, edge.Via)
		assert.Equal(t, "uses-"+edge.Via.Kind, edge.Via.Rule)
		assert.Equal(t, string(graphhistory.KeyStrong), edge.Via.Strength)
		assert.Empty(t, edge.Via.Value, "a change says what made a link and never the value of the key")
		kinds[edge.Via.Kind] = true
	}
	assert.True(t, kinds[graphhistorytest.KeyVPCID], "and the Ingress opened one through the identifier of a security group")
	assert.Len(t, linked.Edges, len(off.Edges)+len(keyed), "the edges that resources declare are the same, and the links come with them")
	assert.Empty(t, linked.Coverage.Left, "every type that bears keys is recorded: nothing was left out")
	assert.NotContains(t, jsonOf(t, linked), string(rig.recorded.Environments["aws"]), "no environment handle")
}

func TestChangesThatFollowLinksSayWhichLiveTypesTheyLeftOut(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource(rig.fixture.Rules())
	feedType(source, "aws", "a1", "securitygroups")
	feedType(source, "aws", "a1", "ghosts")

	linked, err := rig.changesOfIngress(LinksStrong)
	require.NoError(t, err)
	assert.Equal(t, []LeftOut{{Plugin: "aws", Connection: "a1", Type: "ghosts"}}, linked.Coverage.Left,
		"a resource that is live only has no history, and a window is no instant of the index: the type the read left out is named, by its connection")

	off, err := rig.changesOfIngress(LinksOff)
	require.NoError(t, err)
	assert.Empty(t, off.Coverage.Left, "a read that follows no link left none out")
}

func TestChangesThatFollowLinksRefuseALinkThatNoRuleInForceMakes(t *testing.T) {
	rig := newIngressRig(t)
	source := rig.linkSource([]graphhistory.KeyLinkRule{{
		Name: "uses-acme.other", Join: graphhistory.JoinReference, Kind: "acme.other", With: "", Agree: nil, Relationship: "uses", Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
	}})
	feedType(source, "aws", "a1", "securitygroups")

	_, err := rig.changesOfIngress(LinksStrong)
	require.Error(t, err, "the history returned a link of a rule that the host does not have in force: its fault, and the call fails with nothing of the answer")
	assert.Equal(t, "INTERNAL", resourcev2.ErrorCode(err))
}

func TestChangesThatFollowLinksAreTheChangesThatFollowNoneWhenThereIsNoRule(t *testing.T) {
	rig := newIngressRig(t)
	rig.linkSource(nil)

	linked, err := rig.changesOfIngress(LinksStrong)
	require.NoError(t, err)
	off, err := rig.changesOfIngress(LinksOff)
	require.NoError(t, err)
	assert.Equal(t, jsonOf(t, off), jsonOf(t, linked), "with no rule in force a read that follows links is the read that does not")
}

// Compare the complete pages, including the position the cursor holds rather than its random nonce. The signature of the reach is left out of the position: it names the environments of one
// world, which are no two worlds' alike.
func (w *hubWorld) changePages(ctx context.Context, principal invocation.Principal, request ChangesRequest) []Changes {
	w.t.Helper()
	var pages []Changes
	for {
		page, err := w.hub.Changes(ctx, principal, request)
		require.NoError(w.t, err)
		request.Cursor = page.Next
		if page.Next != "" {
			c := w.hub.begin(OperationChanges, principal, request.Target, options{})
			c.bound = request.bindChanges(c.request()).digest()
			var position watchPosition
			position, err = c.openPosition(request.Cursor)
			require.NoError(w.t, err)
			position.reach = 0
			page.Next = position.text()
		}
		pages = append(pages, page)
		if request.Cursor == "" {
			return pages
		}
		require.Less(w.t, len(pages), 10)
	}
}

func TestChangesLinksDeniedBridgeDoesNotChangePages(t *testing.T) {
	root := gadget()
	far := widget("far", farName, false, false)
	bridge := widget("bridge", hiddenName, false, true)
	bridge.Keys = append(bridge.Keys, keyOf(serialKind, "second", "uses"))
	child := widget("child", "only-behind-bridge", false, false)
	child.Keys = []linktest.Key{keyOf(serialKind, "second", "")}
	read := func(resources []linktest.Resource, limit int) []Changes {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), &root)
		return w.changePages(ctx, principal, ChangesRequest{Target: w.target(&root), Down: 2, Limit: limit})
	}
	for _, limit := range []int{1, 2, 3, 0} {
		want := read([]linktest.Resource{root, far, child}, limit)
		require.Contains(t, jsonOf(t, want), farName)
		require.NotContains(t, jsonOf(t, want), child.Name)
		got := read([]linktest.Resource{root, far, child, bridge}, limit)
		assert.Equal(t, want, got, "a denied bridge, its keys and its descendants cannot spend a slot, alter a cursor or set a cut")
	}
}

func TestChangesLinksHiddenConnectionDoesNotChangePages(t *testing.T) {
	root := gadget()
	far := widget("far", farName, false, false)
	hidden := widget("hidden", hiddenName, false, false)
	hidden.Environment = "separate"
	scope := invocation.NewScope(invocation.KindWindow)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == "c-"+hidden.Environment {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationChanges, invocation.Target{})
	require.NoError(t, err)
	read := func(resources ...linktest.Resource) []Changes {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		return w.changePages(ctx, scope.Principal(), ChangesRequest{Target: w.target(&root), Down: 1, Limit: 1})
	}
	with := read(root, far, hidden)
	require.NotContains(t, jsonOf(t, with), hiddenName)
	assert.Equal(t, read(root, far), with)
}

func TestChangesNameAModeThatIsOneOrAreRefused(t *testing.T) {
	rig := newIngressRig(t)
	_, err := rig.changesOfIngress("sometimes")
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}
