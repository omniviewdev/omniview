package settings

import (
	"testing"

	"github.com/stretchr/testify/require"

	categories "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	historyChosenList = `[{"plugin":"acme","connection":"east"}]`
	historyLeftOut    = `[{"plugin":"acme","connection":"west"}]`
)

func historyService(t *testing.T, store *settingsstore.Store) *Service {
	t.Helper()
	service, err := Initialize(Options{
		Store:      store,
		Categories: []pkgsettings.Category{categories.GraphHistory},
		Migrations: map[string]Migration{categories.GraphHistory.ID: categories.MigrateGraphHistoryValues},
	})
	require.NoError(t, err)
	return service
}

func recorded(service *Service, connection string) bool {
	return categories.GraphHistoryEnabled(service.Provider(), "acme", connection)
}

// A fresh profile has stored nothing: connecting records with no visit to Settings, and starting the host stores nothing for it.
func TestAFreshProfileRecordsEveryConnectionAndStoresNothingToDoIt(t *testing.T) {
	store := openStore(t)
	service := historyService(t, store)

	require.True(t, recorded(service, "east"))
	require.True(t, recorded(service, "west"))
	saved, err := store.LoadCategory("graphHistory")
	require.NoError(t, err)
	require.Empty(t, saved, "the mode is the default, and a default is not written")
}

// A profile that chose connections before the mode existed is recorded in those and no others, from the first start with the mode, and
// the mode is stored so that the choice does not depend on starting again with the migration.
func TestAProfileThatChoseConnectionsKeepsOnlyThoseThroughStartsAndTheChangeOfMode(t *testing.T) {
	store := openStore(t)
	require.NoError(t, store.SaveCategory("graphHistory", map[string]any{"connections": historyChosenList, "retentionDays": 30}))

	service := historyService(t, store)
	require.True(t, recorded(service, "east"), "the connection it chose")
	require.False(t, recorded(service, "west"), "no other starts to be recorded")
	saved, err := store.LoadCategory("graphHistory")
	require.NoError(t, err)
	require.Equal(t, "chosen", saved["record"], "the migration is stored")
	chosen, ok := saved["connections"].(string)
	require.True(t, ok, "the list is stored as text")
	require.JSONEq(t, historyChosenList, chosen, "the connections it chose are kept as they were")
	require.EqualValues(t, 30, saved["retentionDays"], "what else it stored is kept")

	again := historyService(t, store)
	require.True(t, recorded(again, "east"))
	require.False(t, recorded(again, "west"), "starting again changes nothing")

	// A person who then chooses to record all of them is not undone by the migration at the start after.
	result, err := again.Commit(Scope{Kind: hostScopeKind}, map[string]any{"graphHistory.record": "all", "graphHistory.excluded": historyLeftOut})
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.True(t, recorded(again, "east"))
	require.False(t, recorded(again, "west"), "the connection it left out")
	later := historyService(t, store)
	require.True(t, recorded(later, "east"), "all is kept, though the list of chosen connections is still stored")
	require.False(t, recorded(later, "west"))
	require.True(t, recorded(later, "other"))
}

// Settings a person made of the page without choosing a connection are not a choice of connections, and a profile that has only those is
// recorded as a fresh one is.
func TestAProfileThatOnlyChoseLimitsRecordsEveryConnection(t *testing.T) {
	store := openStore(t)
	require.NoError(t, store.SaveCategory("graphHistory", map[string]any{"retentionDays": 30, "maxSizeMiB": 512}))

	service := historyService(t, store)
	require.True(t, recorded(service, "east"))
	require.True(t, recorded(service, "west"))
	saved, err := store.LoadCategory("graphHistory")
	require.NoError(t, err)
	require.NotContains(t, saved, "record")
}
