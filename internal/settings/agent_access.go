package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// AgentAccess is the next shell's page of what agents may do on each connection. It holds no setting: the MCP relay holds the
// policy, and a view of the host reads and changes it through the relay's own calls.
//
//nolint:gochecknoglobals // host setting declaration
var AgentAccess = settings.Category{
	ID:          "agentAccess",
	Label:       "Agent access",
	Description: "The agent server, and which connections agents may use.",
	Icon:        "LuShield",
	Order:       orderAgentAccess,
	Page:        "host:agent-access",
	PageOnly:    true,
	Settings:    map[string]settings.Setting{},
}
