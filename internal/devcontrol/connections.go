package devcontrol

import "context"

type ConnectionListParams struct {
	PluginID string `json:"pluginID"`
}

type ConnectionParams struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
}

// ConnectionInfo describes the host's start record, not provider health.
type ConnectionInfo struct {
	ID      string `json:"id"`
	Started bool   `json:"started"`
}

type ConnectionResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type Connections interface {
	List(string) []ConnectionInfo
	Start(context.Context, ConnectionParams) (ConnectionResult, error)
	Check(context.Context, ConnectionParams) (ConnectionResult, error)
}
