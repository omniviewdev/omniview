package host

import (
	"fmt"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	leftopendesktop "github.com/omniviewdev/omniview/backend/pkg/leftopen/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// openLeftOpen opens what is paused, suspended, cordoned or stopped through this host and still so, and joins it to what follows the runs of actions.
func openLeftOpen(
	cleanup *cleanups,
	app *application.App,
	settingsStore *settingsstore.Store,
	resourceController resource.Controller,
	runHistories []actions.RunHistory,
) (*leftopen.Store, actions.RunHistory) {
	// What is paused, suspended, cordoned or stopped through this host and still so (backend/pkg/leftopen).
	leftOpenConnections, watchLeftOpen, err := resource.LeftOpen(resourceController)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
	declarations, ok := resourceController.(interface {
		Declared(plugin string, route resourcev2.AccessRoute, typ, id string) (sdkaction.Descriptor, bool)
	})
	if !ok {
		fmt.Fprintln(os.Stderr, "fatal: the resource controller does not answer declarations")
		os.Exit(1)
	}
	var leftOpenDatabase leftopen.Database
	if settingsStore != nil {
		leftOpenDatabase = settingsStore
	}
	leftOpen := leftopen.Open(leftopen.Config{
		Now:      time.Now,
		Database: leftOpenDatabase, Descriptors: declarations.Declared, Connections: leftOpenConnections,
		Changed: func(revision uint64) {
			app.Event.Emit(leftopendesktop.ChangedEvent, map[string]uint64{"revision": revision})
		},
	})
	cleanup.add(func() { leftOpen.Close() })
	watchLeftOpen(leftOpen)
	actionHistory := actions.JoinRunHistories(append(runHistories, resourceController.RefreshAfterRuns(), leftOpen)...)

	return leftOpen, actionHistory
}
