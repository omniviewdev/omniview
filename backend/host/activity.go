package host

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// openActivity opens the record of what runs and ran, with the feed that tells each window of it.
func openActivity(
	browserSockets application.Middleware,
	stateDir *appstate.Service,
	app *application.App,
	log logging.Logger,
	resourceUIRealm *invocation.WindowRealm,
	runFiles *runs.Store,
) (*activity.WindowFeeds, *activity.Service) {
	// Only a window the realm saw the host create is shown the session of an agent that made an action, in the snapshot it is answered with: a page of a browser, and a session of
	// the audit gateway, are not. No event carries it: in server mode the broadcast below reaches every page and every socket, whichever subscription the change was built for.
	var broadcastActivity func(string, activity.Change)
	if browserSockets != nil {
		broadcastActivity = func(topic string, change activity.Change) { app.Event.Emit(topic, change) }
	}
	activityFeeds := activity.NewWindowFeeds(broadcastActivity)
	activityService, err := activity.NewService(stateDir.RootDir(), activityFeeds.Deliver, activity.WithHostWindows(resourceUIRealm),
		activity.WithFollowedRuns(func(id string) bool {
			return runFiles != nil && slices.ContainsFunc(runFiles.Runs(""), func(f runs.File) bool { return f.Open && activity.RunRowID(f.RunID) == id })
		}))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot open activity history: %v\n", err)
		os.Exit(1)
	}
	if failure := activityService.LoadFailure(); failure != nil {
		// Class only: the decoder error can describe file content.
		log.Errorw(context.Background(), "activity history unreadable; starting empty",
			"file", failure.File, "quarantine", failure.Quarantine,
			"errorClass", telemetryutil.ErrorClass(failure.Cause), "errorType", fmt.Sprintf("%T", failure.Cause))
	}

	return activityFeeds, activityService
}

// openRuns opens the creates of the state folder. Where they cannot be read, the host runs without them and creates nothing.
func openRuns(stateDir *appstate.Service, log logging.Logger) *runs.Store {
	files, err := runs.Open(stateDir.RootDir())
	if err != nil {
		log.Errorw(context.Background(), "the creates of this state folder cannot be read or kept; none is made", "errorClass", telemetryutil.ErrorClass(err))
	}
	return files
}
