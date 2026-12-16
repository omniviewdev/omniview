package graphquery

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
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
	source.Follow(key)
	source.Begin(key, "")
	source.Part(key, "", []graphextract.KeyMember{{Scope: "", Name: typ + "-1", Keys: []graphhistory.Key{{Kind: graphhistorytest.KeyVPCID, Value: "sg-0", Relationship: ""}}}})
	source.End(key, "", true, time.Unix(1, 0))
}

// changesOfIngress asks for the changes of the Ingress, since the history began, as a window does.
func (r *ingressRig) changesOfIngress(mode LinkMode) (Changes, error) {
	r.t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(context.Background()), OperationChanges, invocation.Target{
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

func TestChangesNameAModeThatIsOneOrAreRefused(t *testing.T) {
	rig := newIngressRig(t)
	_, err := rig.changesOfIngress("sometimes")
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}
