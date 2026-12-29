package host

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/credentials"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/instance"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	logging "github.com/omniviewdev/plugin-sdk/log"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// openGraphRecording opens the graph history and what records into it, with the policy that hashes the keys of sensitive kinds.
func openGraphRecording(
	profile *instance.Profile,
	stateDir *appstate.Service,
	cleanup *cleanups,
	settingsProvider pkgsettings.Provider,
	log logging.Logger,
	resourceController resource.Controller,
) (graphhistory.Backend, coresettings.GraphHistoryReader, *resource.GraphIngest, *resource.GraphKeyPolicy, []actions.RunHistory) {
	// The graph history of this build: the one a build that includes it provides, and for every other build the backend
	// that says it is not here. It creates nothing on disk until it records; the service closes it at shutdown.
	graphHistoryBackend, graphHistoryErr := graphhistory.Open(graphhistory.Config{
		Directory: resource.GraphHistoryDirectory(stateDir.RootDir()),
		Options:   graphhistory.Options{Now: nil},
		Logger:    log.Named("graph-history"),
	})
	if graphHistoryErr != nil {
		// Class only: the text of a file error names a path.
		log.Errorw(context.Background(), "graph history unavailable", "errorClass", telemetryutil.ErrorClass(graphHistoryErr))
	}
	graphHistorySettings := coresettings.NewGraphHistoryReader(settingsProvider)
	// The host's record of how it recorded the details of each type, and of what a person decided about the older ones: the history
	// cannot say whether a version ever held details, so only this can.
	graphDetails := resource.NewGraphHistoryDetailsRecord(stateDir.RootDir(), log.Named("graph-history"))
	graphIngest := resource.NewGraphIngest(resourceController, graphHistoryBackend, graphHistorySettings, log.Named("graph-history"), graphDetails)
	// The values of the keys of a sensitive kind are stored as a keyed hash, under a key of the instance's custody. The key, and the record of its scope in the state root, are made when a plan, a walk or a pass
	// that holds a kind that is sensitive first asks for them, and not before: while no kind that is held is sensitive nothing touches the custody and nothing is written. The ingest, the live walk and the keys of the
	// connections take one policy, which says which kinds are sensitive and what hashes their values; it is made here, and given to each.
	graphKeys := credentials.GraphKeys(profile.Descriptor, stateDir.RootDir())
	cleanup.add(func() { graphKeys.Close() })
	// The host's own list of sensitive kinds goes here, and nowhere else. It has none yet, and the SDK marks no core kind sensitive, so no kind is sensitive today and nothing touches the custody.
	graphKeyPolicy := resource.NewGraphKeyPolicy(graphKeys, nil)
	graphIngest.SetKeyPolicy(graphKeyPolicy)
	// What follows the runs of actions that the host tracks: the graph records a run when its history is in this build, and the sources that read what a run changed are read again when it ends.
	var runHistories []actions.RunHistory
	if graphHistoryErr == nil && graphhistory.InBuild() {
		// The history's live index holds key digests in memory, so the hub can join a resource that is not recorded to one that is.
		// Without an open history there is no reader, and installing the feed would start unnecessary plugin reads.
		graphLinks := links.New(links.DefaultLimits())
		cleanup.add(func() { graphLinks.Close() })
		graphIngest.SetLinks(graphLinks)
		runHistories = append(runHistories, graphIngest)
	}

	return graphHistoryBackend, graphHistorySettings, graphIngest, graphKeyPolicy, runHistories
}
