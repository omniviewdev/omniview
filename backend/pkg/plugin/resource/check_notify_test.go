package resource

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// checkHeard counts what OnChange told of each connection. Its subscriber asks the host again, which a call made under a
// lock of the host would never answer.
type checkHeard struct {
	mu    sync.Mutex
	told  map[ingestConnectionKey]int
	leave func()
}

func hearChecks(t *testing.T, host *CheckHost) *checkHeard {
	t.Helper()
	heard := &checkHeard{told: make(map[ingestConnectionKey]int)}
	heard.leave = host.OnChange(func(pluginID, connection string) {
		host.Serves(pluginID, connection)
		host.Findings(pluginID, connection, checks.Query{})
		host.Coverage(pluginID, connection)
		heard.mu.Lock()
		defer heard.mu.Unlock()
		heard.told[ingestConnectionKey{pluginID: pluginID, connection: connection}]++
	})
	t.Cleanup(heard.leave)
	return heard
}

// take answers how often the connection of the rig was told of since it was last asked.
func (h *checkHeard) take() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.told[checkRigKey()]
	delete(h.told, checkRigKey())
	return n
}

func servedFindings(rig *checkRig, query checks.Query) int {
	return rig.host.Findings("p1", checkRigConnection, query).Len()
}

func TestFindingsAreOfOneServedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		require.False(t, rig.host.Serves("p1", checkRigConnection))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.True(t, rig.host.Serves("p1", checkRigConnection))
		require.Equal(t, 1, servedFindings(rig, checks.Query{}))
		// The connection of the query is the host's to say.
		require.Equal(t, 1, servedFindings(rig, checks.Query{Connection: "another"}))
		require.Zero(t, rig.host.Findings("p1", "conn-2", checks.Query{}).Len())
		require.Zero(t, rig.host.Findings("p2", checkRigConnection, checks.Query{}).Len())

		rig.host.connectionStopped("p1", checkRigConnection)

		require.False(t, rig.host.Serves("p1", checkRigConnection), "before the goroutine has run")
		require.Zero(t, servedFindings(rig, checks.Query{}))
	})
}

func TestAConnectionThatIsOffAnswersNoFindingsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.True(t, rig.host.Serves("p1", checkRigConnection))

		rig.background.Store(false)

		require.False(t, rig.host.Serves("p1", checkRigConnection))
		require.Zero(t, servedFindings(rig, checks.Query{}))
		require.Equal(t, 1, rig.findings().Len(), "the engine still holds it")
	})
}

func TestOnChangeHearsATypeTurnDeniedWithNoFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		refuse := make(chan struct{})
		rig.provider.refusing(func(resourcev2.SourceOpenRequest) error {
			<-refuse
			return resourcev2.NewError("FORBIDDEN", "no")
		})
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		heard := hearChecks(t, rig.host)

		close(refuse)
		rig.judge()

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageDenied}}, rig.coverage())
		require.Positive(t, heard.take())
		require.Zero(t, rig.findings().Len())
	})
}

func TestOnChangeHearsFindingsSettingsPacksAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		heard := hearChecks(t, rig.host)
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.Positive(t, heard.take(), "a connection is served")

		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.host.PacksChanged("p1")
		require.Positive(t, heard.take(), "packs")

		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Positive(t, heard.take(), "a finding")

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		require.Positive(t, heard.take(), "settings, before the goroutine has run")
		rig.judge()
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		rig.judge()
		heard.take()

		rig.host.connectionStopped("p1", checkRigConnection)
		require.Positive(t, heard.take(), "a stop, before the goroutine has run")
		rig.judge()

		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		heard.take()
		rig.host.pluginStopped("p1")
		require.Positive(t, heard.take(), "a plugin that is gone")
		rig.judge()

		heard.leave()
		heard.take()
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.Zero(t, heard.take(), "a subscriber that left")
	})
}

func TestARemovedConnectionIsToldOnceItsSettingsAreErased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var removed []string
		rig.host.removed = func(pluginID, connection string) { removed = append(removed, pluginID+"/"+connection) }
		rig.start(t, "p1", checkRigConnection)
		heard := hearChecks(t, rig.host)

		erase := rig.host.connectionRemoved("p1", checkRigConnection)
		require.Empty(t, removed, "nothing is told under the controller's lock")
		erase()

		require.Equal(t, []string{"p1/conn-1"}, removed)
		require.NoError(t, rig.host.pluginUninstalled("p1"))
		require.Equal(t, []string{"p1/conn-1", "p1/"}, removed, "an uninstalled plugin is told with no connection")
		rig.judge()
		require.Positive(t, heard.take())
		rig.host.SettingsChanged()
		heard.mu.Lock()
		defer heard.mu.Unlock()
		require.Positive(t, heard.told[ingestConnectionKey{pluginID: "", connection: ""}], "also with no connection held")
	})
}

func TestTypeNamesAreTheDisplayNameAndTheShortNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		inner := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := inner(ctx, request)
			catalog.Types = slices.Clone(catalog.Types)
			for i := range catalog.Types {
				if catalog.Types[i].Type == "pods" {
					catalog.Types[i].DisplayName, catalog.Types[i].ShortNames = "Pods", []string{"po", "pod", "extra"}
				}
			}
			return catalog, err
		})
		require.Equal(t, [3]string{}, rig.host.TypeNames("p1", checkRigConnection, "pods"), "not connected")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Equal(t, [3]string{"Pods", "po", "pod"}, rig.host.TypeNames("p1", checkRigConnection, "pods"))
		require.Equal(t, [3]string{}, rig.host.TypeNames("p1", checkRigConnection, "unknown"))
	})
}
