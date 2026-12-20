package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const settingGraphLiveStatus = "liveStatus"

// Graph is what the person chooses a graph draws of the resources it shows, apart from the history behind it. Live status is off
// until a person turns it on. It reads the current status of each resource the graph shows and paints it on the card and the line;
// it records nothing, and a build or a connection that records no history can still turn it on. Off, the window asks for no
// status fact and the canvas draws none. The window reads the value itself (a graph is drawn there), so no validator or restart
// is needed.
//
//nolint:gochecknoglobals // host setting declaration
var Graph = settings.Category{
	ID:          "graph",
	Label:       "Graph",
	Description: "Choose what the graph shows.",
	Icon:        "LuNetwork",
	Settings: map[string]settings.Setting{
		settingGraphLiveStatus: {
			ID:          settingGraphLiveStatus,
			Label:       "Live status",
			Description: "Show the current status of resources on graph nodes.",
			Type:        settings.Toggle,
			Default:     false,
		},
	},
}
