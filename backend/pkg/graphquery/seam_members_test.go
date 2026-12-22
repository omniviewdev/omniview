package graphquery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// Who may call a procedure through a statement is told to the history from the kind of the principal of the call, for the plan and for the run: the host
// and a window may, and a guest may not. The kinds that run no statement never reach the history.
func TestOnlyAStatementOfTheHostOrAWindowMayCallAProcedure(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1, bothAgents())
	w.wholly()
	asked := &statementCalls{Reader: w.hub.reader}
	w.hub.reader = asked
	first := w.byID("gadget")
	for name, tc := range map[string]struct {
		scope *invocation.Scope
		guest bool
	}{
		"host":   {invocation.NewScope(invocation.KindHost), false},
		"window": {invocation.NewScope(invocation.KindWindow), false},
		"agent":  {invocation.ForAgent("session-1"), true},
	} {
		asked.queries = nil
		principal, ctx := w.callerFor(OperationStatement, tc.scope, first)
		_, err := w.hub.Statement(ctx, principal, StatementRequest{Text: "MATCH (g:gadgets {scope:'',name:'gadget-1'}) RETURN g.name", MaxRows: guestRows})
		require.NoError(t, err, name)
		require.Len(t, asked.queries, 2, "%s: the plan and then the run", name)
		for _, query := range asked.queries {
			assert.Equal(t, tc.guest, query.NoProcedures, "%s: explaining %v", name, query.Explain)
		}
	}
}

// A match of a recorded resource names the object the history found, so that a read about it is held to that object.
func TestAMatchOfAFindNamesTheObjectTheHistoryFound(t *testing.T) {
	f := newFixture(t, false)
	found, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods"})
	require.NoError(t, err)
	objects := make(map[string]string, len(found.Matches))
	for _, match := range found.Matches {
		require.NotNil(t, match.Resource.Reference.Incarnation, "%s", match.Resource.Reference.Address.ID)
		objects[match.Resource.Reference.Address.ID] = *match.Resource.Reference.Incarnation
	}
	assert.Equal(t, map[string]string{"web-0": "uid-web-0", "web-1": "uid-web-1"}, objects)
}

// The history is not trusted to have named an object by valid text: a name of one that is over the bound of the seam fails the call, and nothing of it is shown.
func TestAMatchThatNamesAnObjectByMoreThanTheSeamHoldsFailsTheCall(t *testing.T) {
	f := newFixture(t, false)
	lying := &liar{Reader: f.reader}
	findAnswer(func(out *graphhistory.FindResult) {
		out.Matches[0].Incarnation = strings.Repeat("x", graphhistory.MaxNameBytes+1)
	})(f, lying)
	f.hub.reader = lying
	found, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods"})
	assert.Equal(t, internalFault, codeOf(err))
	assert.Empty(t, found.Matches)
}
