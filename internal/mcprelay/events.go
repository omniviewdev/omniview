package mcprelay

import "github.com/wailsapp/wails/v3/pkg/application"

// Wails event names emitted by the relay.
const (
	EventStatus        = "mcp/status"
	EventConfigChanged = "mcp/config_changed"
	EventToolsChanged  = "mcp/tools_changed"
)

// Status is the listener state shown in the UI.
type Status struct {
	Enabled  bool   `json:"enabled"`
	Running  bool   `json:"running"`
	Endpoint string `json:"endpoint"`
	Error    string `json:"error"`
}

func init() {
	application.RegisterEvent[Status](EventStatus)
	application.RegisterEvent[string](EventConfigChanged)
	application.RegisterEvent[string](EventToolsChanged)
}
