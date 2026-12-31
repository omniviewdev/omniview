package plugin

import (
	"context"
	"sync"
	"sync/atomic"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
)

// joinModules makes each module of the manager anew, with what it stands on. What a module needs of the manager it gets as a function, so that
// no module can reach the manager.
func (pm *pluginManager) joinModules(stateRoot, pluginsRoot *appstate.ScopedRoot, catalog *Catalog) {
	pm.pluginLocks = pluginLocks{pluginOpsMu: sync.Mutex{}, pluginOpsLocks: nil, installOpsLocks: nil}
	pm.lifecycleSpans = lifecycleSpans{lifecycleCtxs: sync.Map{}}
	pm.pluginFolders = pluginFolders{stateRoot: stateRoot, pluginsRoot: pluginsRoot}
	pm.unfinishedChanges = unfinishedChanges{
		pluginFolders: &pm.pluginFolders,
		isBuiltin:     func(id string) bool { _, is := pm.builtin(id); return is },
	}
	pm.pluginRecords = pluginRecords{
		pluginLocks:           &pm.pluginLocks,
		unfinished:            &pm.unfinishedChanges,
		pluginFolders:         &pm.pluginFolders,
		logger:                pm.logger,
		hostContext:           func() context.Context { return pm.ctx },
		validateManagedSource: pm.validateManagedSource,
		catalog:               catalog,
		phases:                phaseWatch{mu: sync.Mutex{}, next: 0, subs: nil},
		unbackedSeen:          atomic.Bool{},
		syncLedgerDir:         nil,
		recordsMu:             sync.RWMutex{},
		records:               make(map[string]*plugintypes.PluginRecord),
		pendingArchiveState:   nil,
		refusedIDs:            nil,
		refusedPending:        nil,
		refusedScanned:        false,
		refusedLedgerRead:     false,
		refusedLedgerErr:      nil,
	}
}
