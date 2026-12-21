package mcprelay

// Event names the relay emits to the settings page through its Notifier.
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
