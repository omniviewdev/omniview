package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What only a window the host created itself may do: be shown the whole of a run of an action, and make or read a choice about the history. A page of a browser, a
// session of the audit gateway and every other kind of caller are refused it, by what the caller is (the kind of its principal) and by the marker on the principal,
// which the realm puts on the windows it saw the host create and on no other. The call itself is one the transport authenticated, so that what refuses is the
// principal and not the call.
func TestOnlyAWindowTheHostCreatedIsShownFullRunsAndMayAskWhatAPersonChoosesAboutTheHistory(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	transport := open(1)
	gone := func(string) application.Window { return nil }
	refused := map[string]invocation.ContextScope{
		"a session of the audit gateway":       invocation.ForWindow(gone, "audit-session-1", nil),
		"a window that the realm did not mark": invocation.ForWindow(nil, "", nil),
		"an agent":                             invocation.ForAgent("session-1"),
		"a plugin":                             invocation.ForPlugin("kubernetes"),
		"the host's own loops":                 invocation.NewScope(invocation.KindHost),
	}
	for name, realm := range refused {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: realm})
			WithAuthenticatedActionHistory(windows)(fixture.service)
			fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
			}
			target := historyTarget("web-0")
			uid := "uid-web-0"
			target.Reference.Incarnation = &uid

			runs, err := fixture.service.ActionRuns(transport, graphquery.HistoryRequest{Target: target})
			if err != nil {
				assert.Equal(t, "FORBIDDEN", codeOf(t, err), "a caller that is no window is shown no run")
			} else {
				require.Len(t, runs.Runs, 1)
				assert.Empty(t, runs.Runs[0].SessionLabel, "a window that is not the host's own is shown no session")
				assert.Empty(t, runs.Runs[0].ParamsHash, "nor the hash of the parameters")
				assert.NotEqual(t, historyActionRun(uid).RunID, runs.Runs[0].RunID, "nor the identifier of the record the host keeps of the run, which names the session that made it")
			}

			admin := NewGraphHistoryAdminService(fixture.admission, fixture.hub, graphquery.NewPresence(fixture.backend), fixture.backend, nil)
			reads, infos := fixture.backend.readCount(), fixture.backend.infoCount()
			for method, call := range map[string]func() error{
				"ListClearable":    func() error { _, refusal := admin.ListClearable(transport); return refusal },
				"ListOlderDetails": func() error { _, refusal := admin.ListOlderDetails(transport); return refusal },
				"CompactionCost":   func() error { _, refusal := admin.CompactionCost(transport); return refusal },
				"RecordLoss":       func() error { _, refusal := admin.RecordLoss(transport); return refusal },
				"Compact":          func() error { return admin.Compact(transport) },
			} {
				assert.Equal(t, "FORBIDDEN", codeOf(t, call()), method)
			}
			assert.Equal(t, reads, fixture.backend.readCount(), "a refused choice reads no history")
			assert.Equal(t, infos, fixture.backend.infoCount())
		})
	}

	t.Run("a window the host created", func(t *testing.T) {
		fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: windows.WindowRealm})
		admin := NewGraphHistoryAdminService(fixture.admission, fixture.hub, graphquery.NewPresence(fixture.backend), fixture.backend, nil)

		_, err := admin.ListOlderDetails(transport)

		require.NoError(t, err)
	})
}

// What marks a window the host created is the realm that saw the host create it, and a service takes it of the realm it stands on and of no other: a realm that is made
// elsewhere, with a creation hook, marks windows of its own, and the principal of one of them is shown no more than a page of a browser is.
func TestAHostWindowOfARealmMadeElsewhereIsNotShownWhatTheHostsWindowsAre(t *testing.T) {
	windows, _ := newActionTestWindows(t.Context(), t, nil)
	elsewhere := newHostWindowRealm()
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: elsewhere})
	WithAuthenticatedActionHistory(windows)(fixture.service)
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
	}
	target := historyTarget("web-0")
	uid := "uid-web-0"
	target.Reference.Incarnation = &uid

	runs, err := fixture.service.ActionRuns(t.Context(), graphquery.HistoryRequest{Target: target})

	require.NoError(t, err)
	require.Len(t, runs.Runs, 1)
	assert.Empty(t, runs.Runs[0].SessionLabel, "the service asks the realm it was given for the windows of the host, and that realm did not issue this one")
	assert.Empty(t, runs.Runs[0].ParamsHash)

	admin := NewGraphHistoryAdminService(fixture.admission, fixture.hub, graphquery.NewPresence(fixture.backend), fixture.backend, nil)
	_, err = admin.ListOlderDetails(t.Context())
	require.NoError(t, err, "the admin service stands on the same realm, which says the window is its own")
}
