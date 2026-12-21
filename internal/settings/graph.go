package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const settingGraphLiveStatus = "liveStatus"

const (
	// orderGraph places the page between Resource History and Extensions.
	orderGraph  int32 = 65
	groupStatus       = "status"
)

// Graph is what the person chooses a graph draws of the resources it shows, apart from the history behind it. Live status is off
// until a person turns it on. It reads the status word and role recorded for each resource the graph shows, as of now, and paints
// them on the cards and lines of a flow; it records nothing. A word that changes alone is not a change of the resource: it reaches
// the graph when another change records the resource (a connection that records no history is read live and shows it at the next
// read). A build or a connection that records no history can still turn it on. Off, the window asks for no status fact and the
// canvas draws none. The window reads the value itself (a graph is drawn there), so no validator or restart is needed.
//
//nolint:gochecknoglobals // host setting declaration
var Graph = settings.Category{
	ID:          "graph",
	Label:       "Graph",
	Description: "Choose what the graph shows.",
	Icon:        "LuNetwork",
	Order:       orderGraph,
	Groups:      numbered([]settings.Group{{ID: groupStatus, Label: "Status"}}),
	Settings: arrange(map[string]settings.Setting{
		settingGraphLiveStatus: {
			ID:          settingGraphLiveStatus,
			Label:       "Live status",
			Description: "Show the current status of resources on graph nodes.",
			Type:        settings.Toggle,
			Default:     false,
		},
	}, newRow(settingGraphLiveStatus, groupStatus)),
}
