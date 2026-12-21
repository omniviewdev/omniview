package graphquery

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// What the palette's identifier search reads from the hub, as a window is sent it. The palette makes one find by identifier through a connection of its own choosing, so these pin the two answers it depends on: the list of a
// find that nothing holds is a list on the wire, and a find that asks for the removed resources is one that only a recorded connection answers.

// A find by identifier at a connection that is live only, which nothing holds, sends `[]` and not `null`: a reader that walks the matches must not meet a null.
func TestAnIdentifierFindAtALiveOnlyConnectionThatNothingHoldsSendsAnEmptyList(t *testing.T) {
	solo := widget("solo", "solo-1", true, false)
	w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, []linktest.Resource{solo}, 1)
	principal, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindWindow), &solo)

	found, err := w.hub.Find(ctx, principal, FindRequest{Target: w.connectionTarget(&solo), Identifier: groupID})
	require.NoError(t, err)
	require.True(t, found.Live, "the connection is read from the live index, as the test says")

	assert.NotNil(t, found.Matches)
	assert.Contains(t, jsonOf(t, found), `"matches":[]`)
}

// A find by identifier that asks for the removed resources returns a holder that is gone, as its last state and marked removed, at a connection that records; at one that is live only the hub refuses it, which is why the
// palette asks for the removed resources only through a connection the person records.
func TestAnIdentifierFindForRemovedResourcesIsAnsweredOnlyWhereTheHistoryRecords(t *testing.T) {
	root := gadget()
	gone := groupHolder("gone", false)
	w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, []linktest.Resource{root, gone}, 1)
	w.wholly()
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.envs[gone.Environment], Type: gone.Type, Scope: ""}, nil, []graphhistory.Remove{{Scope: "", Name: gone.Name, Incarnation: "", EventTime: ""}}))
	window := invocation.NewScope(invocation.KindWindow)
	principal, ctx := w.callerFor(OperationFind, window, &root)

	now, err := w.hub.Find(ctx, principal, FindRequest{Target: w.connectionTarget(&root), Identifier: groupID})
	require.NoError(t, err)
	assert.Empty(t, now.Matches, "a find of now does not list what is gone")

	removed, err := w.hub.Find(ctx, principal, FindRequest{Target: w.connectionTarget(&root), Identifier: groupID, IncludeRemoved: true})
	require.NoError(t, err)
	require.Len(t, removed.Matches, 1)
	assert.True(t, removed.Matches[0].Removed)
	assert.Equal(t, NodeRemoved, removed.Matches[0].State)
	assert.Equal(t, gone.Name, removed.Matches[0].Resource.Reference.Address.ID)

	only := widget("only", "only-1", true, false)
	live := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, []linktest.Resource{only}, 1)
	liveCaller, liveCtx := live.callerFor(OperationFind, window, &only)
	_, err = live.hub.Find(liveCtx, liveCaller, FindRequest{Target: live.connectionTarget(&only), Identifier: groupID, IncludeRemoved: true})
	assert.EqualError(t, err, NotRecorded(live.connectionOf(&only)).Error())
}
