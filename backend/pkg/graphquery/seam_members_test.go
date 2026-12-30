package graphquery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

// An object that is named by text that holds a character that is not drawn is named as one with none: a reference never carries it.
func TestAMatchNeverNamesAnObjectByTextThatIsNotDrawn(t *testing.T) {
	for name, unsafe := range map[string]string{"a line break": "uid\nforged", "a control of direction": "uid-\u202egpj", "a line separator": "uid\u2028forged"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			lying := &liar{Reader: f.reader}
			findAnswer(func(out *graphhistory.FindResult) { out.Matches[0].Incarnation = unsafe })(f, lying)
			f.hub.reader = lying
			found, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods"})
			require.NoError(t, err)
			require.Len(t, found.Matches, 2)
			assert.Nil(t, found.Matches[0].Resource.Reference.Incarnation)
			require.NotNil(t, found.Matches[1].Resource.Reference.Incarnation)
			assert.Equal(t, "uid-web-1", *found.Matches[1].Resource.Reference.Incarnation)
		})
	}
}

// A handle of a match names the address and the object that were found. A history that was cleared and recorded again is read by it while the address holds the same
// object, or one that claims none, and not once it holds another.
func TestAHandleOfAMatchReadsTheAddressAfterAClearOnlyWhileNoOtherObjectHoldsIt(t *testing.T) {
	for name, tc := range map[string]struct {
		recreated string
		read      bool
	}{
		"the same object":           {"uid-gadget-1", true},
		"an object that names none": {"", true},
		"another object":            {"uid-other", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAnchorWorld(t, false)
			process := invocation.ForPlugin("acme")
			ctx, principal := admittedAs(t, process, OperationFind)
			found, err := w.hub.Find(ctx, principal, FindRequest{Target: Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: nil}, Type: "gadgets", Prefix: "gadget-1"})
			require.NoError(t, err)
			require.Len(t, found.Matches, 1)
			for more := true; more; {
				step, clearErr := w.ref.Clear(t.Context(), graphhistory.ClearRequest{Environment: w.env, Before: "", MaxRows: 0, Abandon: false})
				require.NoError(t, clearErr)
				more = step.More
			}
			listing(t, w.ref, graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}, upsertOf("", "gadget-1", "2", tc.recreated))

			history, _ := admittedAs(t, process, OperationHistory)
			target, err := w.hub.OpenHandle(history, principal, found.Matches[0].Resource.Handle)
			require.NoError(t, err)
			versions, err := w.hub.History(history, principal, HistoryRequest{Target: target})
			if !tc.read {
				assert.Equal(t, "NOT_FOUND", codeOf(err))
				return
			}
			require.NoError(t, err)
			assert.Len(t, versions.Versions, 1, "only what was recorded since the clear")
		})
	}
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
