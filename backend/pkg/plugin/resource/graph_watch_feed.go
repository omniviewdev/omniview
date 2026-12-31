package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// What the ingest tells the hub's registry of watches: that the history committed, that what a connection observes changed, that maintenance changed what a read returns, that the live
// key index changed, that a window is gone and that the host is closing. They are the registry's inputs ([graphquery.Upkeep]), which only the code that builds the hub holds: [NewGraphHub] hands them to the ingest,
// and the ingest holds them from the moment the hub is built, and none before. Nothing follows a watch until the hub exists, so a notice that comes earlier tells nobody anything.
//
// Every one is called from a goroutine of the sink or under the locks of the ingest: it is non-blocking, reads nothing and waits for nothing, and the ingest holds none of its locks
// across it that the registry could want. What the host says of the history of a connection, which no commit says, goes the same way through the state feed (graph_watch_state.go).

// graphWatchFeed joins the ingest to the hub's registry of watches: the registry's inputs, the feed of the state of the connections, and the windows that its nudges are told to.
type graphWatchFeed struct {
	upkeep  *graphquery.Upkeep
	windows *graphWatchWindows
	state   *graphWatchState
}

// attachWatches gives the ingest the inputs of the registry of the hub that was built over it. A host with no ingest has none to give them to, and its hub is followed by nothing.
func (g *GraphIngest) attachWatches(feed *graphWatchFeed) {
	if g != nil {
		g.watches.Store(feed)
	}
}

// watchFeed is the feed of the hub that was built over the ingest, nil before there is one.
func (g *GraphIngest) watchFeed() *graphWatchFeed {
	if g == nil {
		return nil
	}
	return g.watches.Load()
}

// watchCommitted tells the registry that the history committed, or that more was committed in some environments than a notice names: the sink's EventCommitted.
func (g *GraphIngest) watchCommitted(event graphhistory.Event) {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.Committed(event)
		feed.state.committed(event.Populations, event.Overflow)
	}
}

// watchLinksChanged tells the registry that what the live key index holds of a connection changed. It is given the connection, the kinds of the keys that began or ended, and whether a list of one of its
// types ended or failed, and nothing of a value, a digest or a resource: the index is not seen from here, and the file that fills it hands these over ([GraphIngest.linksChanged]). It is called from the
// goroutine of the source that fed the index, with no lock of the index held, and the registry's input takes its own leaf lock and waits for nothing.
func (g *GraphIngest) watchLinksChanged(plugin, connection string, kinds []string, state bool) {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.LinksChanged(plugin, connection, kinds, state)
	}
}

// stateChanged says that something the host says of every connection's history may have changed: the settings, the host's record, a plugin that stopped. It is called under any lock, and
// does nothing when no watch follows state.
func (g *GraphIngest) stateChanged() {
	if feed := g.watchFeed(); feed != nil {
		feed.state.pokeAll()
	}
}

// stateChangedOf says that something the host says of one connection's history may have changed: what its sources observe, or what Info records of it. It is called wherever one of
// those can change, under any lock, and does nothing when neither a watch nor a count follows the connection.
func (g *GraphIngest) stateChangedOf(key ingestConnectionKey) {
	if g.ctrl != nil {
		g.ctrl.countViews.graphChanged(key.pluginID, key.connection)
		g.linkedChanged(key)
	}
	if feed := g.watchFeed(); feed != nil {
		feed.state.pokeConn(key)
		feed.upkeep.ReachChanged(key.pluginID, key.connection)
	}
}

// historyFailed says that the history can no longer be used. It is a fact about no connection, so it is not found by comparing what Info says of each: every state watch is told at once.
func (g *GraphIngest) historyFailed() {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.HistoryChanged()
	}
}

// infoChanged says that what Info says of every connection changed at once: the size of the history after a compaction, the start of it, the promptness it runs with.
func (g *GraphIngest) infoChanged() {
	if feed := g.watchFeed(); feed != nil {
		feed.state.infoChanged()
	}
}

// maintained says that maintenance changed what a read of some populations returns, and that the watches that observe them read again.
func (g *GraphIngest) maintained(populations ...graphhistory.Population) {
	g.watchMaintained(graphquery.Maintenance{Kind: graphquery.MaintenanceExpired, Populations: populations, Environments: nil})
}

// environmentCleared says that the history of an environment was cleared, so that the first commit after it is told as the beginning of a history.
func (g *GraphIngest) environmentCleared(environment graphhistory.Environment) {
	if feed := g.watchFeed(); feed != nil {
		feed.state.environmentCleared(environment)
		feed.upkeep.Maintained(graphquery.Maintenance{Kind: graphquery.MaintenanceCleared, Populations: nil, Environments: []graphhistory.Environment{environment}})
	}
}

// historyMoved says that the expiry of old history changed what a read of any history returns, and where it starts.
func (g *GraphIngest) historyMoved() {
	if feed := g.watchFeed(); feed != nil {
		feed.state.infoChanged()
		feed.upkeep.Maintained(graphquery.Maintenance{Kind: graphquery.MaintenanceExpired, Populations: nil, Environments: nil})
	}
}

// watchMaintained tells the registry that maintenance changed what a read returns with no write to tell it by.
func (g *GraphIngest) watchMaintained(change graphquery.Maintenance) {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.Maintained(change)
	}
}

// retireWatches lets go of the watches of a window whose scope the realm retired, and of the window that its nudges were told to. The window goes first: it is gone, so the nudges that
// tell its watches that they ended have nobody to be told to.
func (g *GraphIngest) retireWatches(owner string) {
	if g != nil {
		g.linked.forget(owner)
	}
	if feed := g.watchFeed(); feed != nil {
		feed.windows.forget(owner)
		feed.upkeep.RetireOwner(owner)
	}
}

// closeWatches ends the registry: its watches are let go of and nothing is told afterwards.
func (g *GraphIngest) closeWatches() {
	if feed := g.watchFeed(); feed != nil {
		feed.windows.close()
		feed.state.stop()
		feed.upkeep.Close()
	}
}
