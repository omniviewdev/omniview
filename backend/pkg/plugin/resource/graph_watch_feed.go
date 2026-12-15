package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// What the ingest tells the hub's registry of watches: that the history committed, that what a connection observes changed, that maintenance changed what a read returns, that a window
// is gone and that the host is closing. They are the registry's inputs ([graphquery.Upkeep]), which only the code that builds the hub holds: [NewGraphHub] hands them to the ingest,
// and the ingest holds them from the moment the hub is built, and none before. Nothing follows a watch until the hub exists, so a notice that comes earlier tells nobody anything.
//
// Every one is called from a goroutine of the sink or under the locks of the ingest, as the hooks of the old signal are (graph_history_signals.go): it is non-blocking, reads nothing and
// waits for nothing, and the ingest holds none of its locks across it that the registry could want.

// graphWatchFeed joins the ingest to the hub's registry of watches: the registry's inputs, and the windows that its nudges are told to.
type graphWatchFeed struct {
	upkeep  *graphquery.Upkeep
	windows *graphWatchWindows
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
	}
}

// watchReachChanged tells the registry that what a connection observes changed: a source took a listing, a connection started or stopped, a plan changed, or the person turned its
// recording on or off. The registry computes the reach of the watches that name it again, off the goroutine that says so, and tells those whose reach is another.
func (g *GraphIngest) watchReachChanged(key ingestConnectionKey) {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.ReachChanged(key.pluginID, key.connection)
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
	if feed := g.watchFeed(); feed != nil {
		feed.windows.forget(owner)
		feed.upkeep.RetireOwner(owner)
	}
}

// closeWatches ends the registry: its watches are let go of and nothing is told afterwards.
func (g *GraphIngest) closeWatches() {
	if feed := g.watchFeed(); feed != nil {
		feed.windows.close()
		feed.upkeep.Close()
	}
}
