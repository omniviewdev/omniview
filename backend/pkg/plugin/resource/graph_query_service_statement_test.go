package resource

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The budget that a statement runs under is the one of the caller that the transport and the realm say it is: only a window the host created itself that the transport authenticated for the
// call is the person's own, and is held to nothing of the hub's. A session of the audit gateway, a window the realm did not mark and every other caller that runs statements run the plans
// that fit the guest budget, and a kind that runs none is refused before the history is asked anything.
func TestAStatementRunsUnderTheBudgetOfTheCallerTheTransportAndTheRealmSay(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	transport := open(1)
	gone := func(string) application.Window { return nil }
	plan := graphhistory.StatementResult{
		EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Cost: graphhistory.StatementCost{Rounds: 1, Operations: 1, Anchors: 1, Rows: 1},
		Envelope: json.RawMessage(`{"version":1,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{}}`),
	}
	for name, tc := range map[string]struct {
		realm  invocation.ContextScope
		budget graphquery.StatementBudget
	}{
		"a window the host created":            {windows.WindowRealm, graphquery.OwnStatementBudget()},
		"a session of the audit gateway":       {invocation.ForWindow(gone, "audit-session-1", nil), graphquery.GuestStatementBudget()},
		"a window that the realm did not mark": {invocation.ForWindow(nil, "", nil), graphquery.GuestStatementBudget()},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: tc.realm, windows: windows})
			fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) { return plan, nil }

			explained, err := fixture.service.Statement(transport, graphquery.StatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n", Explain: true})

			require.NoError(t, err)
			assert.Equal(t, tc.budget, explained.Budget)
			assert.Equal(t, graphquery.StatementCost{Rounds: 1, Operations: 1, Anchors: 1, Rows: 1}, explained.Cost)
		})
	}

	t.Run("a plugin", func(t *testing.T) {
		fixture := newHistoryFixture(t, fixtureOptions{realm: invocation.ForPlugin("kubernetes"), windows: windows})
		reads, infos := fixture.backend.readCount(), fixture.backend.infoCount()

		_, err := fixture.service.Statement(transport, graphquery.StatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n"})

		require.Error(t, err)
		assert.Equal(t, "FORBIDDEN", codeOf(t, err), "a plugin runs no statement")
		assert.Equal(t, reads, fixture.backend.readCount(), "and the history is asked nothing")
		assert.Equal(t, infos, fixture.backend.infoCount())
	})
}
