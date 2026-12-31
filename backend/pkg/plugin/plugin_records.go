package plugin

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// pluginRecords knows which plugins are installed and what each is doing, and keeps that across restarts.
// It has the record of each plugin and the state file that keeps the records. It also reads what an interrupted install or uninstall left
// in a plugin's folder, because that decides whether the plugin may load. The built-in plugins and the ids that the ID rule refuses are here too.
//
// Where to look: the state file is in state.go and manager.go, the refused ids in refused_ledger.go, the built-in plugins in catalog.go, what an
// interrupted install left in archive_*.go, an interrupted uninstall in uninstall_recovery.go, and whether a plugin fits this host in fit*.go.
type pluginRecords struct {
	pluginLocks *pluginLocks
	logger      logging.Logger
	// hostContext returns the context that the host runs under. It returns nil before Initialize or Run: use installBaseContext or metricContext
	// where that can be.
	hostContext func() context.Context
	// validateManagedSource says whether the workspace that the host was started for manages the linked source of a plugin. It returns an error
	// if the source may not be used now. It reads the records itself, so call it with no lock held.
	validateManagedSource func(id, source string, archive *archiveRecovery) (bool, error)

	// stateRoot is ~/.omniview, with the state files. The package variable stateMu guards the file of the records: take it before recordsMu.
	stateRoot *appstate.ScopedRoot
	// pluginsRoot is ~/.omniview/plugins, with a folder for each plugin.
	pluginsRoot *appstate.ScopedRoot
	// catalog holds the built-in plugins. It does not change.
	catalog *Catalog
	// phases tells its subscribers when the phase of a plugin changes (phase_watch.go). It has a lock of its own.
	phases phaseWatch
	// unbackedSeen says that a plugin with window code and no backend has been enabled since the app started. It never goes back to false
	// (HasUnbackedUI).
	unbackedSeen atomic.Bool
	// startupEraseBudget is how long a start may take to finish uninstalls. Zero is defaultStartupUninstallBudget: only tests set another.
	startupEraseBudget time.Duration
	// syncLedgerDir syncs the directory of the ledger after the ledger is renamed into place. Nil syncs the state root: only tests set another.
	syncLedgerDir func() error

	// recordsMu guards the fields below, and what says so where it is declared: in pluginManager (extensions, themes, ownersToStartFor), in
	// checkPacks, viewFiles and linkedThemeWatch. A record that is stored here may be changed in place, under this lock.
	//
	// The order: the install lock of a plugin, its lifecycle lock (pluginLocks), and recordsMu last. stateMu, HealthChecker.mu and
	// pluginManager.themePaintMu are taken before recordsMu, never while it is held.
	recordsMu sync.RWMutex
	// records are the plugins that are installed, by id.
	records map[string]*plugintypes.PluginRecord
	// pendingArchiveState is, for each install that has not committed yet, the record from before it. The state file keeps that one until the
	// commit.
	pendingArchiveState map[string]*plugintypes.PluginStateRecord
	// refusedIDs are the ids that the ID rule refuses: those of installed plugins, found before any plugin loads, and those in the ledger
	// (refusedPending).
	refusedIDs map[string]struct{}
	// refusedPending is the ledger: the ids of refused plugins that were uninstalled and that the relay has not settled.
	refusedPending map[string]struct{}
	// refusedScanned says that the ledger was read and the folders were listed. Until then the refused ids are not known.
	refusedScanned bool
	// refusedLedgerRead says that the ledger was read, so that writing it loses no id.
	refusedLedgerRead bool
	// refusedLedgerErr is why the ledger cannot be read. While it is set the ids are not known and the ledger is not written.
	refusedLedgerErr error
}
